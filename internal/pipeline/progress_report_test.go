package pipeline

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"necromanciarr/internal/libraryprovider"
	"necromanciarr/internal/progress"
)

func contextWithRecorder(snapshots *[]progress.Snapshot) context.Context {
	return progress.WithReporter(context.Background(), func(snapshot progress.Snapshot) {
		*snapshots = append(*snapshots, snapshot)
	})
}

func TestScanReportsOneSnapshotPerFileWithTheTotal(t *testing.T) {
	mediaStore := openTestStore(t)
	root := t.TempDir()
	writeMediaFile(t, root, "movies/Film.mkv", 10)
	writeMediaFile(t, root, "other/Unknown.mkv", 30)
	var snapshots []progress.Snapshot

	result, err := Run(contextWithRecorder(&snapshots), StageScan, scanDeps(mediaStore, root))
	if err != nil {
		t.Fatal(err)
	}

	valeurAttendue := []progress.Snapshot{
		{Done: 0, Total: 1, Current: filepath.Base(root)},
		{Done: 1, Total: 0, Current: "Film.mkv"},
		{Done: 2, Total: 0, Current: "Unknown.mkv"},
		{Done: 0, Total: 2, Current: "Film.mkv"},
		{Done: 1, Total: 2, Current: "Unknown.mkv"},
		{Done: 0, Total: 2, Current: "Film.mkv"},
		{Done: 1, Total: 2, Processed: 1, Current: "Unknown.mkv"},
		{Done: 2, Total: 2, Processed: 2},
	}
	if !slices.Equal(snapshots, valeurAttendue) {
		t.Fatalf("valeurObtenue %+v, valeurAttendue %+v", snapshots, valeurAttendue)
	}
	last := snapshots[len(snapshots)-1]
	if last.Processed != result.Processed || last.Skipped != result.Skipped || last.Failed != result.Failed {
		t.Fatalf("valeurObtenue %+v, valeurAttendue counters of %+v", last, result)
	}
}

func TestMatchReportsOneSnapshotPerGroupWithTheTotal(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/u/media/a.mkv", 100, 1)
	addMediaFile(t, mediaStore, "/home/u/other/b.mkv", 200, 2)
	provider := &fakeProvider{honourSizes: true}
	var snapshots []progress.Snapshot

	_, err := Run(contextWithRecorder(&snapshots), StageMatch, matchDeps(mediaStore, provider))
	if err != nil {
		t.Fatal(err)
	}

	valeurAttendue := []progress.Snapshot{
		{Done: 0, Total: 2, Current: "a.mkv"},
		{Done: 1, Total: 2, Processed: 1, Skipped: 1, Current: "b.mkv"},
		{Done: 2, Total: 2, Processed: 2, Skipped: 2},
	}
	if !slices.Equal(snapshots, valeurAttendue) {
		t.Fatalf("valeurObtenue %+v, valeurAttendue %+v", snapshots, valeurAttendue)
	}
}

func TestMatchReportsFailedSearchesInTheCounters(t *testing.T) {
	mediaStore := openTestStore(t)
	addMediaFile(t, mediaStore, "/home/u/media/a.mkv", 100, 1)
	addEpisodeFile(t, mediaStore, "/home/u/shows/s01e01.mkv", 200, 7)
	provider := &fakeProvider{honourSizes: true, alwaysFailSize: 200, releases: []libraryprovider.Release{release(hashA, "t1", 1, 100)}}
	var snapshots []progress.Snapshot

	result, err := Run(contextWithRecorder(&snapshots), StageMatch, matchDeps(mediaStore, provider))
	if err != nil {
		t.Fatal(err)
	}

	valeurAttendue := []progress.Snapshot{
		{Done: 0, Total: 2, Current: "a.mkv"},
		{Done: 1, Total: 2, Processed: 1, Current: "s01e01.mkv"},
		{Done: 2, Total: 2, Processed: 1, Failed: 1},
	}
	if !slices.Equal(snapshots, valeurAttendue) || result.Failed != 1 {
		t.Fatalf("valeurObtenue %+v, valeurAttendue %+v", snapshots, valeurAttendue)
	}
}
