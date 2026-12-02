package pipeline

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"necromanciarr/internal/libraryprovider"
	"necromanciarr/internal/progress"
	"necromanciarr/internal/store"
)

var cacheProviderIdentity = ProviderIdentityOf("https://provider.example.com/api", "token-a")

func cachedMatchDeps(mediaStore Store, provider providerSearcher, now time.Time) Deps {
	return Deps{
		Store: mediaStore, Sources: fakeChain{searcher: provider}, ProviderIdentity: cacheProviderIdentity,
		SizesPerSearch: oneSizePerSearch, Now: func() time.Time { return now },
	}
}

func runCachedMatch(t *testing.T, ctx context.Context, deps Deps) Result {
	t.Helper()
	result, err := Run(ctx, StageMatch, deps)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// forgetFileStates efface les états de recherche pour que l'exécution suivante consulte le cache.
func forgetFileStates(t *testing.T, mediaStore *store.Store) {
	t.Helper()
	if err := mediaStore.ClearFileSearches(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func assertProviderCalls(t *testing.T, provider *fakeProvider, valeurAttendue int) {
	t.Helper()
	if valeurObtenue := len(provider.queries); valeurObtenue != valeurAttendue {
		t.Fatalf("provider calls: valeurObtenue %d, valeurAttendue %d", valeurObtenue, valeurAttendue)
	}
}

func TestMatchServesARepeatedGroupFromTheCache(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/u/media/a.mkv", 100, 1)
	provider := &fakeProvider{releases: []libraryprovider.Release{release(hashA, "t1", 1, 100)}}
	deps := cachedMatchDeps(mediaStore, provider, fixedNow)

	runCachedMatch(t, context.Background(), deps)
	forgetFileStates(t, mediaStore)
	second := runCachedMatch(t, context.Background(), deps)

	assertProviderCalls(t, provider, 1)
	if second.Processed != 1 || second.CachedSearches != 1 || second.CandidatesUnchanged != 1 {
		t.Fatalf("valeurObtenue %+v, valeurAttendue processed 1, cached 1, unchanged 1", second)
	}
}

func TestMatchDoesNotCacheAFailedSearch(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/u/media/a.mkv", 100, 1)
	provider := &fakeProvider{failOnCall: 1, failure: errFakeSearch}
	deps := cachedMatchDeps(mediaStore, provider, fixedNow)

	first := runCachedMatch(t, context.Background(), deps)
	second := runCachedMatch(t, context.Background(), deps)

	assertProviderCalls(t, provider, 2)
	if first.Failed != 1 || second.CachedSearches != 0 {
		t.Fatalf("valeurObtenue failed %d cached %d, valeurAttendue failed 1 cached 0", first.Failed, second.CachedSearches)
	}
}

func TestMatchDoesNotCacheACancelledSearch(t *testing.T) {
	assertStoppedSearchIsNotCached(t, context.Canceled)
}

func TestMatchDoesNotCacheARefusedSearch(t *testing.T) {
	assertStoppedSearchIsNotCached(t, libraryprovider.ErrAccessDenied)
}

func assertStoppedSearchIsNotCached(t *testing.T, stopFailure error) {
	t.Helper()
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/u/media/a.mkv", 100, 1)
	provider := &fakeProvider{failOnCall: 1, failure: stopFailure}
	deps := cachedMatchDeps(mediaStore, provider, fixedNow)

	if _, err := Run(context.Background(), StageMatch, deps); !errors.Is(err, stopFailure) {
		t.Fatalf("valeurObtenue %v, valeurAttendue %v", err, stopFailure)
	}
	second := runCachedMatch(t, context.Background(), deps)

	assertProviderCalls(t, provider, 2)
	if valeurObtenue := second.CachedSearches; valeurObtenue != 0 {
		t.Fatalf("valeurObtenue %d, valeurAttendue 0", valeurObtenue)
	}
}

func TestMatchCachesAnEmptyAnswer(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/u/media/a.mkv", 100, 1)
	provider := &fakeProvider{}
	deps := cachedMatchDeps(mediaStore, provider, fixedNow)

	runCachedMatch(t, context.Background(), deps)
	forgetFileStates(t, mediaStore)
	second := runCachedMatch(t, context.Background(), deps)

	assertProviderCalls(t, provider, 1)
	if valeurObtenue := second.CachedSearches; valeurObtenue != 1 {
		t.Fatalf("valeurObtenue %d, valeurAttendue 1", valeurObtenue)
	}
}

func TestMatchWithAChangedFileSizeSearchesAgain(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/u/media/a.mkv", 100, 1)
	provider := &fakeProvider{}
	deps := cachedMatchDeps(mediaStore, provider, fixedNow)

	runCachedMatch(t, context.Background(), deps)
	addMediaFile(t, mediaStore, "/home/u/media/a.mkv", 150, 1)
	second := runCachedMatch(t, context.Background(), deps)

	assertProviderCalls(t, provider, 2)
	if valeurObtenue := second.CachedSearches; valeurObtenue != 0 {
		t.Fatalf("valeurObtenue %d, valeurAttendue 0", valeurObtenue)
	}
}

func TestMatchWithAnotherProviderSearchesAgain(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/u/media/a.mkv", 100, 1)
	provider := &fakeProvider{}
	deps := cachedMatchDeps(mediaStore, provider, fixedNow)

	runCachedMatch(t, context.Background(), deps)
	deps.ProviderIdentity = ProviderIdentityOf("https://other.example.com/api", "token-a")
	second := runCachedMatch(t, context.Background(), deps)

	assertProviderCalls(t, provider, 2)
	if valeurObtenue := second.CachedSearches; valeurObtenue != 0 {
		t.Fatalf("valeurObtenue %d, valeurAttendue 0", valeurObtenue)
	}
}

func TestMatchWithoutProviderIdentityDoesNotCache(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/u/media/a.mkv", 100, 1)
	provider := &fakeProvider{}
	deps := cachedMatchDeps(mediaStore, provider, fixedNow)
	deps.ProviderIdentity = ""

	runCachedMatch(t, context.Background(), deps)
	forgetFileStates(t, mediaStore)
	runCachedMatch(t, context.Background(), deps)

	assertProviderCalls(t, provider, 2)
}

func TestMatchFreshSearchBypassesTheReadButRewritesTheCache(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/u/media/a.mkv", 100, 1)
	provider := &fakeProvider{}
	day := 24 * time.Hour

	runCachedMatch(t, context.Background(), cachedMatchDeps(mediaStore, provider, fixedNow))
	fresh := runCachedMatch(t, WithFreshSearch(context.Background()), cachedMatchDeps(mediaStore, provider, fixedNow.Add(6*day)))
	forgetFileStates(t, mediaStore)
	afterFirstExpiry := runCachedMatch(t, context.Background(), cachedMatchDeps(mediaStore, provider, fixedNow.Add(8*day)))

	assertProviderCalls(t, provider, 2)
	if fresh.CachedSearches != 0 || afterFirstExpiry.CachedSearches != 1 {
		t.Fatalf("valeurObtenue fresh %d then %d, valeurAttendue 0 then 1", fresh.CachedSearches, afterFirstExpiry.CachedSearches)
	}
}

func TestMatchStillSucceedsWhenTheAnswerIsTooLargeToCache(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/u/media/a.mkv", 100, 1)
	provider := &fakeProvider{releases: []libraryprovider.Release{oversizedRelease()}}
	deps := cachedMatchDeps(mediaStore, provider, fixedNow)

	first := runCachedMatch(t, context.Background(), deps)
	forgetFileStates(t, mediaStore)
	runCachedMatch(t, context.Background(), deps)

	assertProviderCalls(t, provider, 2)
	if first.Processed != 1 || first.Failed != 0 || first.CandidatesCreated != 1 {
		t.Fatalf("valeurObtenue %+v, valeurAttendue processed 1, failed 0, created 1", first)
	}
}

func oversizedRelease() libraryprovider.Release {
	const fileCount = 3000
	oversized := release(hashA, "t1", 1, 100)
	longPath := strings.Repeat("p", 1000)
	for range fileCount {
		oversized.Files = append(oversized.Files, libraryprovider.ReleaseFile{Path: longPath, Size: 7})
	}
	return oversized
}

func TestMatchProgressLabelsACachedGroup(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/u/media/a.mkv", 100, 1)
	deps := cachedMatchDeps(mediaStore, &fakeProvider{}, fixedNow)
	runCachedMatch(t, context.Background(), deps)
	forgetFileStates(t, mediaStore)
	var snapshots []progress.Snapshot

	runCachedMatch(t, contextWithRecorder(&snapshots), deps)

	valeurAttendue := "a.mkv (cache)"
	for _, snapshot := range snapshots {
		if snapshot.Current == valeurAttendue {
			return
		}
	}
	t.Fatalf("valeurObtenue %+v, valeurAttendue a snapshot with Current %q", snapshots, valeurAttendue)
}

// unreadableCacheStore fait échouer chaque lecture du cache, comme une base momentanément indisponible.
type unreadableCacheStore struct {
	*store.Store
}

var errFakeCacheRead = errors.New("fake store: cache unreadable")

func (unreadable unreadableCacheStore) GetProviderSearchCache(context.Context, string, time.Time) ([]byte, bool, error) {
	return nil, false, errFakeCacheRead
}

func TestMatchSearchesTheProviderWhenTheCacheCannotBeRead(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/u/media/a.mkv", 100, 1)
	provider := &fakeProvider{releases: []libraryprovider.Release{release(hashA, "t1", 1, 100)}}
	deps := cachedMatchDeps(unreadableCacheStore{Store: mediaStore}, provider, fixedNow)

	runCachedMatch(t, context.Background(), deps)
	forgetFileStates(t, mediaStore)
	second := runCachedMatch(t, context.Background(), deps)

	assertProviderCalls(t, provider, 2)
	if second.Processed != 1 || second.CachedSearches != 0 || second.CandidatesUnchanged != 1 {
		t.Fatalf("valeurObtenue %+v, valeurAttendue processed 1, cached 0, unchanged 1", second)
	}
}

func TestProviderIdentityDoesNotContainTheURL(t *testing.T) {
	valeurObtenue := ProviderIdentityOf("https://provider.example.com/api", "token-a")

	if strings.Contains(valeurObtenue, "example.com") || strings.Contains(valeurObtenue, "token-a") || len(valeurObtenue) != 64 {
		t.Fatalf("valeurObtenue %q, valeurAttendue a 64-character hex digest", valeurObtenue)
	}
}

func TestProviderIdentityChangesWithTheToken(t *testing.T) {
	sameURL := "https://provider.example.com/api"
	query := libraryprovider.Query{TMDBID: 1, Sizes: []int64{100}}

	keyWithFirstToken := searchCacheKey(ProviderIdentityOf(sameURL, "token-a"), query)
	keyWithSecondToken := searchCacheKey(ProviderIdentityOf(sameURL, "token-b"), query)

	if keyWithFirstToken == keyWithSecondToken {
		t.Fatalf("valeurObtenue identical keys %q, valeurAttendue different keys", keyWithFirstToken)
	}
}

func TestSearchCacheKeyCoversTheWholeQuery(t *testing.T) {
	base := libraryprovider.Query{TMDBID: 1, Sizes: []int64{100}}
	withIMDB, withTracker := base, base
	withIMDB.IMDBID = "tt0000001"
	withTracker.Tracker = "t1"

	baseKey := searchCacheKey(cacheProviderIdentity, base)

	for name, variant := range map[string]libraryprovider.Query{"imdb": withIMDB, "tracker": withTracker} {
		if valeurObtenue := searchCacheKey(cacheProviderIdentity, variant); valeurObtenue == baseKey {
			t.Fatalf("%s: valeurObtenue same key as the base query, valeurAttendue a different key", name)
		}
	}
}

func TestMatchRefreshWithAnOversizedAnswerDropsTheStaleCachedAnswer(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/u/media/a.mkv", 100, 1)
	provider := &fakeProvider{releases: []libraryprovider.Release{release(hashA, "t1", 1, 100)}}
	deps := cachedMatchDeps(mediaStore, provider, fixedNow)

	runCachedMatch(t, context.Background(), deps)
	provider.releases = []libraryprovider.Release{oversizedRelease()}
	runCachedMatch(t, WithFreshSearch(context.Background()), deps)
	forgetFileStates(t, mediaStore)
	third := runCachedMatch(t, context.Background(), deps)

	assertProviderCalls(t, provider, 3)
	if valeurObtenue := third.CachedSearches; valeurObtenue != 0 {
		t.Fatalf("valeurObtenue %d, valeurAttendue 0", valeurObtenue)
	}
}

// unwritableCacheStore fait échouer chaque écriture du cache après une recherche réussie.
type unwritableCacheStore struct {
	*store.Store
}

var errFakeCacheWrite = errors.New("fake store: cache unwritable")

func (unwritable unwritableCacheStore) PutProviderSearchCache(context.Context, string, []byte, time.Time) error {
	return errFakeCacheWrite
}

func TestMatchRefreshWhoseCacheWriteFailsDropsTheStaleCachedAnswer(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/u/media/a.mkv", 100, 1)
	provider := &fakeProvider{}

	runCachedMatch(t, context.Background(), cachedMatchDeps(mediaStore, provider, fixedNow))
	refreshed := runCachedMatch(t, WithFreshSearch(context.Background()), cachedMatchDeps(unwritableCacheStore{Store: mediaStore}, provider, fixedNow))
	forgetFileStates(t, mediaStore)
	third := runCachedMatch(t, context.Background(), cachedMatchDeps(mediaStore, provider, fixedNow))

	assertProviderCalls(t, provider, 3)
	if refreshed.Processed != 1 || third.CachedSearches != 0 {
		t.Fatalf("valeurObtenue processed %d cached %d, valeurAttendue processed 1 cached 0", refreshed.Processed, third.CachedSearches)
	}
}

// answerAfterCancelProvider attend l'arrêt de l'étape puis rend une réponse réussie.
type answerAfterCancelProvider struct {
	releases []libraryprovider.Release
}

func (provider answerAfterCancelProvider) Search(ctx context.Context, _ libraryprovider.Query) ([]libraryprovider.Release, error) {
	<-ctx.Done()
	return provider.releases, nil
}

func TestMatchDoesNotCacheAnAnswerReceivedAfterTheLockIsLost(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/u/media/a.mkv", 100, 1)
	stealing := &lockStealingStore{Store: mediaStore}
	deps := lockLostDeps(stealing, answerAfterCancelProvider{releases: []libraryprovider.Release{release(hashA, "t1", 1, 100)}})
	deps.ProviderIdentity = cacheProviderIdentity

	if _, err := Run(context.Background(), StageMatch, deps); !errors.Is(err, ErrLockLost) {
		t.Fatalf("valeurObtenue %v, valeurAttendue ErrLockLost", err)
	}

	queryKey := searchCacheKey(cacheProviderIdentity, libraryprovider.Query{Sizes: []int64{100}})
	_, valeurObtenue, err := mediaStore.GetProviderSearchCache(context.Background(), queryKey, fixedNow)
	if err != nil || valeurObtenue {
		t.Fatalf("valeurObtenue found %t (%v), valeurAttendue no cached answer", valeurObtenue, err)
	}
}
