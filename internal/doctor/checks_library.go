package doctor

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"necromanciarr/internal/config"
	"necromanciarr/internal/fsys"
	"necromanciarr/internal/i18n"
	"necromanciarr/internal/libraryprovider"
	"necromanciarr/internal/torrentcheck"
)

const (
	maxWalkEntries  = 2000
	probeSizeFilter = int64(1)
)

// checkLibraryRoots ne fait que lire, à travers le registre : aucune écriture dans une racine de bibliothèque.
func checkLibraryRoots(ctx context.Context, settings config.Config, deps Deps) Result {
	if len(settings.LibraryRoots) == 0 {
		return Result{
			Status: Warn, Code: CodeNoLibraryRoot,
			Detail: message(i18n.KeyDoctorRootsNone), Hint: message(i18n.KeyDoctorRootsNoneHint),
		}
	}
	registry := deps.registryFor(settings)
	var collected findings
	for _, root := range settings.LibraryRoots {
		status, code, detail, hint := inspectLibraryRoot(ctx, registry, root)
		collected.add(status, code, detail, hint)
	}
	return collected.result()
}

func inspectLibraryRoot(ctx context.Context, registry *fsys.Registry, root string) (Status, string, i18n.Message, i18n.Message) {
	notFound := func() (Status, string, i18n.Message, i18n.Message) {
		return Fail, CodeRootNotFound, message(i18n.KeyDoctorRootNotFound, "root", root), message(i18n.KeyDoctorRootNotFoundHint)
	}
	reader, name, err := readerOf(registry, root)
	if err != nil {
		return notFound()
	}
	resolvedRoot, err := reader.Canonical(name)
	if err != nil {
		return notFound()
	}
	info, err := reader.Stat(resolvedRoot)
	switch {
	case err != nil:
		return notFound()
	case !info.IsDir():
		return Fail, CodeRootNotDir, message(i18n.KeyDoctorRootNotDirectory, "root", root), i18n.Message{}
	}
	walk := findMediaFile(ctx, reader, resolvedRoot)
	if walk.rootUnreadable {
		return Fail, CodeRootUnreadable, message(i18n.KeyDoctorRootNotReadable, "root", root), message(i18n.KeyDoctorRootNotReadableHint)
	}
	skipped := walk.unreadable > 0
	count := strconv.Itoa(walk.unreadable)
	if walk.found {
		key := i18n.KeyDoctorRootMediaFound
		if skipped {
			key = i18n.KeyDoctorRootMediaFoundSkipped
		}
		return OK, CodeRootOK, message(key, "root", root, "count", count), i18n.Message{}
	}
	key := i18n.KeyDoctorRootNoMedia
	if skipped {
		key = i18n.KeyDoctorRootNoMediaSkipped
	}
	return Warn, CodeRootEmpty, message(key, "root", root, "entries", strconv.Itoa(walk.entries), "count", count),
		message(i18n.KeyDoctorRootNoMediaHint)
}

// mediaWalk : rootUnreadable dit que la racine elle-même ne se liste pas (aucune entrée vue).
type mediaWalk struct {
	found          bool
	entries        int
	unreadable     int
	stopped        bool
	rootUnreadable bool
	root           string
}

// findMediaFile parcourt au plus maxWalkEntries entrées sans ouvrir aucun fichier ni suivre un lien symbolique de
// dossier ; un lien symbolique dont l'extension est média compte, un sous-dossier illisible est sauté et dénombré
// (compté deux fois, comme filepath.WalkDir le présente : à l'entrée puis à l'échec de sa lecture).
func findMediaFile(ctx context.Context, reader fsys.ReadFS, root string) mediaWalk {
	walk := mediaWalk{root: root}
	walk.visitDirectory(ctx, reader, root)
	return walk
}

// visit compte une entrée et dit si le parcours doit s'arrêter (annulation, budget épuisé).
func (walk *mediaWalk) visit(ctx context.Context) bool {
	walk.entries++
	walk.stopped = walk.stopped || ctx.Err() != nil || walk.entries > maxWalkEntries
	return walk.stopped
}

func (walk *mediaWalk) visitDirectory(ctx context.Context, reader fsys.ReadFS, directory string) {
	if walk.visit(ctx) {
		return
	}
	entries, err := reader.ReadDir(directory)
	if err != nil {
		walk.rootUnreadable = directory == walk.root
		if !walk.visit(ctx) {
			walk.unreadable++
		}
		return
	}
	slices.SortFunc(entries, func(first, second fs.DirEntry) int { return strings.Compare(first.Name(), second.Name()) })
	for _, entry := range entries {
		entryPath := reader.Paths().Join(directory, entry.Name())
		if entry.IsDir() {
			walk.visitDirectory(ctx, reader, entryPath)
		} else {
			walk.visitFile(ctx, entry, entryPath)
		}
		if walk.stopped || walk.found {
			return
		}
	}
}

func (walk *mediaWalk) visitFile(ctx context.Context, entry fs.DirEntry, entryPath string) {
	if walk.visit(ctx) {
		return
	}
	isFileLike := entry.Type().IsRegular() || entry.Type()&fs.ModeSymlink != 0
	// Même définition du média que Scan et Verify : doctor ne doit pas annoncer un média que Scan ignorerait.
	if isFileLike && torrentcheck.IsMediaPath(entryPath) {
		walk.found = true
	}
}

func checkLibraryAPI(ctx context.Context, settings config.Config, deps Deps) Result {
	if settings.LibraryAPI == "" {
		return Result{
			Status: Skipped, Code: CodeLibraryAPIUnset,
			Detail: message(i18n.KeyDoctorAPINotConfigured), Hint: message(i18n.KeyDoctorAPINotConfiguredHint),
		}
	}
	searcher, err := deps.NewSearcher(settings)
	if err != nil {
		return Result{
			Status: Fail, Code: CodeProviderClientFailed,
			Detail: message(i18n.KeyDoctorAPIClientFailed, "error", err.Error()), Hint: message(i18n.KeyDoctorAPIClientFailedHint),
		}
	}
	probe := libraryprovider.Query{Limit: 1, MaxPages: 1}
	if _, err := searcher.Search(ctx, probe); err != nil {
		return providerFailure(err)
	}
	filterResult := checkSizeFilter(ctx, searcher)
	if filterResult.Status == Fail || deps.InventorySizes == nil {
		return filterResult
	}
	var collected findings
	collected.add(filterResult.Status, filterResult.Code, filterResult.Detail, filterResult.Hint)
	collected.add(checkInventorySample(ctx, searcher, deps))
	return collected.result()
}

// checkInventorySample demande au fournisseur des tailles réelles de l'inventaire, en une requête : c'est le seul
// signal, avant Match, qu'il connaît cette bibliothèque.
func checkInventorySample(ctx context.Context, searcher Searcher, deps Deps) (Status, string, i18n.Message, i18n.Message) {
	inventorySizes, err := deps.InventorySizes(ctx)
	sample := sampleSizes(inventorySizes, libraryprovider.MaxSizesPerQuery)
	if err != nil || len(sample) == 0 {
		return OK, CodeOK, message(i18n.KeyDoctorAPISampleNoInventory), i18n.Message{}
	}
	releases, err := searcher.Search(ctx, libraryprovider.Query{Sizes: sample})
	if err != nil {
		failure := providerFailure(err)
		return failure.Status, failure.Code, failure.Detail, failure.Hint
	}
	knownCount := 0
	for _, size := range sample {
		if slices.ContainsFunc(releases, func(release libraryprovider.Release) bool { return hasFileOfSize(release, size) }) {
			knownCount++
		}
	}
	counts := []string{"known", strconv.Itoa(knownCount), "sampled", strconv.Itoa(len(sample))}
	if knownCount == 0 {
		return Warn, CodeInventorySampleUnknown, message(i18n.KeyDoctorAPISampleUnknown, counts...), message(i18n.KeyDoctorAPISampleUnknownHint)
	}
	return OK, CodeOK, message(i18n.KeyDoctorAPISampleKnown, counts...), i18n.Message{}
}

// sampleSizes rend au plus limit tailles distinctes, réparties sur tout l'inventaire plutôt que prises dans son premier dossier.
func sampleSizes(inventorySizes []int64, limit int) []int64 {
	var distinct []int64
	seen := map[int64]bool{}
	for _, size := range inventorySizes {
		if size > 0 && !seen[size] {
			seen[size] = true
			distinct = append(distinct, size)
		}
	}
	if len(distinct) <= limit {
		return distinct
	}
	sample := make([]int64, limit)
	for sampleIndex := range sample {
		sample[sampleIndex] = distinct[sampleIndex*len(distinct)/limit]
	}
	return sample
}

// checkSizeFilter : un fournisseur qui ignore le filtre size renvoie des releases dont aucun fichier n'a cette taille.
// Les releases sans liste de fichiers ne prouvent rien : sans release exploitable, le filtre n'est pas vérifiable.
func checkSizeFilter(ctx context.Context, searcher Searcher) Result {
	releases, err := searcher.Search(ctx, libraryprovider.Query{Sizes: []int64{probeSizeFilter}, Limit: 1, MaxPages: 1})
	if err != nil {
		return providerFailure(err)
	}
	usable := 0
	for _, release := range releases {
		if len(release.Files) == 0 {
			continue
		}
		usable++
		if !hasFileOfSize(release, probeSizeFilter) {
			return Result{
				Status: Warn, Code: CodeSizeFilterIgnored,
				Detail: message(i18n.KeyDoctorSizeFilterIgnored), Hint: message(i18n.KeyDoctorSizeFilterIgnoredHint),
			}
		}
	}
	if usable == 0 {
		return Result{Status: OK, Code: CodeSizeFilterUnverifiable, Detail: message(i18n.KeyDoctorSizeFilterUnverifiable)}
	}
	return Result{Status: OK, Code: CodeOK, Detail: message(i18n.KeyDoctorAPIOK)}
}

func hasFileOfSize(release libraryprovider.Release, size int64) bool {
	return slices.ContainsFunc(release.Files, func(file libraryprovider.ReleaseFile) bool { return file.Size == size })
}

// providerFailure ne reprend que la classe de l'erreur, jamais son texte ni un corps de réponse.
func providerFailure(err error) Result {
	var rateLimited *libraryprovider.RateLimitedError
	code, detail, hint := CodeProviderRequestFailed, message(i18n.KeyDoctorProviderRequestFailed), message(i18n.KeyDoctorProviderGenericHint)
	switch {
	case errors.As(err, &rateLimited):
		code, detail = CodeProviderRateLimited, message(i18n.KeyDoctorProviderRateLimited, "retry_after", rateLimited.RetryAfter.String())
	case errors.Is(err, libraryprovider.ErrAccessDenied):
		code, detail, hint = CodeProviderAccessDenied, message(i18n.KeyDoctorProviderAccessDenied), message(i18n.KeyDoctorProviderTokenHint)
	case errors.Is(err, libraryprovider.ErrNotFound):
		code, detail, hint = CodeProviderNotFound, message(i18n.KeyDoctorProviderNotFound), message(i18n.KeyDoctorProviderPathHint)
	case errors.Is(err, libraryprovider.ErrUnavailable):
		code, detail = CodeProviderUnavailable, message(i18n.KeyDoctorProviderUnavailable)
	case errors.Is(err, libraryprovider.ErrBadResponse):
		code, detail = CodeProviderBadResponse, message(i18n.KeyDoctorProviderBadResponse)
	case errors.Is(err, context.DeadlineExceeded):
		code, detail = CodeProviderTimeout, message(i18n.KeyDoctorProviderTimeout)
	}
	return Result{Status: Fail, Code: code, Detail: detail, Hint: hint}
}
