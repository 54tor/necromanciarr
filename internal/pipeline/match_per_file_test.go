package pipeline

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"necromanciarr/internal/libraryprovider"
	"necromanciarr/internal/store"
)

func searchStatesByPath(t *testing.T, mediaStore *store.Store, providerIdentity string) map[string]store.FileSearchState {
	t.Helper()
	statesByFile, err := mediaStore.ListValidFileSearches(context.Background(), providerIdentity)
	if err != nil {
		t.Fatal(err)
	}
	statesByPath := map[string]store.FileSearchState{}
	for path, mediaFile := range mediaFilesByPath(t, mediaStore) {
		if state, noted := statesByFile[mediaFile.ID]; noted {
			statesByPath[path] = state
		}
	}
	return statesByPath
}

func querySizes(provider *fakeProvider) [][]int64 {
	sizes := make([][]int64, 0, len(provider.queries))
	for _, query := range provider.queries {
		sizes = append(sizes, query.Sizes)
	}
	return sizes
}

func assertQuerySizes(t *testing.T, provider *fakeProvider, valeurAttendue [][]int64) {
	t.Helper()
	valeurObtenue := querySizes(provider)
	if !slices.EqualFunc(valeurObtenue, valeurAttendue, slices.Equal[[]int64]) {
		t.Fatalf("valeurObtenue queries %v, valeurAttendue %v", valeurObtenue, valeurAttendue)
	}
}

func TestMatchSearchesEachDistinctSizeOnceAndNotesFoundAndNotFound(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/bob/media/a.mkv", 100, 0)
	addMediaFile(t, mediaStore, "/home/bob/media/b.mkv", 100, 0)
	addMediaFile(t, mediaStore, "/home/bob/media/c.mkv", 300, 0)
	provider := &fakeProvider{honourSizes: true, releases: []libraryprovider.Release{release(hashA, "t1", 0, 100)}}

	runCachedMatch(t, context.Background(), cachedMatchDeps(mediaStore, provider, fixedNow))

	assertQuerySizes(t, provider, [][]int64{{100}, {300}})
	valeurAttendue := map[string]store.FileSearchState{
		"/home/bob/media/a.mkv": store.FileSearchFound,
		"/home/bob/media/b.mkv": store.FileSearchFound,
		"/home/bob/media/c.mkv": store.FileSearchNotFound,
	}
	if valeurObtenue := searchStatesByPath(t, mediaStore, cacheProviderIdentity); !maps.Equal(valeurObtenue, valeurAttendue) {
		t.Fatalf("valeurObtenue %v, valeurAttendue %v", valeurObtenue, valeurAttendue)
	}
}

func TestMatchSkipsFilesWithAValidNotFoundState(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/bob/media/a.mkv", 100, 0)
	provider := &fakeProvider{}
	deps := matchDeps(mediaStore, provider)

	runCachedMatch(t, context.Background(), deps)
	second := runCachedMatch(t, context.Background(), deps)

	assertQuerySizes(t, provider, [][]int64{{100}})
	if valeurObtenue := second.CachedSearches; valeurObtenue != 0 {
		t.Fatalf("valeurObtenue %d cached searches, valeurAttendue 0: the stored state alone skips the file", valeurObtenue)
	}
}

func TestMatchSearchesAgainAfterTheFileSizeChanged(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/bob/media/a.mkv", 100, 0)
	provider := &fakeProvider{}
	deps := cachedMatchDeps(mediaStore, provider, fixedNow)

	runCachedMatch(t, context.Background(), deps)
	addMediaFile(t, mediaStore, "/home/bob/media/a.mkv", 150, 0)
	runCachedMatch(t, context.Background(), deps)

	assertQuerySizes(t, provider, [][]int64{{100}, {150}})
}

func TestMatchSearchesAgainWhenTheProviderIdentityChanged(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/bob/media/a.mkv", 100, 0)
	provider := &fakeProvider{}
	deps := cachedMatchDeps(mediaStore, provider, fixedNow)

	runCachedMatch(t, context.Background(), deps)
	deps.ProviderIdentity = ProviderIdentityOf("https://other.example.com/api", "token-a")
	runCachedMatch(t, context.Background(), deps)

	assertQuerySizes(t, provider, [][]int64{{100}, {100}})
}

func TestMatchFreshSearchIgnoresStoredStates(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/bob/media/a.mkv", 100, 0)
	provider := &fakeProvider{}
	deps := cachedMatchDeps(mediaStore, provider, fixedNow)

	runCachedMatch(t, context.Background(), deps)
	runCachedMatch(t, WithFreshSearch(context.Background()), deps)

	assertQuerySizes(t, provider, [][]int64{{100}, {100}})
}

func TestMatchKeepsAssociationsOfBothFilesWhenOneReleaseIsFoundByTwoFiles(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/bob/films/a.mkv", 100, 0)
	addMediaFile(t, mediaStore, "/home/bob/shows/b.mkv", 200, 0)
	pack := release(hashA, "t1", 0, 100, 200)
	provider := &fakeProvider{honourSizes: true, releases: []libraryprovider.Release{pack}}

	runCachedMatch(t, context.Background(), cachedMatchDeps(mediaStore, provider, fixedNow))

	files, err := mediaStore.ListCandidateFiles(context.Background(), candidatesByHash(t, mediaStore)[hashA].ID)
	if err != nil {
		t.Fatal(err)
	}
	var valeurObtenue []int64
	for _, file := range files {
		if file.MediaFileID != 0 {
			valeurObtenue = append(valeurObtenue, file.MediaFileID)
		}
	}
	byPath := mediaFilesByPath(t, mediaStore)
	valeurAttendue := []int64{byPath["/home/bob/films/a.mkv"].ID, byPath["/home/bob/shows/b.mkv"].ID}
	slices.Sort(valeurObtenue)
	slices.Sort(valeurAttendue)
	if !slices.Equal(valeurObtenue, valeurAttendue) {
		t.Fatalf("valeurObtenue associated files %v, valeurAttendue %v", valeurObtenue, valeurAttendue)
	}
}

// cancellingProvider annule l'étape à la deuxième requête, comme un opérateur qui arrête le job.
type cancellingProvider struct {
	cancel context.CancelFunc
	calls  int
}

func (provider *cancellingProvider) Search(ctx context.Context, _ libraryprovider.Query) ([]libraryprovider.Release, error) {
	provider.calls++
	if provider.calls == 2 {
		provider.cancel()
		return nil, ctx.Err()
	}
	return nil, nil
}

func TestMatchCancelledMidSearchKeepsTheStatesAlreadyWritten(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/bob/media/a.mkv", 100, 0)
	addMediaFile(t, mediaStore, "/home/bob/media/b.mkv", 200, 0)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	provider := &cancellingProvider{cancel: cancel}

	_, err := Run(ctx, StageMatch, cachedMatchDeps(mediaStore, provider, fixedNow))

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("valeurObtenue %v, valeurAttendue context.Canceled", err)
	}
	valeurAttendue := map[string]store.FileSearchState{"/home/bob/media/a.mkv": store.FileSearchNotFound}
	if valeurObtenue := searchStatesByPath(t, mediaStore, cacheProviderIdentity); !maps.Equal(valeurObtenue, valeurAttendue) {
		t.Fatalf("valeurObtenue %v, valeurAttendue %v", valeurObtenue, valeurAttendue)
	}
}

func TestMatchRateLimitStopsTheStageWithoutNotingTheCurrentFile(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/bob/media/a.mkv", 100, 0)
	addMediaFile(t, mediaStore, "/home/bob/media/b.mkv", 200, 0)
	rateLimited := &libraryprovider.RateLimitedError{RetryAfter: time.Second}
	provider := &fakeProvider{failOnCall: 2, failure: rateLimited}

	_, err := Run(context.Background(), StageMatch, cachedMatchDeps(mediaStore, provider, fixedNow))

	var resumable *ResumableError
	if !errors.As(err, &resumable) || !errors.Is(err, libraryprovider.ErrUnavailable) || resumable.RetryAfter != time.Second {
		t.Fatalf("valeurObtenue %v, valeurAttendue a resumable provider-unavailable error", err)
	}
	valeurAttendue := map[string]store.FileSearchState{"/home/bob/media/a.mkv": store.FileSearchNotFound}
	if valeurObtenue := searchStatesByPath(t, mediaStore, cacheProviderIdentity); !maps.Equal(valeurObtenue, valeurAttendue) {
		t.Fatalf("valeurObtenue %v, valeurAttendue %v", valeurObtenue, valeurAttendue)
	}
}

func associatedFileIDs(t *testing.T, mediaStore *store.Store, infohash string) []int64 {
	t.Helper()
	files, err := mediaStore.ListCandidateFiles(context.Background(), candidatesByHash(t, mediaStore)[infohash].ID)
	if err != nil {
		t.Fatal(err)
	}
	var mediaFileIDs []int64
	for _, file := range files {
		if file.MediaFileID != 0 {
			mediaFileIDs = append(mediaFileIDs, file.MediaFileID)
		}
	}
	slices.Sort(mediaFileIDs)
	return mediaFileIDs
}

func fileIDsOf(t *testing.T, mediaStore *store.Store, paths ...string) []int64 {
	t.Helper()
	byPath := mediaFilesByPath(t, mediaStore)
	mediaFileIDs := make([]int64, 0, len(paths))
	for _, path := range paths {
		mediaFileIDs = append(mediaFileIDs, byPath[path].ID)
	}
	slices.Sort(mediaFileIDs)
	return mediaFileIDs
}

func TestMatchKeepsTheAssociationFoundInAnEarlierRunWhenAnotherFileIsSearched(t *testing.T) {
	for name, paths := range map[string][2]string{
		"small file searched first": {"/home/bob/a/small.mkv", "/home/bob/z/large.mkv"},
		"large file searched first": {"/home/bob/z/small.mkv", "/home/bob/a/large.mkv"},
	} {
		t.Run(name, func(t *testing.T) {
			mediaStore := openTestStore(t)
			addMediaFile(t, mediaStore, paths[0], 100, 0)
			addMediaFile(t, mediaStore, paths[1], 200, 0)
			pack := release(hashA, "t1", 0, 100, 200)
			stopping := &fakeProvider{honourSizes: true, releases: []libraryprovider.Release{pack}, failOnCall: 2, failure: &libraryprovider.RateLimitedError{}}
			if _, err := Run(context.Background(), StageMatch, matchDeps(mediaStore, stopping)); err == nil {
				t.Fatal("valeurObtenue a complete first run, valeurAttendue a stop after the first file")
			}
			resumed := &fakeProvider{honourSizes: true, releases: []libraryprovider.Release{pack}}

			runCachedMatch(t, context.Background(), matchDeps(mediaStore, resumed))

			valeurAttendue := fileIDsOf(t, mediaStore, paths[0], paths[1])
			if valeurObtenue := associatedFileIDs(t, mediaStore, hashA); len(resumed.queries) != 1 || !slices.Equal(valeurObtenue, valeurAttendue) {
				t.Fatalf("valeurObtenue %d queries, associations %v, valeurAttendue 1 query and %v", len(resumed.queries), valeurObtenue, valeurAttendue)
			}
		})
	}
}

func TestMatchDropsTheStoredAssociationOfAFileWhoseSizeChanged(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/bob/media/kept.mkv", 100, 0)
	addMediaFile(t, mediaStore, "/home/bob/media/changed.mkv", 200, 0)
	provider := &fakeProvider{honourSizes: true, releases: []libraryprovider.Release{release(hashA, "t1", 0, 100, 200)}}
	deps := matchDeps(mediaStore, provider)
	runCachedMatch(t, context.Background(), deps)
	addMediaFile(t, mediaStore, "/home/bob/media/changed.mkv", 250, 0)

	runCachedMatch(t, context.Background(), deps)
	queriesAfterResearch := len(provider.queries)
	runCachedMatch(t, context.Background(), deps)

	valeurAttendue := fileIDsOf(t, mediaStore, "/home/bob/media/kept.mkv")
	valeurObtenue := associatedFileIDs(t, mediaStore, hashA)
	if !slices.Equal(valeurObtenue, valeurAttendue) || candidatesByHash(t, mediaStore)[hashA].State != store.CandidateMatched {
		t.Fatalf("valeurObtenue associations %v state %s, valeurAttendue %v and matched", valeurObtenue, candidatesByHash(t, mediaStore)[hashA].State, valeurAttendue)
	}
	if extraQueries := len(provider.queries) - queriesAfterResearch; extraQueries != 0 {
		t.Fatalf("valeurObtenue %d queries on the third run, valeurAttendue 0", extraQueries)
	}
}

func TestMatchSearchesAFileOfANewlyStaleCandidateOnlyOnce(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/bob/media/a.mkv", 100, 0)
	provider := &fakeProvider{honourSizes: true, releases: []libraryprovider.Release{release(hashA, "t1", 0, 100)}}
	deps := matchDeps(mediaStore, provider)
	runCachedMatch(t, context.Background(), deps)
	touched := store.MediaFile{Path: "/home/bob/media/a.mkv", Size: 100, ModTime: fixedNow.Add(time.Second)}
	if err := mediaStore.UpsertMediaFile(context.Background(), touched); err != nil {
		t.Fatal(err)
	}
	provider.releases = []libraryprovider.Release{release(hashB, "t1", 0, 100)}

	runCachedMatch(t, context.Background(), deps)
	runCachedMatch(t, context.Background(), deps)

	assertQuerySizes(t, provider, [][]int64{{100}, {100}})
	if valeurObtenue := candidatesByHash(t, mediaStore)[hashA].State; valeurObtenue != store.CandidateStale {
		t.Fatalf("valeurObtenue %s, valeurAttendue the vanished release left stale", valeurObtenue)
	}
}
