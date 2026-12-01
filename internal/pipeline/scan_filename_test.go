package pipeline

import (
	"context"
	"testing"
	"time"

	"necromanciarr/internal/store"
)

func scanOneFile(t *testing.T, mediaStore *store.Store, path string, knownIDs store.MediaFile) store.MediaFile {
	t.Helper()
	ctx := context.Background()
	knownIDs.Path, knownIDs.Size, knownIDs.ModTime = path, 10, fixedNow
	if err := mediaStore.UpsertMediaFile(ctx, knownIDs); err != nil {
		t.Fatal(err)
	}
	deps := Deps{
		Store: mediaStore, ScanRoot: func(context.Context, string) error { return nil }, LibraryRoots: []string{"/home/u/media"},
		Now: func() time.Time { return fixedNow },
	}
	if _, err := runScan(ctx, deps); err != nil {
		t.Fatal(err)
	}
	return mediaFilesByPath(t, mediaStore)[path]
}

func TestRunScan_fillsTitleYearSeasonEpisodeFromTheFileName(t *testing.T) {
	path := "/home/u/media/Show/Season 2/Show.S02E03.mkv"

	valeurObtenue := scanOneFile(t, openTestStore(t), path, store.MediaFile{})

	if valeurObtenue.Title != "Show" || valeurObtenue.Season != 2 || valeurObtenue.Episode != 3 {
		t.Fatalf("valeurObtenue %+v, valeurAttendue title Show season 2 episode 3", valeurObtenue)
	}
}

func TestRunScan_keepsStoredExternalIDs(t *testing.T) {
	path := "/home/u/media/Film (1999)/Film.1999.mkv"

	valeurObtenue := scanOneFile(t, openTestStore(t), path, store.MediaFile{TMDBID: 603, TVDBID: 81189})

	if valeurObtenue.TMDBID != 603 || valeurObtenue.TVDBID != 81189 || valeurObtenue.Title != "Film" || valeurObtenue.Year != 1999 {
		t.Fatalf("valeurObtenue %+v, valeurAttendue ids 603/81189 kept with title Film year 1999", valeurObtenue)
	}
}

func identifyFile(t *testing.T, mediaStore *store.Store, path string, tmdbID int) {
	t.Helper()
	file, found := mediaFilesByPath(t, mediaStore)[path]
	if !found {
		t.Fatalf("valeurObtenue no stored file at %s", path)
	}
	metadata := metadataOf(file)
	metadata.TMDBID = tmdbID
	if err := mediaStore.SetMediaFileMetadata(context.Background(), file.ID, metadata); err != nil {
		t.Fatal(err)
	}
}
