package pipeline

import (
	"context"
	"slices"
	"testing"

	"necromanciarr/internal/libraryprovider"
)

func TestMatch_sendsOneSizeOnlyQueryPerDistinctSize(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/u/films/a.mkv", 100, 0)
	addMediaFile(t, mediaStore, "/home/u/films/b.mkv", 300, 0)
	addMediaFile(t, mediaStore, "/home/u/shows/c.mkv", 200, 0)
	provider := &fakeProvider{honourSizes: true}

	if _, err := Run(context.Background(), StageMatch, matchDeps(mediaStore, provider)); err != nil {
		t.Fatal(err)
	}

	valeurAttendue := [][]int64{{100}, {300}, {200}}
	if len(provider.queries) != len(valeurAttendue) {
		t.Fatalf("valeurObtenue %d queries, valeurAttendue %d", len(provider.queries), len(valeurAttendue))
	}
	for queryIndex, query := range provider.queries {
		if query.TMDBID != 0 || query.TVDBID != 0 || query.IMDBID != "" || query.Text != "" || query.Tracker != "" || !slices.Equal(query.Sizes, valeurAttendue[queryIndex]) {
			t.Fatalf("valeurObtenue query %+v, valeurAttendue sizes %v and no id", query, valeurAttendue[queryIndex])
		}
	}
}

func TestMatch_sameSizeInTwoFoldersDoesNotLeakAssociations(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/u/films/a.mkv", 100, 0)
	addMediaFile(t, mediaStore, "/home/u/shows/b.mkv", 100, 0)
	addMediaFile(t, mediaStore, "/home/u/shows/c.mkv", 200, 0)
	provider := &fakeProvider{honourSizes: true, releases: []libraryprovider.Release{release(hashA, "t1", 0, 200)}}

	if _, err := Run(context.Background(), StageMatch, matchDeps(mediaStore, provider)); err != nil {
		t.Fatal(err)
	}

	assertCandidateFileCount(t, mediaStore, hashA, 1)
}

func TestSearchCacheKey_versionIsThree(t *testing.T) {
	if valeurObtenue := searchCacheKeyVersion; valeurObtenue != 3 {
		t.Fatalf("valeurObtenue %d, valeurAttendue 3", valeurObtenue)
	}
}
