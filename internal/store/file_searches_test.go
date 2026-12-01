package store

import (
	"context"
	"reflect"
	"testing"
)

const testSearchProvider = "provider-a"

func saveTestFileSearch(t *testing.T, openedStore *Store, mediaFile MediaFile, provider string, state FileSearchState) {
	t.Helper()
	search := FileSearch{MediaFileID: mediaFile.ID, Size: mediaFile.Size, Provider: provider, State: state, SearchedAt: testNow}
	if err := openedStore.SaveFileSearch(context.Background(), search); err != nil {
		t.Fatal(err)
	}
}

func TestListValidFileSearchesReturnsTheStateOfEachSearchedFile(t *testing.T) {
	openedStore := openTestStore(t)
	foundFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 100)
	missingFile := insertTestMediaFile(t, openedStore, "/home/u/media/b.mkv", 200)
	saveTestFileSearch(t, openedStore, foundFile, testSearchProvider, FileSearchFound)
	saveTestFileSearch(t, openedStore, missingFile, testSearchProvider, FileSearchNotFound)
	valeurAttendue := map[int64]FileSearchState{foundFile.ID: FileSearchFound, missingFile.ID: FileSearchNotFound}

	valeurObtenue, err := openedStore.ListValidFileSearches(context.Background(), testSearchProvider)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(valeurObtenue, valeurAttendue) {
		t.Fatalf("valeurAttendue %v, valeurObtenue %v", valeurAttendue, valeurObtenue)
	}
}

func TestListValidFileSearchesIgnoresAFileWhoseSizeChanged(t *testing.T) {
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 100)
	saveTestFileSearch(t, openedStore, mediaFile, testSearchProvider, FileSearchFound)
	resizedFile := MediaFile{Path: mediaFile.Path, Size: 150, ModTime: testNow, TMDBID: 1}
	if err := openedStore.UpsertMediaFile(context.Background(), resizedFile); err != nil {
		t.Fatal(err)
	}

	valeurObtenue, err := openedStore.ListValidFileSearches(context.Background(), testSearchProvider)
	if err != nil {
		t.Fatal(err)
	}

	if len(valeurObtenue) != 0 {
		t.Fatalf("valeurAttendue map vide, valeurObtenue %v", valeurObtenue)
	}
}

func TestListValidFileSearchesIgnoresAnotherProvider(t *testing.T) {
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 100)
	saveTestFileSearch(t, openedStore, mediaFile, testSearchProvider, FileSearchFound)

	valeurObtenue, err := openedStore.ListValidFileSearches(context.Background(), "provider-b")
	if err != nil {
		t.Fatal(err)
	}

	if len(valeurObtenue) != 0 {
		t.Fatalf("valeurAttendue map vide, valeurObtenue %v", valeurObtenue)
	}
}

func TestSaveFileSearchReplacesThePreviousStateOfTheFile(t *testing.T) {
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 100)
	saveTestFileSearch(t, openedStore, mediaFile, testSearchProvider, FileSearchNotFound)
	saveTestFileSearch(t, openedStore, mediaFile, testSearchProvider, FileSearchFound)

	valeurObtenue, err := openedStore.ListValidFileSearches(context.Background(), testSearchProvider)
	if err != nil {
		t.Fatal(err)
	}

	valeurAttendue := map[int64]FileSearchState{mediaFile.ID: FileSearchFound}
	if !reflect.DeepEqual(valeurObtenue, valeurAttendue) {
		t.Fatalf("valeurAttendue %v, valeurObtenue %v", valeurAttendue, valeurObtenue)
	}
}

func TestDeletingTheMediaFileRemovesItsSearch(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 100)
	saveTestFileSearch(t, openedStore, mediaFile, testSearchProvider, FileSearchFound)
	if err := openedStore.DeleteMediaFile(ctx, mediaFile.ID, testNow); err != nil {
		t.Fatal(err)
	}

	var valeurObtenue int
	err := openedStore.database.QueryRowContext(ctx, `SELECT count(*) FROM file_searches`).Scan(&valeurObtenue)
	if err != nil {
		t.Fatal(err)
	}

	if valeurObtenue != 0 {
		t.Fatalf("valeurAttendue 0 ligne, valeurObtenue %d", valeurObtenue)
	}
}

func TestClearFileSearchesRemovesEverySearch(t *testing.T) {
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 100)
	saveTestFileSearch(t, openedStore, mediaFile, testSearchProvider, FileSearchFound)
	if err := openedStore.ClearFileSearches(context.Background()); err != nil {
		t.Fatal(err)
	}

	valeurObtenue, err := openedStore.ListValidFileSearches(context.Background(), testSearchProvider)
	if err != nil {
		t.Fatal(err)
	}

	if len(valeurObtenue) != 0 {
		t.Fatalf("valeurAttendue map vide, valeurObtenue %v", valeurObtenue)
	}
}
