package pipeline

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"time"

	"necromanciarr/internal/libraryprovider"
	"necromanciarr/internal/matcher"
	"necromanciarr/internal/store"
)

// Raisons comptées par l'étape Match.
const (
	ReasonNoExactSize   = "no_exact_size"
	ReasonSearchFailed  = "search_failed"
	ReasonStaleDetected = "stale_candidate"
	// ReasonTorznabNoExactSize compte chaque .torrent d'indexeur dont aucun fichier n'a la taille exacte d'un fichier
	// local du groupe : il est écarté, jamais enregistré.
	ReasonTorznabNoExactSize = "torznab_no_exact_size"
)

// candidateKey identifie un candidat : le même infohash sur deux trackers donne deux entrées distinctes.
type candidateKey struct {
	infohash, tracker string
}

// matchRun porte une exécution de Match : torrents déjà enregistrés, résultat de chaque enregistrement et état des fichiers.
type matchRun struct {
	deps      Deps
	result    *Result
	known     map[candidateKey]int64
	outcomes  map[candidateKey]store.SaveOutcome
	states    map[int64]store.FileSearchState
	filesByID map[int64]store.MediaFile
	now       time.Time
}

// runMatch périme chaque candidat dont un fichier a changé, puis cherche chez le fournisseur les fichiers sans état
// valide, par lots de 50 tailles différentes, et note l'état de chaque fichier (found ou not_found) après avoir enregistré
// ses releases. Les fichiers que le fournisseur ne couvre pas sont ensuite cherchés chez les indexeurs (searchIndexers).
func runMatch(ctx context.Context, deps Deps) (Result, error) {
	var result Result
	now := deps.now()
	stale, err := deps.Store.MarkChangedCandidatesStale(ctx, now)
	if err != nil {
		return result, err
	}
	result.CandidatesStale = stale
	result.count(ReasonStaleDetected, stale)
	files, err := deps.Store.ListMediaFiles(ctx)
	if err != nil {
		return result, err
	}
	run, err := newMatchRun(ctx, deps, &result, files, now)
	if err != nil {
		return result, err
	}
	searchErr := run.searchAllSizes(ctx, filesToSearch(files, run.states))
	if lockLost(ctx) {
		// Un autre processus tient le verrou : plus aucune écriture.
		return result, searchErr
	}
	var indexerErr error
	if searchErr == nil {
		indexerErr = searchIndexers(ctx, deps, &result, files, foundFiles(run.states), now)
	}
	return result, errors.Join(searchErr, indexerErr, regroup(ctx, deps))
}

// newMatchRun lit les torrents enregistrés et les états de recherche valides.
func newMatchRun(ctx context.Context, deps Deps, result *Result, files []store.MediaFile, now time.Time) (*matchRun, error) {
	states, err := fileStates(ctx, deps)
	if err != nil {
		return nil, err
	}
	candidates, err := deps.Store.ListCandidatesByState(ctx)
	if err != nil {
		return nil, err
	}
	filesByID := map[int64]store.MediaFile{}
	for _, file := range files {
		filesByID[file.ID] = file
	}
	run := &matchRun{
		deps: deps, result: result, known: candidateKeysOf(candidates), outcomes: map[candidateKey]store.SaveOutcome{},
		states: states, filesByID: filesByID, now: now,
	}
	return run, nil
}

// fileStates rend les états valides pour le fournisseur ; une recherche fraîche les efface d'abord.
func fileStates(ctx context.Context, deps Deps) (map[int64]store.FileSearchState, error) {
	if IsFreshSearch(ctx) {
		if err := deps.Store.ClearFileSearches(ctx); err != nil {
			return nil, err
		}
		return map[int64]store.FileSearchState{}, nil
	}
	return deps.Store.ListValidFileSearches(ctx, deps.ProviderIdentity)
}

// regroup recalcule les groupes, même après annulation par l'appelant, mais jamais une fois le verrou perdu.
func regroup(ctx context.Context, deps Deps) error {
	if lockLost(ctx) {
		return nil
	}
	return deps.Store.RegroupCandidates(context.WithoutCancel(ctx))
}

// candidateKeysOf associe chaque candidat enregistré à son identifiant.
func candidateKeysOf(candidates []store.Candidate) map[candidateKey]int64 {
	known := map[candidateKey]int64{}
	for _, candidate := range candidates {
		known[candidateKey{infohash: candidate.Infohash, tracker: candidate.Tracker}] = candidate.ID
	}
	return known
}

// filesToSearch rend, triés par chemin et regroupés par taille, les fichiers de taille connue sans état valide.
func filesToSearch(files []store.MediaFile, states map[int64]store.FileSearchState) [][]store.MediaFile {
	sortedFiles := slices.SortedFunc(slices.Values(files), func(left, right store.MediaFile) int { return cmp.Compare(left.Path, right.Path) })
	var sizeGroups [][]store.MediaFile
	groupIndexBySize := map[int64]int{}
	for _, file := range sortedFiles {
		_, hasState := states[file.ID]
		if file.Size <= 0 || hasState {
			continue
		}
		groupIndex, sizeSeen := groupIndexBySize[file.Size]
		if !sizeSeen {
			groupIndex = len(sizeGroups)
			groupIndexBySize[file.Size] = groupIndex
			sizeGroups = append(sizeGroups, nil)
		}
		sizeGroups[groupIndex] = append(sizeGroups[groupIndex], file)
	}
	return sizeGroups
}

// foundFiles rend les fichiers notés found, anciens et de cette exécution : les indexeurs ne les cherchent pas.
func foundFiles(states map[int64]store.FileSearchState) map[int64]bool {
	found := map[int64]bool{}
	for mediaFileID, state := range states {
		if state == store.FileSearchFound {
			found[mediaFileID] = true
		}
	}
	return found
}

// searchAllSizes sert chaque taille depuis le cache, sinon l'envoie au fournisseur par lots de
// libraryprovider.MaxSizesPerQuery tailles ; une erreur d'arrêt interrompt l'étape.
func (run *matchRun) searchAllSizes(ctx context.Context, sizeGroups [][]store.MediaFile) error {
	var pending [][]store.MediaFile
	searchedCount := 0
	flushPending := func() error {
		err := run.searchBatch(ctx, searchedCount, len(sizeGroups), pending)
		searchedCount += len(pending)
		pending = nil
		return err
	}
	for _, sameSize := range sizeGroups {
		if err := ctx.Err(); err != nil {
			return err
		}
		releases, cached := lookupSearch(ctx, run.deps, run.cacheKeyOfSize(sameSize[0].Size))
		if !cached {
			pending = append(pending, sameSize)
			if len(pending) < run.sizesPerSearch() {
				continue
			}
			if err := flushPending(); err != nil {
				return err
			}
			continue
		}
		reportProgress(ctx, run.result, searchedCount, len(sizeGroups), path.Base(sameSize[0].Path)+" (cache)")
		searchedCount++
		run.result.CachedSearches++
		run.result.Processed++
		if err := run.noteFileStates(ctx, releases, sameSize); err != nil {
			return err
		}
	}
	if err := flushPending(); err != nil {
		return err
	}
	reportProgress(ctx, run.result, len(sizeGroups), len(sizeGroups), "")
	return nil
}

func (run *matchRun) sizesPerSearch() int {
	if run.deps.SizesPerSearch > 0 {
		return min(run.deps.SizesPerSearch, libraryprovider.MaxSizesPerQuery)
	}
	return libraryprovider.MaxSizesPerQuery
}

func (run *matchRun) cacheKeyOfSize(size int64) string {
	return searchCacheKey(run.deps.ProviderIdentity, libraryprovider.Query{Sizes: []int64{size}})
}

// searchBatch cherche les tailles du lot en une requête, puis enregistre par taille les releases retenues et l'état
// des fichiers. Après un échec ordinaire, chaque taille est cherchée seule : une taille en échec (search_failed) ne
// condamne pas les autres.
func (run *matchRun) searchBatch(ctx context.Context, searchedCount, groupCount int, batch [][]store.MediaFile) error {
	if len(batch) == 0 {
		return nil
	}
	reportProgress(ctx, run.result, searchedCount, groupCount, path.Base(batch[0][0].Path))
	releases, err := run.deps.Sources.Search(ctx, queryOfSizes(batch))
	if err != nil {
		if stopErr := stopError(StageMatch, err); stopErr != nil {
			return stopErr
		}
		return run.searchEachSizeAlone(ctx, searchedCount, groupCount, batch)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, sameSize := range batch {
		releasesOfSize := releasesWithFileOfSize(releases, sameSize[0].Size)
		storeSearch(ctx, run.deps, run.cacheKeyOfSize(sameSize[0].Size), releasesOfSize)
		run.result.Processed++
		if err := run.noteFileStates(ctx, releasesOfSize, sameSize); err != nil {
			return err
		}
	}
	return nil
}

func (run *matchRun) searchEachSizeAlone(ctx context.Context, searchedCount, groupCount int, batch [][]store.MediaFile) error {
	if len(batch) == 1 {
		run.result.Failed++
		run.result.count(ReasonSearchFailed, 1)
		return nil
	}
	for batchIndex := range batch {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := run.searchBatch(ctx, searchedCount+batchIndex, groupCount, batch[batchIndex:batchIndex+1]); err != nil {
			return err
		}
	}
	return nil
}

// queryOfSizes garde pour le lot le plafond de pages qu'aurait eu chaque taille cherchée seule.
func queryOfSizes(batch [][]store.MediaFile) libraryprovider.Query {
	sizes := make([]int64, len(batch))
	for batchIndex, sameSize := range batch {
		sizes[batchIndex] = sameSize[0].Size
	}
	return libraryprovider.Query{Sizes: sizes, MaxPages: libraryprovider.DefaultMaxPages * len(sizes)}
}

func releasesWithFileOfSize(releases []libraryprovider.Release, size int64) []libraryprovider.Release {
	var withSize []libraryprovider.Release
	for _, release := range releases {
		hasSize := slices.ContainsFunc(release.Files, func(file libraryprovider.ReleaseFile) bool { return file.Size == size })
		if hasSize {
			withSize = append(withSize, release)
		}
	}
	return withSize
}

// noteFileStates enregistre chaque release retenue pour les fichiers de cette taille, puis note leur état : le
// candidat avant l'état, pour qu'un arrêt entre les deux fasse rechercher le fichier.
func (run *matchRun) noteFileStates(ctx context.Context, releases []libraryprovider.Release, sameSize []store.MediaFile) error {
	state := store.FileSearchNotFound
	for _, release := range releases {
		// Filtre local de défense : le fournisseur peut ignorer le paramètre size.
		matches := matcher.Candidates(release, sameSize)
		if len(matches) == 0 {
			continue
		}
		if err := run.saveReleaseForFiles(ctx, release, matches); err != nil {
			return err
		}
		state = store.FileSearchFound
	}
	if state == store.FileSearchNotFound {
		run.result.Skipped++
		run.result.count(ReasonNoExactSize, 1)
	}
	return run.saveStates(ctx, sameSize, state)
}

func (run *matchRun) saveStates(ctx context.Context, sameSize []store.MediaFile, state store.FileSearchState) error {
	if lockLost(ctx) {
		return nil
	}
	for _, file := range sameSize {
		search := store.FileSearch{MediaFileID: file.ID, Size: file.Size, Provider: run.deps.ProviderIdentity, State: state, SearchedAt: run.now}
		if err := run.deps.Store.SaveFileSearch(context.WithoutCancel(ctx), search); err != nil {
			return err
		}
		run.states[file.ID] = state
	}
	return nil
}

// saveReleaseForFiles enregistre la release avec les associations de ces fichiers, fusionnées avec celles déjà
// enregistrées d'un candidat connu : chercher un fichier ne retire jamais l'association d'un autre.
// ponytail: un pack couvrant N tailles est réécrit N fois à la première exécution (O(N²) lignes) ; grouper les écritures par release si des packs de plusieurs centaines de tailles pèsent.
func (run *matchRun) saveReleaseForFiles(ctx context.Context, release libraryprovider.Release, matches []matcher.FileMatch) error {
	key := candidateKey{infohash: release.Infohash, tracker: release.Tracker}
	persistContext := context.WithoutCancel(ctx)
	files := candidateFiles(release, matches)
	if candidateID, isKnown := run.known[key]; isKnown {
		stored, err := run.deps.Store.ListCandidateFiles(persistContext, candidateID)
		if err != nil {
			return err
		}
		files = mergeAssociations(release, run.currentAssociations(stored), files)
	}
	if lockLost(ctx) {
		return nil
	}
	candidate, err := candidateOf(release)
	if err != nil {
		return err
	}
	candidateID, outcome, err := run.deps.Store.SaveCandidate(persistContext, candidate, files, run.now)
	if err != nil {
		return err
	}
	run.known[key] = candidateID
	run.countOutcome(key, outcome)
	return nil
}

// currentAssociations garde les associations enregistrées dont le fichier local n'a changé ni de taille ni de date.
func (run *matchRun) currentAssociations(stored []store.CandidateFile) []store.CandidateFile {
	var current []store.CandidateFile
	for _, association := range stored {
		local, exists := run.filesByID[association.MediaFileID]
		unchanged := exists && local.Size == association.MediaSize && local.ModTime.Equal(association.MediaModTime)
		if unchanged {
			current = append(current, association)
		}
	}
	return current
}

type associationKey struct {
	fileIndex   int
	mediaFileID int64
}

// mergeAssociations réunit par fichier du torrent les associations enregistrées et nouvelles (la nouvelle l'emporte
// sur la même association) ; un fichier du torrent sans fichier local garde une ligne sans association.
func mergeAssociations(release libraryprovider.Release, stored, fresh []store.CandidateFile) []store.CandidateFile {
	byAssociation := map[associationKey]store.CandidateFile{}
	for _, file := range slices.Concat(stored, fresh) {
		if file.MediaFileID != 0 {
			byAssociation[associationKey{fileIndex: file.FileIndex, mediaFileID: file.MediaFileID}] = file
		}
	}
	localsByIndex := map[int][]store.CandidateFile{}
	for _, key := range slices.SortedFunc(maps.Keys(byAssociation), compareAssociationKeys) {
		localsByIndex[key.fileIndex] = append(localsByIndex[key.fileIndex], byAssociation[key])
	}
	var merged []store.CandidateFile
	for fileIndex, releaseFile := range release.Files {
		locals := localsByIndex[fileIndex]
		if len(locals) == 0 {
			merged = append(merged, store.CandidateFile{FileIndex: fileIndex, Path: releaseFile.Path, Size: releaseFile.Size})
			continue
		}
		for _, local := range locals {
			local.CandidateID, local.Ambiguous = 0, len(locals) > 1
			merged = append(merged, local)
		}
	}
	return merged
}

func compareAssociationKeys(left, right associationKey) int {
	return cmp.Or(cmp.Compare(left.fileIndex, right.fileIndex), cmp.Compare(left.mediaFileID, right.mediaFileID))
}

// countOutcome compte chaque candidat une fois par exécution ; un candidat inchangé puis mis à jour compte comme mis à jour.
func (run *matchRun) countOutcome(key candidateKey, outcome store.SaveOutcome) {
	previous, counted := run.outcomes[key]
	switch {
	case !counted:
		countOutcome(run.result, outcome)
		run.outcomes[key] = outcome
	case previous == store.SaveUnchanged && outcome == store.SaveUpdated:
		run.result.CandidatesUnchanged--
		run.result.CandidatesUpdated++
		run.outcomes[key] = outcome
	}
}

// stopError renvoie l'erreur qui doit arrêter l'étape, ou nil si seule cette recherche a échoué : un fournisseur
// limité ou indisponible n'est pas relancé en boucle, un refus d'accès vaudrait pour toutes les recherches.
func stopError(stage Stage, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, libraryprovider.ErrAccessDenied) {
		return err
	}
	if !errors.Is(err, libraryprovider.ErrUnavailable) {
		return nil
	}
	resumable := &ResumableError{Stage: stage, Cause: err}
	var rateLimited *libraryprovider.RateLimitedError
	if errors.As(err, &rateLimited) {
		resumable.RetryAfter = rateLimited.RetryAfter
	}
	return resumable
}

func countOutcome(result *Result, outcome store.SaveOutcome) {
	switch outcome {
	case store.SaveCreated:
		result.CandidatesCreated++
	case store.SaveUpdated:
		result.CandidatesUpdated++
	case store.SaveUnchanged:
		result.CandidatesUnchanged++
	}
}

// providerSummary est le minimum gardé de la réponse du fournisseur : les identifiants qui ont servi à la trouver.
type providerSummary struct {
	TMDBID int    `json:"tmdb,omitempty"`
	TVDBID int    `json:"tvdb,omitempty"`
	IMDBID string `json:"imdb,omitempty"`
	// SameAs : index du fichier dans la release (décimal) → infohash triés des releases qui ont le même fichier.
	SameAs map[string][]string `json:"sameAs,omitempty"`
}

func sameAsSummary(release libraryprovider.Release) map[string][]string {
	summary := map[string][]string{}
	for fileIndex, file := range release.Files {
		var infohashes []string
		for _, equivalent := range file.SameAs {
			infohashes = append(infohashes, equivalent.Infohash)
		}
		if len(infohashes) == 0 {
			continue
		}
		slices.Sort(infohashes)
		summary[strconv.Itoa(fileIndex)] = slices.Compact(infohashes)
	}
	return summary
}

// SameAsOf rend, par index de fichier du torrent, les infohash que le fournisseur déclare équivalents ; une table
// vide si le candidat n'en porte pas ou si son provider_json est illisible.
func SameAsOf(candidate store.Candidate) map[int][]string {
	table := map[int][]string{}
	var summary providerSummary
	if json.Unmarshal([]byte(candidate.ProviderJSON), &summary) != nil {
		return table
	}
	for key, infohashes := range summary.SameAs {
		if fileIndex, err := strconv.Atoi(key); err == nil {
			table[fileIndex] = infohashes
		}
	}
	return table
}

func candidateOf(release libraryprovider.Release) (store.Candidate, error) {
	summary, err := json.Marshal(providerSummary{TMDBID: release.TMDBID, TVDBID: release.TVDBID, IMDBID: release.IMDBID, SameAs: sameAsSummary(release)})
	if err != nil {
		return store.Candidate{}, fmt.Errorf("encode provider summary: %w", err)
	}
	return store.Candidate{
		Infohash: release.Infohash, Tracker: release.Tracker, Name: release.Name, TotalSize: release.TotalSize,
		ProviderJSON: string(summary),
	}, nil
}

// candidateFiles donne une ligne par fichier du torrent sans fichier local, et une ligne par fichier local possible
// sinon ; plusieurs fichiers locaux de même taille sont marqués ambigus, le hash les départagera.
func candidateFiles(release libraryprovider.Release, matches []matcher.FileMatch) []store.CandidateFile {
	localByIndex := map[int][]store.MediaFile{}
	for _, match := range matches {
		localByIndex[match.ReleaseFileIndex] = match.LocalFiles
	}
	var files []store.CandidateFile
	for fileIndex, releaseFile := range release.Files {
		base := store.CandidateFile{FileIndex: fileIndex, Path: releaseFile.Path, Size: releaseFile.Size}
		locals := localByIndex[fileIndex]
		if len(locals) == 0 {
			files = append(files, base)
			continue
		}
		for _, local := range locals {
			row := base
			row.MediaFileID, row.MediaSize, row.MediaModTime, row.Ambiguous = local.ID, local.Size, local.ModTime, len(locals) > 1
			files = append(files, row)
		}
	}
	return files
}
