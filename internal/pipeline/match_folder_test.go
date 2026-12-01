package pipeline

import (
	"context"
	"slices"
	"testing"

	"necromanciarr/internal/libraryprovider"
)

func TestSearchGroups_sendsOneSizeOnlyQueryPerFolder(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/u/films/a.mkv", 100, 0)
	addMediaFile(t, mediaStore, "/home/u/films/b.mkv", 300, 0)
	addMediaFile(t, mediaStore, "/home/u/shows/c.mkv", 200, 0)
	provider := &fakeProvider{honourSizes: true}

	if _, err := Run(context.Background(), StageMatch, matchDeps(mediaStore, provider)); err != nil {
		t.Fatal(err)
	}

	valeurAttendue := [][]int64{{100, 300}, {200}}
	if len(provider.queries) != len(valeurAttendue) {
		t.Fatalf("valeurObtenue %d queries, valeurAttendue %d", len(provider.queries), len(valeurAttendue))
	}
	for queryIndex, query := range provider.queries {
		if query.TMDBID != 0 || query.TVDBID != 0 || !slices.Equal(query.Sizes, valeurAttendue[queryIndex]) {
			t.Fatalf("valeurObtenue query %+v, valeurAttendue sizes %v and no id", query, valeurAttendue[queryIndex])
		}
	}
}

func TestSearchGroups_sameSizeInTwoFoldersDoesNotLeakAssociations(t *testing.T) {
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

func TestSearchCacheKey_changesOnlyForTheFolderWhoseSizesChanged(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/u/films/a.mkv", 100, 0)
	addMediaFile(t, mediaStore, "/home/u/shows/b.mkv", 200, 0)
	before := folderCacheKeys(t, mediaStore)

	addMediaFile(t, mediaStore, "/home/u/films/extra.mkv", 150, 0)
	after := folderCacheKeys(t, mediaStore)

	if before["/home/u/films"] == after["/home/u/films"] || before["/home/u/shows"] != after["/home/u/shows"] {
		t.Fatalf("valeurObtenue before %v after %v, valeurAttendue only the films key changed", before, after)
	}
}

func TestSearchCacheKey_versionIsTwo(t *testing.T) {
	if valeurObtenue := searchCacheKeyVersion; valeurObtenue != 2 {
		t.Fatalf("valeurObtenue %d, valeurAttendue 2", valeurObtenue)
	}
}

func folderCacheKeys(t *testing.T, mediaStore Store) map[string]string {
	t.Helper()
	files, err := mediaStore.ListMediaFiles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]string{}
	for folder, folderFiles := range groupByFolder(files) {
		keys[folder] = searchCacheKey(cacheProviderIdentity, groupQuery(folderFiles))
	}
	return keys
}
