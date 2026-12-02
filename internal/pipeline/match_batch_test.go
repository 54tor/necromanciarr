package pipeline

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"testing"

	"necromanciarr/internal/libraryprovider"
	"necromanciarr/internal/store"
)

func batchedMatchDeps(mediaStore *store.Store, provider providerSearcher) Deps {
	deps := cachedMatchDeps(mediaStore, provider, fixedNow)
	deps.SizesPerSearch = 0
	return deps
}

func TestMatchSendsAllSizesInOneQueryAndNotesEachFile(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/bob/media/a.mkv", 100, 0)
	addMediaFile(t, mediaStore, "/home/bob/media/b.mkv", 200, 0)
	addMediaFile(t, mediaStore, "/home/bob/media/c.mkv", 300, 0)
	provider := &fakeProvider{honourSizes: true, releases: []libraryprovider.Release{release(hashA, "t1", 0, 100), release(hashB, "t1", 0, 300)}}

	runCachedMatch(t, context.Background(), batchedMatchDeps(mediaStore, provider))

	assertQuerySizes(t, provider, [][]int64{{100, 200, 300}})
	valeurAttendue := map[string]store.FileSearchState{
		"/home/bob/media/a.mkv": store.FileSearchFound,
		"/home/bob/media/b.mkv": store.FileSearchNotFound,
		"/home/bob/media/c.mkv": store.FileSearchFound,
	}
	if valeurObtenue := searchStatesByPath(t, mediaStore, cacheProviderIdentity); !maps.Equal(valeurObtenue, valeurAttendue) {
		t.Fatalf("valeurObtenue %v, valeurAttendue %v", valeurObtenue, valeurAttendue)
	}
	if valeurObtenue := provider.queries[0].MaxPages; valeurObtenue != 3*libraryprovider.DefaultMaxPages {
		t.Fatalf("valeurObtenue %d pages, valeurAttendue the page ceiling of three single-size queries", valeurObtenue)
	}
}

func TestMatchSplitsMoreSizesThanTheContractAllowsIntoSeveralQueries(t *testing.T) {
	mediaStore := openTestStore(t)
	sizeCount := libraryprovider.MaxSizesPerQuery + 1
	for sizeIndex := range sizeCount {
		addMediaFile(t, mediaStore, fmt.Sprintf("/home/bob/media/%03d.mkv", sizeIndex), int64(1000+sizeIndex), 0)
	}
	provider := &fakeProvider{honourSizes: true}

	runCachedMatch(t, context.Background(), batchedMatchDeps(mediaStore, provider))

	valeurAttendue := []int{libraryprovider.MaxSizesPerQuery, 1}
	valeurObtenue := []int{}
	for _, sizes := range querySizes(provider) {
		valeurObtenue = append(valeurObtenue, len(sizes))
	}
	if !slices.Equal(valeurObtenue, valeurAttendue) {
		t.Fatalf("valeurObtenue sizes per query %v, valeurAttendue %v", valeurObtenue, valeurAttendue)
	}
}

func TestMatchSearchesEachSizeAloneWhenTheBatchFails(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/bob/media/a.mkv", 100, 0)
	addMediaFile(t, mediaStore, "/home/bob/media/b.mkv", 200, 0)
	provider := &fakeProvider{honourSizes: true, alwaysFailSize: 200, releases: []libraryprovider.Release{release(hashA, "t1", 0, 100)}}

	valeurObtenue := runCachedMatch(t, context.Background(), batchedMatchDeps(mediaStore, provider))

	assertQuerySizes(t, provider, [][]int64{{100, 200}, {100}, {200}})
	etatsAttendus := map[string]store.FileSearchState{"/home/bob/media/a.mkv": store.FileSearchFound}
	if etatsObtenus := searchStatesByPath(t, mediaStore, cacheProviderIdentity); !maps.Equal(etatsObtenus, etatsAttendus) {
		t.Fatalf("valeurObtenue %v, valeurAttendue %v: the failed size keeps no state", etatsObtenus, etatsAttendus)
	}
	if valeurObtenue.Failed != 1 || valeurObtenue.Reasons[ReasonSearchFailed] != 1 {
		t.Fatalf("valeurObtenue %d failed, valeurAttendue 1", valeurObtenue.Failed)
	}
}

func TestMatchServesEachSizeOfABatchFromTheCacheOnAFreshStateRun(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/bob/media/a.mkv", 100, 0)
	addMediaFile(t, mediaStore, "/home/bob/media/b.mkv", 200, 0)
	provider := &fakeProvider{honourSizes: true, releases: []libraryprovider.Release{release(hashA, "t1", 0, 100)}}
	deps := batchedMatchDeps(mediaStore, provider)
	runCachedMatch(t, context.Background(), deps)
	if err := mediaStore.ClearFileSearches(context.Background()); err != nil {
		t.Fatal(err)
	}

	valeurObtenue := runCachedMatch(t, context.Background(), deps)

	assertQuerySizes(t, provider, [][]int64{{100, 200}})
	if valeurObtenue.CachedSearches != 2 {
		t.Fatalf("valeurObtenue %d cached searches, valeurAttendue 2", valeurObtenue.CachedSearches)
	}
}

func TestMatch_storesSameAsByFileIndex(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/bob/media/a.mkv", 100, 0)
	addMediaFile(t, mediaStore, "/home/bob/media/b.mkv", 200, 0)
	equivalent := hashB
	withEquivalent := release(hashA, "t1", 0, 100, 200)
	withEquivalent.Files[1].SameAs = []libraryprovider.SameAsFile{{Infohash: equivalent, Tracker: "t2", Path: "b.mkv"}}
	provider := &fakeProvider{honourSizes: true, releases: []libraryprovider.Release{withEquivalent}}

	runCachedMatch(t, context.Background(), batchedMatchDeps(mediaStore, provider))

	candidates, err := mediaStore.ListCandidatesByState(context.Background(), store.CandidateMatched)
	if err != nil || len(candidates) != 1 {
		t.Fatalf("candidates = %v, err = %v", candidates, err)
	}
	valeurAttendue := map[int][]string{1: {equivalent}}
	if valeurObtenue := SameAsOf(candidates[0]); !maps.EqualFunc(valeurObtenue, valeurAttendue, slices.Equal) {
		t.Fatalf("valeurObtenue %v, valeurAttendue %v", valeurObtenue, valeurAttendue)
	}
}

func TestSameAsOf_toleratesOldAndBrokenProviderJSON(t *testing.T) {
	for name, providerJSON := range map[string]string{"old summary": `{"tmdb":1}`, "broken json": `{`} {
		if valeurObtenue := SameAsOf(store.Candidate{ProviderJSON: providerJSON}); len(valeurObtenue) != 0 {
			t.Errorf("%s: valeurObtenue %v, valeurAttendue an empty table", name, valeurObtenue)
		}
	}
}
