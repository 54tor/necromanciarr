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
	// ReasonUpdateDeferred n'est plus compté depuis la recherche par fichier ; gardé pour les rapports déjà enregistrés.
	ReasonUpdateDeferred = "update_deferred_incomplete_run"
	// ReasonTorznabNoExactSize compte chaque .torrent d'indexeur dont aucun fichier n'a la taille exacte d'un fichier
	// local du groupe : il est écarté, jamais enregistré.
	ReasonTorznabNoExactSize = "torznab_no_exact_size"
)

// candidateKey identifie un candidat : le même infohash sur deux trackers donne deux entrées distinctes.
type candidateKey struct {
	infohash, tracker string
}

// matchRun porte une exécution de Match : candidats connus, résultat de chaque enregistrement et état des fichiers.
type matchRun struct {
	deps     Deps
	result   *Result
	known    map[candidateKey]int64
	outcomes map[candidateKey]store.SaveOutcome
	states   map[int64]store.FileSearchState
	now      time.Time
}

// runMatch périme chaque candidat dont un fichier a changé, puis cherche chez le fournisseur les fichiers sans état
// valide, une requête par taille distincte, et note l'état de chaque fichier (found ou not_found) après avoir enregistré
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
	run, revive, err := newMatchRun(ctx, deps, &result, files, now)
	if err != nil {
		return result, err
	}
	searchErr := run.searchAllSizes(ctx, filesToSearch(files, run.states, revive))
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

// newMatchRun lit les candidats et les états de recherche ; revive donne les fichiers found d'un candidat périmé
// qu'une nouvelle recherche peut réassocier.
func newMatchRun(ctx context.Context, deps Deps, result *Result, files []store.MediaFile, now time.Time) (*matchRun, map[int64]bool, error) {
	states, err := fileStates(ctx, deps)
	if err != nil {
		return nil, nil, err
	}
	candidates, err := deps.Store.ListCandidatesByState(ctx)
	if err != nil {
		return nil, nil, err
	}
	revive, err := filesOfStaleCandidates(ctx, deps, candidates, files)
	if err != nil {
		return nil, nil, err
	}
	run := &matchRun{
		deps: deps, result: result, known: candidateKeysOf(candidates), outcomes: map[candidateKey]store.SaveOutcome{},
		states: states, now: now,
	}
	return run, revive, nil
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

// filesOfStaleCandidates rend les fichiers associés à un candidat périmé et de la même taille qu'à l'association :
// seule une nouvelle recherche réassocie le candidat (fichier touché sans changer de taille).
func filesOfStaleCandidates(ctx context.Context, deps Deps, candidates []store.Candidate, files []store.MediaFile) (map[int64]bool, error) {
	sizeByFile := map[int64]int64{}
	for _, file := range files {
		sizeByFile[file.ID] = file.Size
	}
	revive := map[int64]bool{}
	for _, candidate := range candidates {
		if candidate.State != store.CandidateStale {
			continue
		}
		associations, err := deps.Store.ListCandidateFiles(ctx, candidate.ID)
		if err != nil {
			return nil, err
		}
		for _, association := range associations {
			sameSizeAsAssociated := association.MediaFileID != 0 && sizeByFile[association.MediaFileID] == association.MediaSize
			if sameSizeAsAssociated {
				revive[association.MediaFileID] = true
			}
		}
	}
	return revive, nil
}

// filesToSearch rend, triés par chemin et regroupés par taille, les fichiers de taille connue sans état valide ; un
// fichier found d'un candidat périmé (revive) est recherché.
func filesToSearch(files []store.MediaFile, states map[int64]store.FileSearchState, revive map[int64]bool) [][]store.MediaFile {
	sortedFiles := slices.SortedFunc(slices.Values(files), func(left, right store.MediaFile) int { return cmp.Compare(left.Path, right.Path) })
	var sizeGroups [][]store.MediaFile
	groupIndexBySize := map[int64]int{}
	for _, file := range sortedFiles {
		state, hasState := states[file.ID]
		mustRevive := state == store.FileSearchFound && revive[file.ID]
		if file.Size <= 0 || (hasState && !mustRevive) {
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

// searchAllSizes cherche chaque taille l'une après l'autre ; une erreur d'arrêt interrompt l'étape.
func (run *matchRun) searchAllSizes(ctx context.Context, sizeGroups [][]store.MediaFile) error {
	for groupIndex, sameSize := range sizeGroups {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := run.searchOneSize(ctx, groupIndex, len(sizeGroups), sameSize); err != nil {
			return err
		}
	}
	reportProgress(ctx, run.result, len(sizeGroups), len(sizeGroups), "")
	return nil
}

// searchOneSize cherche une taille, enregistre les releases retenues puis note l'état des fichiers de cette taille.
func (run *matchRun) searchOneSize(ctx context.Context, groupIndex, groupCount int, sameSize []store.MediaFile) error {
	releases, answered, err := run.releasesOfSize(ctx, groupIndex, groupCount, sameSize)
	if err != nil || !answered {
		return err
	}
	run.result.Processed++
	return run.noteFileStates(ctx, releases, sameSize)
}

// releasesOfSize rend la réponse du cache ou du fournisseur ; answered est faux après un échec compté (search_failed).
func (run *matchRun) releasesOfSize(ctx context.Context, groupIndex, groupCount int, sameSize []store.MediaFile) ([]libraryprovider.Release, bool, error) {
	query := libraryprovider.Query{Sizes: []int64{sameSize[0].Size}}
	fileName := path.Base(sameSize[0].Path)
	queryKey := searchCacheKey(run.deps.ProviderIdentity, query)
	if releases, cached := lookupSearch(ctx, run.deps, queryKey); cached {
		reportProgress(ctx, run.result, groupIndex, groupCount, fileName+" (cache)")
		run.result.CachedSearches++
		return releases, true, nil
	}
	reportProgress(ctx, run.result, groupIndex, groupCount, fileName)
	releases, err := run.deps.Sources.Search(ctx, query)
	if err != nil {
		if stopErr := stopError(StageMatch, err); stopErr != nil {
			return nil, false, stopErr
		}
		run.result.Failed++
		run.result.count(ReasonSearchFailed, 1)
		return nil, false, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	storeSearch(ctx, run.deps, queryKey, releases)
	return releases, true, nil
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
func (run *matchRun) saveReleaseForFiles(ctx context.Context, release libraryprovider.Release, matches []matcher.FileMatch) error {
	key := candidateKey{infohash: release.Infohash, tracker: release.Tracker}
	persistContext := context.WithoutCancel(ctx)
	files := candidateFiles(release, matches)
	if candidateID, isKnown := run.known[key]; isKnown {
		stored, err := run.deps.Store.ListCandidateFiles(persistContext, candidateID)
		if err != nil {
			return err
		}
		files = mergeAssociations(release, stored, files)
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
}

func candidateOf(release libraryprovider.Release) (store.Candidate, error) {
	summary, err := json.Marshal(providerSummary{TMDBID: release.TMDBID, TVDBID: release.TVDBID, IMDBID: release.IMDBID})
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
