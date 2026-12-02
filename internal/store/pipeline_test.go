package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"necromanciarr/internal/i18n"
)

// legacyPipelineSchema reproduit les tables de la tâche 1, jamais écrites par aucun code.
const legacyPipelineSchema = `
CREATE TABLE media_files (id INTEGER PRIMARY KEY, path TEXT NOT NULL UNIQUE, size INTEGER NOT NULL, mtime INTEGER NOT NULL,
	tmdb_id INTEGER NOT NULL DEFAULT 0, tvdb_id INTEGER NOT NULL DEFAULT 0);
CREATE TABLE candidates (id INTEGER PRIMARY KEY, media_file_id INTEGER NOT NULL REFERENCES media_files(id),
	tracker TEXT NOT NULL, infohash TEXT NOT NULL, state TEXT NOT NULL);
CREATE TABLE verifications (id INTEGER PRIMARY KEY, candidate_id INTEGER NOT NULL REFERENCES candidates(id),
	verified_pieces INTEGER NOT NULL, total_pieces INTEGER NOT NULL, missing_pieces_json TEXT NOT NULL, state TEXT NOT NULL);
CREATE TABLE proposals (id INTEGER PRIMARY KEY, candidate_id INTEGER NOT NULL REFERENCES candidates(id),
	kind TEXT NOT NULL, decision TEXT NOT NULL);`

var testNow = time.Unix(1700000000, 0).UTC()

func createLegacyDatabase(t *testing.T, extraStatements string) string {
	t.Helper()
	databasePath := filepath.Join(t.TempDir(), "necromanciarr.db")
	database, err := sql.Open("sqlite", dataSourceName(databasePath))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = database.Close() }()
	if _, err := database.Exec(legacyPipelineSchema + extraStatements); err != nil {
		t.Fatal(err)
	}
	return databasePath
}

func TestStore_upgradesOldPipelineTablesWhenEmptyAndRefusesWhenNot(t *testing.T) {
	emptyLegacyPath := createLegacyDatabase(t, "")
	upgradedStore, err := Open(emptyLegacyPath)
	if err != nil {
		t.Fatalf("empty legacy tables: %v", err)
	}
	for _, expectedColumn := range []struct{ table, column string }{
		{"torrent_candidates", "infohash"}, {"verifications", "verified_bitset"}, {"proposals", "group_id"},
	} {
		gotValue, err := hasColumn(upgradedStore.database, expectedColumn.table, expectedColumn.column)
		if err != nil || !gotValue {
			t.Errorf("%s.%s missing after upgrade (err %v)", expectedColumn.table, expectedColumn.column, err)
		}
	}
	legacyColumns, err := tableColumns(upgradedStore.database, "candidates")
	if err != nil || len(legacyColumns) != 0 {
		t.Errorf("legacy candidates table still present: %v %v", legacyColumns, err)
	}
	if err := upgradedStore.Close(); err != nil {
		t.Fatal(err)
	}

	filledLegacyPath := createLegacyDatabase(t, `
INSERT INTO media_files (path, size, mtime) VALUES ('/home/u/media/a.mkv', 1, 1);
INSERT INTO candidates (media_file_id, tracker, infohash, state) VALUES (1, 't', 'h', 'matched');`)
	_, err = Open(filledLegacyPath)
	if !errors.Is(err, ErrLegacyPipelineRows) {
		t.Fatalf("gotValue %v, expectedValue ErrLegacyPipelineRows", err)
	}
}

func saveTestCandidate(t *testing.T, openedStore *Store, infohash string, mediaFile MediaFile) (int64, SaveOutcome) {
	t.Helper()
	candidate := Candidate{Infohash: infohash, Tracker: "tracker-a", Name: "Film", TotalSize: mediaFile.Size}
	files := []CandidateFile{{FileIndex: 0, Path: "Film/film.mkv", Size: mediaFile.Size, MediaFileID: mediaFile.ID, MediaSize: mediaFile.Size, MediaModTime: mediaFile.ModTime}}
	candidateID, outcome, err := openedStore.SaveCandidate(context.Background(), candidate, files, testNow)
	if err != nil {
		t.Fatal(err)
	}
	return candidateID, outcome
}

func insertTestMediaFile(t *testing.T, openedStore *Store, path string, size int64) MediaFile {
	t.Helper()
	ctx := context.Background()
	if err := openedStore.UpsertMediaFile(ctx, MediaFile{Path: path, Size: size, ModTime: testNow, TMDBID: 1}); err != nil {
		t.Fatal(err)
	}
	mediaFiles, err := openedStore.ListMediaFiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, mediaFile := range mediaFiles {
		if mediaFile.Path == path {
			return mediaFile
		}
	}
	t.Fatalf("media file %s not found", path)
	return MediaFile{}
}

func TestSaveCandidate_isIdempotentAndKeepsStateWhenFilesAreUnchanged(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/film.mkv", 100)
	candidateID, firstOutcome := saveTestCandidate(t, openedStore, "aa", mediaFile)
	markVerified(t, openedStore, candidateID)

	secondID, secondOutcome := saveTestCandidate(t, openedStore, "aa", mediaFile)

	verified, err := openedStore.ListCandidatesByState(ctx, CandidateVerified)
	if err != nil {
		t.Fatal(err)
	}
	if firstOutcome != SaveCreated || secondOutcome != SaveUnchanged || secondID != candidateID || len(verified) != 1 {
		t.Fatalf("gotValue outcomes %s/%s ids %d/%d verified %d", firstOutcome, secondOutcome, candidateID, secondID, len(verified))
	}
}

func TestInvalidateCandidatesForFile_marksStaleAndDropsVerification(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/film.mkv", 100)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", mediaFile)
	verification := Verification{CandidateID: candidateID, TotalPieces: 8, VerifiedPieces: 3, CheckedBitset: []byte{0x07}, VerifiedBitset: []byte{0x07}, State: VerificationInProgress}
	if err := openedStore.SaveVerification(ctx, verification, testNow); err != nil {
		t.Fatal(err)
	}

	invalidatedCount, err := openedStore.InvalidateCandidatesForFile(ctx, mediaFile.ID, testNow)
	if err != nil {
		t.Fatal(err)
	}

	stale, err := openedStore.ListCandidatesByState(ctx, CandidateStale)
	if err != nil {
		t.Fatal(err)
	}
	_, found, err := openedStore.LoadVerification(ctx, candidateID)
	if err != nil {
		t.Fatal(err)
	}
	if invalidatedCount != 1 || len(stale) != 1 || found {
		t.Fatalf("gotValue invalidated %d stale %d verification kept %v", invalidatedCount, len(stale), found)
	}
}

func TestSaveVerification_roundTripsBitsets(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10))
	expectedValue := Verification{
		CandidateID: candidateID, TotalPieces: 10, VerifiedPieces: 9, CheckedBitset: []byte{0xff, 0x03},
		VerifiedBitset: []byte{0xff, 0x01}, MediaComplete: true, Percent: 90, State: VerificationComplete,
	}
	if err := openedStore.SaveVerification(ctx, expectedValue, testNow); err != nil {
		t.Fatal(err)
	}

	gotValue, found, err := openedStore.LoadVerification(ctx, candidateID)
	if err != nil || !found {
		t.Fatalf("load: %v %v", found, err)
	}
	if !bytes.Equal(gotValue.VerifiedBitset, expectedValue.VerifiedBitset) || !bytes.Equal(gotValue.CheckedBitset, expectedValue.CheckedBitset) ||
		gotValue.Percent != 90 || !gotValue.MediaComplete || gotValue.State != VerificationComplete {
		t.Fatalf("gotValue %+v", gotValue)
	}
}

func TestSaveCandidateTorrent_refusesOversizedTorrent(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10))

	err := openedStore.SaveCandidateTorrent(ctx, candidateID, make([]byte, MaxTorrentBytes+1), testNow)
	if !errors.Is(err, ErrTorrentTooLarge) {
		t.Fatalf("gotValue %v, expectedValue ErrTorrentTooLarge", err)
	}
	expectedValue := []byte("d4:infod4:name1:aee")
	if err := openedStore.SaveCandidateTorrent(ctx, candidateID, expectedValue, testNow); err != nil {
		t.Fatal(err)
	}
	gotValue, err := openedStore.CandidateTorrent(ctx, candidateID)
	if err != nil || !bytes.Equal(gotValue, expectedValue) {
		t.Fatalf("gotValue %q %v", gotValue, err)
	}
}

func TestSaveVerifiedFile_refusesOversizedDataAndStoresHash(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10))

	oversized := VerifiedFile{CandidateID: candidateID, FileIndex: 1, Path: "Film/film.nfo", Data: make([]byte, MaxVerifiedFileBytes+1)}
	if err := openedStore.SaveVerifiedFile(ctx, oversized); !errors.Is(err, ErrVerifiedFileTooLarge) {
		t.Fatalf("gotValue %v, expectedValue ErrVerifiedFileTooLarge", err)
	}
	if err := openedStore.SaveVerifiedFile(ctx, VerifiedFile{CandidateID: candidateID, FileIndex: 1, Path: "Film/film.nfo", Data: []byte("nfo")}); err != nil {
		t.Fatal(err)
	}
	gotFiles, err := openedStore.ListVerifiedFiles(ctx, candidateID)
	if err != nil || len(gotFiles) != 1 || gotFiles[0].Size != 3 || len(gotFiles[0].SHA256) != 64 {
		t.Fatalf("gotValue %+v %v", gotFiles, err)
	}
}

func TestProposals_createListAndDecide(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10))
	proposalID, err := openedStore.CreateProposal(ctx, Proposal{CandidateID: candidateID, GroupID: candidateID, Kind: ProposalFull, Warnings: []i18n.Message{{Key: "w"}}}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	markVerified(t, openedStore, candidateID)
	if err := openedStore.SetProposalDecision(ctx, proposalID, ProposalAccepted, testNow); err != nil {
		t.Fatal(err)
	}
	if err := openedStore.SetProposalDecision(ctx, proposalID+1, ProposalAccepted, testNow); !errors.Is(err, ErrProposalNotFound) {
		t.Fatalf("gotValue %v, expectedValue ErrProposalNotFound", err)
	}

	gotProposals, err := openedStore.ListProposals(ctx, ProposalAccepted)
	if err != nil || len(gotProposals) != 1 || gotProposals[0].Warnings[0].Key != "w" || gotProposals[0].DecidedAt.IsZero() {
		t.Fatalf("gotValue %+v %v", gotProposals, err)
	}
	if _, err := openedStore.CreateProposal(ctx, Proposal{CandidateID: candidateID, Kind: "bogus"}, testNow); !errors.Is(err, ErrUnknownProposalKind) {
		t.Fatalf("gotValue %v, expectedValue ErrUnknownProposalKind", err)
	}
}

func TestRegroupCandidates_sharesGroupForCompetingCandidates(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	sharedFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10)
	aloneFile := insertTestMediaFile(t, openedStore, "/home/u/media/b.mkv", 20)
	firstID, _ := saveTestCandidate(t, openedStore, "aa", sharedFile)
	secondID, _ := saveTestCandidate(t, openedStore, "bb", sharedFile)
	aloneID, _ := saveTestCandidate(t, openedStore, "cc", aloneFile)

	if err := openedStore.RegroupCandidates(ctx); err != nil {
		t.Fatal(err)
	}

	candidates, err := openedStore.ListCandidatesByState(ctx, CandidateMatched)
	if err != nil {
		t.Fatal(err)
	}
	groupByID := map[int64]int64{}
	for _, candidate := range candidates {
		groupByID[candidate.ID] = candidate.GroupID
	}
	if groupByID[firstID] != firstID || groupByID[secondID] != firstID || groupByID[aloneID] != aloneID {
		t.Fatalf("gotValue groups %v", groupByID)
	}
}

func TestRunLock_isExclusiveUntilReleasedOrExpired(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	expiry := testNow.Add(time.Minute)
	if err := openedStore.AcquireRunLock(ctx, "holder-a", "scan", testNow, expiry); err != nil {
		t.Fatal(err)
	}
	if err := openedStore.AcquireRunLock(ctx, "holder-b", "match", testNow, expiry); !errors.Is(err, ErrRunLocked) {
		t.Fatalf("gotValue %v, expectedValue ErrRunLocked", err)
	}
	if err := openedStore.AcquireRunLock(ctx, "holder-b", "match", expiry.Add(time.Second), expiry.Add(time.Hour)); err != nil {
		t.Fatalf("expired lock not taken over: %v", err)
	}
	if err := openedStore.ReleaseRunLock(ctx, "holder-b"); err != nil {
		t.Fatal(err)
	}
	if err := openedStore.AcquireRunLock(ctx, "holder-c", "scan", testNow, expiry); err != nil {
		t.Fatalf("released lock not free: %v", err)
	}
}

func TestUpsertMediaFile_keepsKnownIDsWhenScanBringsNone(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	identified := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10)

	if err := openedStore.UpsertMediaFile(ctx, MediaFile{Path: identified.Path, Size: 11, ModTime: testNow}); err != nil {
		t.Fatal(err)
	}

	gotFiles, err := openedStore.ListMediaFiles(ctx)
	if err != nil || len(gotFiles) != 1 || gotFiles[0].TMDBID != 1 || gotFiles[0].Size != 11 {
		t.Fatalf("gotValue %+v %v", gotFiles, err)
	}
}

func markVerified(t *testing.T, openedStore *Store, candidateID int64) {
	t.Helper()
	for _, state := range []CandidateState{CandidateFetched, CandidateVerified} {
		if err := openedStore.SetCandidateState(context.Background(), candidateID, state, testNow); err != nil {
			t.Fatal(err)
		}
	}
}

func countRows(t *testing.T, database queryer, query string, arguments ...any) int {
	t.Helper()
	rows, err := database.QueryContext(context.Background(), query, arguments...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var rowCount int
	if !rows.Next() {
		t.Fatalf("no row for %s", query)
	}
	if err := rows.Scan(&rowCount); err != nil {
		t.Fatal(err)
	}
	return rowCount
}

func TestStore_refusedUpgradeLeavesLegacyTablesIntact(t *testing.T) {
	filledLegacyPath := createLegacyDatabase(t, `
INSERT INTO media_files (path, size, mtime) VALUES ('/home/u/media/a.mkv', 1, 1);
INSERT INTO candidates (media_file_id, tracker, infohash, state) VALUES (1, 't', 'h', 'matched');`)
	if _, err := Open(filledLegacyPath); !errors.Is(err, ErrLegacyPipelineRows) {
		t.Fatalf("gotValue %v, expectedValue ErrLegacyPipelineRows", err)
	}

	database, err := sql.Open("sqlite", dataSourceName(filledLegacyPath))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = database.Close() }()
	for _, table := range []string{"proposals", "verifications", "candidates"} {
		if columns, err := tableColumns(database, table); err != nil || len(columns) == 0 {
			t.Fatalf("legacy table %s dropped by a refused upgrade (err %v)", table, err)
		}
	}
	if gotValue := countRows(t, database, `SELECT count(*) FROM candidates`); gotValue != 1 {
		t.Fatalf("gotValue %d legacy rows, expectedValue 1", gotValue)
	}
}

func TestStore_concurrentOpenersUpgradeOnce(t *testing.T) {
	emptyLegacyPath := createLegacyDatabase(t, "")
	var waitGroup sync.WaitGroup
	openErrors := make([]error, 2)
	for openerIndex := range openErrors {
		waitGroup.Go(func() {
			openedStore, err := Open(emptyLegacyPath)
			if err == nil {
				err = openedStore.Close()
			}
			openErrors[openerIndex] = err
		})
	}
	waitGroup.Wait()
	for openerIndex, err := range openErrors {
		if err != nil {
			t.Fatalf("opener %d: %v", openerIndex, err)
		}
	}
	reopened, err := Open(emptyLegacyPath)
	if err != nil {
		t.Fatalf("open twice: %v", err)
	}
	_ = reopened.Close()
}

func TestStore_upgradesCascadingProposalsKeyToRestrict(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "necromanciarr.db")
	firstStore, err := Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := firstStore.Close(); err != nil {
		t.Fatal(err)
	}
	database, err := sql.Open("sqlite", dataSourceName(databasePath))
	if err != nil {
		t.Fatal(err)
	}
	_, err = database.Exec(`DROP TABLE proposals;
CREATE TABLE proposals (id INTEGER PRIMARY KEY, candidate_id INTEGER REFERENCES torrent_candidates(id) ON DELETE CASCADE,
	group_id INTEGER, kind TEXT NOT NULL, decision TEXT NOT NULL, warnings TEXT NOT NULL DEFAULT '[]',
	created_at INTEGER NOT NULL, decided_at INTEGER);`)
	if closeErr := database.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}

	openedStore, err := Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = openedStore.Close() }()
	if gotValue := countRows(t, openedStore.database, `SELECT count(*) FROM pragma_foreign_key_list('proposals') WHERE on_delete = 'RESTRICT'`); gotValue != 1 {
		t.Fatalf("gotValue %d restricting keys, expectedValue 1", gotValue)
	}
}

func TestSetCandidateState_enforcesTransitions(t *testing.T) {
	testCases := []struct {
		path          []CandidateState
		expectedValue bool
	}{
		{[]CandidateState{CandidateFetched, CandidateVerified}, true},
		{[]CandidateState{CandidateVerified}, false},
		{[]CandidateState{CandidateFailed}, true},
		{[]CandidateState{CandidateFetched, CandidateStale}, true},
		{[]CandidateState{CandidateStale, CandidateMatched}, false},
		{[]CandidateState{CandidateStale, CandidateFetched}, false},
		{[]CandidateState{CandidateFetched, CandidateMatched}, false},
	}
	for _, testCase := range testCases {
		openedStore := openTestStore(t)
		candidateID, _ := saveTestCandidate(t, openedStore, "aa", insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10))
		var err error
		for _, state := range testCase.path {
			if err = openedStore.SetCandidateState(context.Background(), candidateID, state, testNow); err != nil {
				break
			}
		}
		gotValue := err == nil
		if gotValue != testCase.expectedValue || (err != nil && !errors.Is(err, ErrInvalidTransition)) {
			t.Errorf("path %v: gotValue err %v, expectedValue allowed=%v", testCase.path, err, testCase.expectedValue)
		}
	}
}

func TestSetProposalDecision_enforcesTransitions(t *testing.T) {
	testCases := []struct {
		path          []ProposalDecision
		expectedValue bool
	}{
		{[]ProposalDecision{ProposalAccepted, ProposalApplied}, true},
		{[]ProposalDecision{ProposalAccepted, ProposalFailed}, true},
		{[]ProposalDecision{ProposalRejected}, true},
		{[]ProposalDecision{ProposalRejected, ProposalSuperseded}, true},
		{[]ProposalDecision{ProposalSuperseded}, true},
		{[]ProposalDecision{ProposalApplied}, false},
		{[]ProposalDecision{ProposalRejected, ProposalAccepted}, false},
		{[]ProposalDecision{ProposalAccepted, ProposalApplied, ProposalSuperseded}, false},
		{[]ProposalDecision{ProposalAccepted, ProposalFailed, ProposalPending}, false},
		{[]ProposalDecision{ProposalPending}, false},
	}
	for _, testCase := range testCases {
		openedStore := openTestStore(t)
		candidateID, _ := saveTestCandidate(t, openedStore, "aa", insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10))
		markVerified(t, openedStore, candidateID)
		proposalID, err := openedStore.CreateProposal(context.Background(), Proposal{CandidateID: candidateID, Kind: ProposalFull}, testNow)
		if err != nil {
			t.Fatal(err)
		}
		for _, decision := range testCase.path {
			if err = openedStore.SetProposalDecision(context.Background(), proposalID, decision, testNow); err != nil {
				break
			}
		}
		gotValue := err == nil
		if gotValue != testCase.expectedValue || (err != nil && !errors.Is(err, ErrInvalidTransition)) {
			t.Errorf("path %v: gotValue err %v, expectedValue allowed=%v", testCase.path, err, testCase.expectedValue)
		}
	}
}

func TestRetryProposal_onlyFromFailed(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10))
	markVerified(t, openedStore, candidateID)
	proposalID, err := openedStore.CreateProposal(ctx, Proposal{CandidateID: candidateID, Kind: ProposalFull}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := openedStore.RetryProposal(ctx, proposalID, testNow); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("gotValue %v, expectedValue ErrInvalidTransition from pending", err)
	}
	for _, decision := range []ProposalDecision{ProposalAccepted, ProposalFailed} {
		if err := openedStore.SetProposalDecision(ctx, proposalID, decision, testNow); err != nil {
			t.Fatal(err)
		}
	}
	if err := openedStore.RetryProposal(ctx, proposalID, testNow); err != nil {
		t.Fatalf("gotValue %v, expectedValue retry allowed from failed", err)
	}
}

func TestSetProposalDecision_acceptRequiresVerifiedCandidateExceptWithoutCandidate(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10))
	torrentProposal, err := openedStore.CreateProposal(ctx, Proposal{CandidateID: candidateID, Kind: ProposalFull}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	dedupeProposal, err := openedStore.CreateProposal(ctx, Proposal{Kind: ProposalDedupe}, testNow)
	if err != nil {
		t.Fatal(err)
	}

	if err := openedStore.SetProposalDecision(ctx, torrentProposal, ProposalAccepted, testNow); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("gotValue %v, expectedValue ErrInvalidTransition for a matched candidate", err)
	}
	if err := openedStore.SetProposalDecision(ctx, dedupeProposal, ProposalAccepted, testNow); err != nil {
		t.Fatalf("gotValue %v, expectedValue a dedupe proposal accepted without candidate", err)
	}
}

// proposalsByDecision crée une proposition par décision donnée, pour le candidat.
func proposalsByDecision(t *testing.T, openedStore *Store, candidateID int64, paths map[string][]ProposalDecision) map[string]int64 {
	t.Helper()
	identifiers := map[string]int64{}
	for name, path := range paths {
		proposalID, err := openedStore.CreateProposal(context.Background(), Proposal{CandidateID: candidateID, GroupID: candidateID, Kind: ProposalFull}, testNow)
		if err != nil {
			t.Fatal(err)
		}
		for _, decision := range path {
			if err := openedStore.SetProposalDecision(context.Background(), proposalID, decision, testNow); err != nil {
				t.Fatal(err)
			}
		}
		identifiers[name] = proposalID
	}
	return identifiers
}

func decisionsByID(t *testing.T, openedStore *Store) map[int64]ProposalDecision {
	t.Helper()
	proposals, err := openedStore.ListProposals(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	decisions := map[int64]ProposalDecision{}
	for _, proposal := range proposals {
		decisions[proposal.ID] = proposal.Decision
	}
	return decisions
}

func TestInvalidation_supersedesOpenProposalsKeepsAppliedAndClearsGroup(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", mediaFile)
	if err := openedStore.RegroupCandidates(ctx); err != nil {
		t.Fatal(err)
	}
	markVerified(t, openedStore, candidateID)
	identifiers := proposalsByDecision(t, openedStore, candidateID, map[string][]ProposalDecision{
		"pending": nil, "accepted": {ProposalAccepted}, "applied": {ProposalAccepted, ProposalApplied}, "rejected": {ProposalRejected},
	})

	if _, err := openedStore.InvalidateCandidatesForFile(ctx, mediaFile.ID, testNow); err != nil {
		t.Fatal(err)
	}

	decisions := decisionsByID(t, openedStore)
	expectedDecisions := map[string]ProposalDecision{
		"pending": ProposalSuperseded, "accepted": ProposalSuperseded, "applied": ProposalApplied, "rejected": ProposalRejected,
	}
	for name, expectedValue := range expectedDecisions {
		if gotValue := decisions[identifiers[name]]; gotValue != expectedValue {
			t.Errorf("%s proposal: gotValue %s, expectedValue %s", name, gotValue, expectedValue)
		}
	}
	stale, err := openedStore.ListCandidatesByState(ctx, CandidateStale)
	if err != nil || len(stale) != 1 || stale[0].GroupID != 0 {
		t.Fatalf("gotValue %+v %v, expectedValue one stale candidate without group", stale, err)
	}
}

func TestSaveCandidate_resetSupersedesOpenProposalsAndNeverResurrectsThem(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", mediaFile)
	markVerified(t, openedStore, candidateID)
	identifiers := proposalsByDecision(t, openedStore, candidateID, map[string][]ProposalDecision{"pending": nil})
	if err := openedStore.SetCandidateState(ctx, candidateID, CandidateStale, testNow); err != nil {
		t.Fatal(err)
	}

	_, outcome := saveTestCandidate(t, openedStore, "aa", mediaFile)

	candidates, err := openedStore.ListCandidatesByState(ctx, CandidateMatched)
	if err != nil || len(candidates) != 1 || outcome != SaveUpdated {
		t.Fatalf("gotValue %+v %s %v, expectedValue the stale candidate back to matched", candidates, outcome, err)
	}
	if gotValue := decisionsByID(t, openedStore)[identifiers["pending"]]; gotValue != ProposalSuperseded {
		t.Fatalf("gotValue %s, expectedValue superseded", gotValue)
	}
}

func TestInvalidation_isAtomicWhenProposalUpdateFails(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", mediaFile)
	markVerified(t, openedStore, candidateID)
	proposalsByDecision(t, openedStore, candidateID, map[string][]ProposalDecision{"pending": nil})
	// Le déclencheur fait échouer la clôture des propositions au milieu de la transaction.
	if _, err := openedStore.database.Exec(`CREATE TRIGGER fail_supersede BEFORE UPDATE ON proposals
BEGIN SELECT RAISE(ABORT, 'injected failure'); END`); err != nil {
		t.Fatal(err)
	}

	if _, err := openedStore.InvalidateCandidatesForFile(ctx, mediaFile.ID, testNow); err == nil {
		t.Fatal("expectedValue the injected failure")
	}

	verified, err := openedStore.ListCandidatesByState(ctx, CandidateVerified)
	if err != nil || len(verified) != 1 {
		t.Fatalf("gotValue %+v %v, expectedValue the candidate still verified after rollback", verified, err)
	}
}

func TestSetCandidateState_repeatingFetchedOrVerifiedIsANoOp(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10))
	for _, state := range []CandidateState{CandidateFetched, CandidateFetched, CandidateVerified, CandidateVerified} {
		if err := openedStore.SetCandidateState(ctx, candidateID, state, testNow); err != nil {
			t.Fatalf("repeat %s: gotValue %v, expectedValue nil", state, err)
		}
	}
	if err := openedStore.SetCandidateState(ctx, candidateID, CandidateFetched, testNow); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("gotValue %v, expectedValue ErrInvalidTransition for verified -> fetched", err)
	}
}

func TestSetCandidateState_failedSupersedesOpenProposals(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10))
	markVerified(t, openedStore, candidateID)
	identifiers := proposalsByDecision(t, openedStore, candidateID, map[string][]ProposalDecision{
		"pending": nil, "accepted": {ProposalAccepted}, "failed": {ProposalAccepted, ProposalFailed},
	})

	if err := openedStore.SetCandidateState(ctx, candidateID, CandidateFailed, testNow); err != nil {
		t.Fatal(err)
	}

	decisions := decisionsByID(t, openedStore)
	expectedDecisions := map[string]ProposalDecision{"pending": ProposalSuperseded, "accepted": ProposalSuperseded, "failed": ProposalSuperseded}
	for name, expectedValue := range expectedDecisions {
		if gotValue := decisions[identifiers[name]]; gotValue != expectedValue {
			t.Errorf("%s proposal: gotValue %s, expectedValue %s", name, gotValue, expectedValue)
		}
	}
	if err := openedStore.RetryProposal(ctx, identifiers["failed"], testNow); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("gotValue %v, expectedValue ErrInvalidTransition: retry needs a verified candidate", err)
	}
}

func TestInvalidation_supersedesFailedProposals(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", mediaFile)
	markVerified(t, openedStore, candidateID)
	identifiers := proposalsByDecision(t, openedStore, candidateID, map[string][]ProposalDecision{"failed": {ProposalAccepted, ProposalFailed}})

	if _, err := openedStore.InvalidateCandidatesForFile(ctx, mediaFile.ID, testNow); err != nil {
		t.Fatal(err)
	}

	if gotValue := decisionsByID(t, openedStore)[identifiers["failed"]]; gotValue != ProposalSuperseded {
		t.Fatalf("gotValue %s, expectedValue superseded", gotValue)
	}
}

func TestRetryCandidate_onlyFromFailedAndClearsVerification(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10))
	if err := openedStore.RetryCandidate(ctx, candidateID, testNow); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("gotValue %v, expectedValue ErrInvalidTransition from matched", err)
	}
	if err := openedStore.SetCandidateState(ctx, candidateID, CandidateFetched, testNow); err != nil {
		t.Fatal(err)
	}
	verification := Verification{CandidateID: candidateID, TotalPieces: 4, State: VerificationInProgress}
	if err := openedStore.SaveVerification(ctx, verification, testNow); err != nil {
		t.Fatal(err)
	}
	pendingID, err := openedStore.CreateProposal(ctx, Proposal{CandidateID: candidateID, Kind: ProposalFull}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := openedStore.SetCandidateState(ctx, candidateID, CandidateFailed, testNow); err != nil {
		t.Fatal(err)
	}

	if err := openedStore.RetryCandidate(ctx, candidateID, testNow); err != nil {
		t.Fatal(err)
	}

	matched, err := openedStore.ListCandidatesByState(ctx, CandidateMatched)
	if err != nil {
		t.Fatal(err)
	}
	_, verificationKept, err := openedStore.LoadVerification(ctx, candidateID)
	if err != nil {
		t.Fatal(err)
	}
	if len(matched) != 1 || verificationKept || decisionsByID(t, openedStore)[pendingID] != ProposalSuperseded {
		t.Fatalf("gotValue matched %d verification kept %v decision %s", len(matched), verificationKept, decisionsByID(t, openedStore)[pendingID])
	}
}

func TestUpsertProposal_isIdempotentPerCandidateAndKindAndKeepsDecidedOnes(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10))
	first := Proposal{CandidateID: candidateID, GroupID: candidateID, Kind: ProposalFull, Details: json.RawMessage(`{"percent":50}`)}
	firstID, created, err := openedStore.UpsertProposal(ctx, first, testNow)
	if err != nil || !created {
		t.Fatalf("gotValue created=%v err=%v, expectedValue a new proposal", created, err)
	}
	updated := first
	updated.Details, updated.Warnings = json.RawMessage(`{"percent":100}`), []i18n.Message{{Key: "w"}}
	secondID, created, err := openedStore.UpsertProposal(ctx, updated, testNow)
	if err != nil || created || secondID != firstID {
		t.Fatalf("gotValue id=%d created=%v err=%v, expectedValue the same pending proposal", secondID, created, err)
	}
	gotProposals, err := openedStore.ListProposals(ctx, "")
	if err != nil || len(gotProposals) != 1 || string(gotProposals[0].Details) != `{"percent":100}` || gotProposals[0].Warnings[0].Key != "w" {
		t.Fatalf("gotValue %+v %v, expectedValue one updated proposal", gotProposals, err)
	}
	if err := openedStore.SetProposalDecision(ctx, firstID, ProposalRejected, testNow); err != nil {
		t.Fatal(err)
	}
	if _, created, err := openedStore.UpsertProposal(ctx, first, testNow); err != nil || created {
		t.Fatalf("gotValue created=%v err=%v, expectedValue the rejected proposal kept", created, err)
	}
	gotProposals, _ = openedStore.ListProposals(ctx, "")
	if len(gotProposals) != 1 || string(gotProposals[0].Details) != `{"percent":100}` {
		t.Fatalf("gotValue %+v, expectedValue the decided proposal untouched", gotProposals)
	}
	if _, _, err := openedStore.UpsertProposal(ctx, Proposal{CandidateID: candidateID, Kind: ProposalPartialPack, Details: json.RawMessage(`[1]`)}, testNow); !errors.Is(err, ErrInvalidProposalDetails) {
		t.Fatalf("gotValue %v, expectedValue ErrInvalidProposalDetails", err)
	}
}

func TestSetGroupPrimary_keepsExactlyOnePrimaryInTheGroup(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10)
	firstCandidate, _ := saveTestCandidate(t, openedStore, "aa", mediaFile)
	secondCandidate, _ := saveTestCandidate(t, openedStore, "bb", mediaFile)
	var proposalIDs []int64
	for _, candidateID := range []int64{firstCandidate, secondCandidate} {
		proposalID, _, err := openedStore.UpsertProposal(ctx, Proposal{CandidateID: candidateID, GroupID: firstCandidate, Kind: ProposalFull}, testNow)
		if err != nil {
			t.Fatal(err)
		}
		proposalIDs = append(proposalIDs, proposalID)
	}
	conflictID, _, err := openedStore.UpsertProposal(ctx, Proposal{CandidateID: firstCandidate, GroupID: firstCandidate, Kind: ProposalConflict}, testNow)
	if err != nil {
		t.Fatal(err)
	}

	for _, primaryID := range proposalIDs {
		if err := openedStore.SetGroupPrimary(ctx, firstCandidate, primaryID, PrimaryAuto); err != nil {
			t.Fatal(err)
		}
		gotProposals, _ := openedStore.ListProposals(ctx, "")
		for _, proposal := range gotProposals {
			expectedValue := proposal.ID == primaryID
			if proposal.Primary != expectedValue {
				t.Fatalf("proposal %d: gotValue primary=%v, expectedValue %v", proposal.ID, proposal.Primary, expectedValue)
			}
		}
	}
	if err := openedStore.SetGroupPrimary(ctx, firstCandidate, conflictID, PrimaryAuto); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("gotValue %v, expectedValue ErrInvalidTransition for a conflict proposal", err)
	}
	if err := openedStore.SetGroupPrimary(ctx, firstCandidate, conflictID+10, PrimaryAuto); !errors.Is(err, ErrProposalNotFound) {
		t.Fatalf("gotValue %v, expectedValue ErrProposalNotFound", err)
	}
}

func TestSetGroupPrimary_refusesPartialAnnexAndTheBaseKeepsOneOpenPrimaryPerGroup(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10)
	firstCandidate, _ := saveTestCandidate(t, openedStore, "aa", mediaFile)
	secondCandidate, _ := saveTestCandidate(t, openedStore, "bb", mediaFile)
	partialID, _, err := openedStore.UpsertProposal(ctx, Proposal{CandidateID: firstCandidate, GroupID: firstCandidate, Kind: ProposalPartialAnnex}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := openedStore.SetGroupPrimary(ctx, firstCandidate, partialID, PrimaryAuto); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("gotValue %v, expectedValue ErrInvalidTransition for partial_annex", err)
	}
	for _, candidateID := range []int64{firstCandidate, secondCandidate} {
		if _, _, err := openedStore.UpsertProposal(ctx, Proposal{CandidateID: candidateID, GroupID: firstCandidate, Kind: ProposalFull}, testNow); err != nil {
			t.Fatal(err)
		}
	}
	_, err = openedStore.database.ExecContext(ctx, `UPDATE proposals SET is_primary = 1 WHERE kind = ?`, string(ProposalFull))
	if err == nil {
		t.Fatal("gotValue nil, expectedValue the unique index to refuse two open primaries in one group")
	}
}

func TestSetProposalGroup_dropsThePrimaryRoleWhenTheGroupChanges(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10))
	proposalID, _, err := openedStore.UpsertProposal(ctx, Proposal{CandidateID: candidateID, GroupID: candidateID, Kind: ProposalFull}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := openedStore.SetGroupPrimary(ctx, candidateID, proposalID, PrimaryOperator); err != nil {
		t.Fatal(err)
	}
	if err := openedStore.SetProposalGroup(ctx, proposalID, candidateID+100); err != nil {
		t.Fatal(err)
	}
	gotProposals, _ := openedStore.ListProposals(ctx, "")
	if gotProposals[0].Primary || gotProposals[0].PrimarySource != "" || gotProposals[0].GroupID != candidateID+100 {
		t.Fatalf("gotValue %+v, expectedValue moved without the primary role", gotProposals[0])
	}
}

func TestUpsertProposal_newGenerationIsNotBlockedByRejectedOrAppliedHistory(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", mediaFile)
	markVerified(t, openedStore, candidateID)
	appliedID, _, err := openedStore.UpsertProposal(ctx, Proposal{CandidateID: candidateID, Kind: ProposalFull}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	rejectedID, _, err := openedStore.UpsertProposal(ctx, Proposal{CandidateID: candidateID, Kind: ProposalCrossSeed}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		proposalID int64
		decision   ProposalDecision
	}{{appliedID, ProposalAccepted}, {appliedID, ProposalApplied}, {rejectedID, ProposalRejected}} {
		if err := openedStore.SetProposalDecision(ctx, step.proposalID, step.decision, testNow); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := openedStore.InvalidateCandidatesForFile(ctx, mediaFile.ID, testNow); err != nil {
		t.Fatal(err)
	}
	saveTestCandidate(t, openedStore, "aa", mediaFile)

	for _, kind := range []ProposalKind{ProposalFull, ProposalCrossSeed} {
		if _, created, err := openedStore.UpsertProposal(ctx, Proposal{CandidateID: candidateID, Kind: kind}, testNow); err != nil || !created {
			t.Fatalf("kind %s: gotValue created=%v err=%v, expectedValue a fresh proposal in the new generation", kind, created, err)
		}
	}
	decisions := decisionsByID(t, openedStore)
	if decisions[appliedID] != ProposalApplied || decisions[rejectedID] != ProposalRejected || len(decisions) != 4 {
		t.Fatalf("gotValue %v, expectedValue history kept and two new proposals", decisions)
	}
}

func completeTestVerification(t *testing.T, openedStore *Store, candidateID int64, files []AssignedFile) {
	t.Helper()
	if err := openedStore.SetCandidateState(context.Background(), candidateID, CandidateFetched, testNow); err != nil {
		t.Fatal(err)
	}
	verification := Verification{CandidateID: candidateID, TotalPieces: 1, VerifiedPieces: 1, CheckedBitset: []byte{1}, VerifiedBitset: []byte{1}, Percent: 100}
	if err := openedStore.CompleteVerification(context.Background(), verification, files, testNow); err != nil {
		t.Fatal(err)
	}
}

func TestCompleteVerification_persistsTheAssignmentAndDetectsATamperedFingerprint(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", mediaFile)
	expectedFiles := []AssignedFile{{TorrentFileIndex: 2, MediaFileID: mediaFile.ID, Path: mediaFile.Path, Size: 10, ModTime: testNow}}
	completeTestVerification(t, openedStore, candidateID, expectedFiles)

	gotValue, found, err := openedStore.LoadVerifiedAssignment(ctx, candidateID)
	isExpected := err == nil && found && len(gotValue.Files) == 1 && gotValue.Files[0] == expectedFiles[0] &&
		gotValue.Fingerprint == AssignmentFingerprint(expectedFiles)
	if !isExpected {
		t.Fatalf("gotValue %+v found=%v err=%v, expectedValue %+v", gotValue, found, err, expectedFiles)
	}
	if state := candidatesByID(t, openedStore)[candidateID].State; state != CandidateVerified {
		t.Fatalf("gotValue state %s, expectedValue verified in the same transaction", state)
	}
	if _, err := openedStore.database.ExecContext(ctx, `UPDATE verified_assignments SET size = 11`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := openedStore.LoadVerifiedAssignment(ctx, candidateID); !errors.Is(err, ErrAssignmentMismatch) {
		t.Fatalf("gotValue %v, expectedValue ErrAssignmentMismatch after tampering", err)
	}
	if _, err := openedStore.InvalidateCandidatesForFile(ctx, mediaFile.ID, testNow); err != nil {
		t.Fatal(err)
	}
	if _, found, err := openedStore.LoadVerifiedAssignment(ctx, candidateID); found || err != nil {
		t.Fatalf("gotValue found=%v err=%v, expectedValue the assignment dropped with the verification", found, err)
	}
	if rows := countRows(t, openedStore.database, `SELECT count(*) FROM verified_assignments`); rows != 0 {
		t.Fatalf("gotValue %d assignment rows, expectedValue 0", rows)
	}
}

func TestCompleteVerification_refusesACandidateThatIsNotFetched(t *testing.T) {
	openedStore := openTestStore(t)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10))
	err := openedStore.CompleteVerification(context.Background(), Verification{CandidateID: candidateID}, nil, testNow)
	if !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("gotValue %v, expectedValue ErrInvalidTransition from matched", err)
	}
	if _, found, _ := openedStore.LoadVerification(context.Background(), candidateID); found {
		t.Fatal("gotValue a verification, expectedValue nothing written")
	}
}

func candidatesByID(t *testing.T, openedStore *Store) map[int64]Candidate {
	t.Helper()
	candidates, err := openedStore.ListCandidatesByState(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int64]Candidate{}
	for _, candidate := range candidates {
		byID[candidate.ID] = candidate
	}
	return byID
}

func TestReset_supersedesAFailedProposalSoItNeverReachesApplied(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", mediaFile)
	markVerified(t, openedStore, candidateID)
	oldID := proposalsByDecision(t, openedStore, candidateID, map[string][]ProposalDecision{"failed": {ProposalAccepted, ProposalFailed}})["failed"]
	movedFile := MediaFile{ID: mediaFile.ID, Path: mediaFile.Path, Size: mediaFile.Size, ModTime: testNow.Add(time.Second)}
	if _, outcome := saveTestCandidate(t, openedStore, "aa", movedFile); outcome != SaveUpdated {
		t.Fatalf("gotValue %s, expectedValue updated (reset)", outcome)
	}
	markVerified(t, openedStore, candidateID)
	if _, created, err := openedStore.UpsertProposal(ctx, Proposal{CandidateID: candidateID, Kind: ProposalFull}, testNow); err != nil || !created {
		t.Fatalf("gotValue created=%v err=%v, expectedValue a new generation proposal", created, err)
	}

	if gotValue := decisionsByID(t, openedStore)[oldID]; gotValue != ProposalSuperseded {
		t.Fatalf("gotValue %s, expectedValue the old failed proposal superseded by the reset", gotValue)
	}
	if err := openedStore.RetryProposal(ctx, oldID, testNow); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("gotValue %v, expectedValue the superseded proposal cannot be retried", err)
	}
}

func TestProposalDecisions_refuseAStaleGeneration(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10))
	markVerified(t, openedStore, candidateID)
	identifiers := proposalsByDecision(t, openedStore, candidateID, map[string][]ProposalDecision{
		"pending": nil, "accepted": {ProposalAccepted}, "failed": {ProposalAccepted, ProposalFailed},
	})
	// Contourne volontairement les invalidations pour vérifier la défense du store lui-même.
	if _, err := openedStore.database.ExecContext(ctx, `UPDATE torrent_candidates SET generation = generation + 1`); err != nil {
		t.Fatal(err)
	}

	refusals := map[string]error{
		"accept": openedStore.SetProposalDecision(ctx, identifiers["pending"], ProposalAccepted, testNow),
		"apply":  openedStore.SetProposalDecision(ctx, identifiers["accepted"], ProposalApplied, testNow),
		"retry":  openedStore.RetryProposal(ctx, identifiers["failed"], testNow),
	}
	for name, err := range refusals {
		if !errors.Is(err, ErrStaleGeneration) {
			t.Errorf("%s: gotValue %v, expectedValue ErrStaleGeneration", name, err)
		}
	}
	if err := openedStore.SetProposalDecision(ctx, identifiers["pending"], ProposalRejected, testNow); err != nil {
		t.Fatalf("gotValue %v, expectedValue rejecting a stale proposal still allowed", err)
	}
	dedupeID, err := openedStore.CreateProposal(ctx, Proposal{Kind: ProposalDedupe}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := openedStore.SetProposalDecision(ctx, dedupeID, ProposalAccepted, testNow); err != nil {
		t.Fatalf("gotValue %v, expectedValue a candidate-less proposal exempt", err)
	}
}

func TestSetCandidateState_failedFromVerifiedClearsTheAssignment(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", mediaFile)
	completeTestVerification(t, openedStore, candidateID, []AssignedFile{{MediaFileID: mediaFile.ID, Path: mediaFile.Path, Size: 10, ModTime: testNow}})

	if err := openedStore.SetCandidateState(ctx, candidateID, CandidateFailed, testNow); err != nil {
		t.Fatal(err)
	}

	if _, found, err := openedStore.LoadVerifiedAssignment(ctx, candidateID); found || err != nil {
		t.Fatalf("gotValue found=%v err=%v, expectedValue no assignment for a failed candidate", found, err)
	}
	if rows := countRows(t, openedStore.database, `SELECT count(*) FROM verified_assignments`); rows != 0 {
		t.Fatalf("gotValue %d rows, expectedValue 0", rows)
	}
}

// primaryFullProposal crée une proposition full principale du candidat dans son groupe courant.
func primaryFullProposal(t *testing.T, openedStore *Store, candidateID int64, percent int) int64 {
	t.Helper()
	ctx := context.Background()
	groupID := candidatesByID(t, openedStore)[candidateID].GroupID
	details := json.RawMessage(fmt.Sprintf(`{"percent":%d}`, percent))
	proposalID, _, err := openedStore.UpsertProposal(ctx, Proposal{CandidateID: candidateID, GroupID: groupID, Kind: ProposalFull, Details: details}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := openedStore.SetGroupPrimary(ctx, groupID, proposalID, PrimaryAuto); err != nil {
		t.Fatal(err)
	}
	return proposalID
}

func openPrimaryIDs(t *testing.T, openedStore *Store) []int64 {
	t.Helper()
	proposals, err := openedStore.ListProposals(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	var identifiers []int64
	for _, proposal := range proposals {
		isOpen := proposal.Decision == ProposalPending || proposal.Decision == ProposalAccepted
		if proposal.Primary && isOpen {
			identifiers = append(identifiers, proposal.ID)
		}
	}
	return identifiers
}

func TestRegroupCandidates_movesOpenProposalsAndKeepsOnePrimaryPerRealGroup(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	firstFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10)
	secondFile := insertTestMediaFile(t, openedStore, "/home/u/media/b.mkv", 20)
	firstCandidate, _ := saveTestCandidate(t, openedStore, "aa", firstFile)
	secondCandidate, _ := saveTestCandidate(t, openedStore, "bb", secondFile)
	if err := openedStore.RegroupCandidates(ctx); err != nil {
		t.Fatal(err)
	}
	firstProposal := primaryFullProposal(t, openedStore, firstCandidate, 100)
	primaryFullProposal(t, openedStore, secondCandidate, 100)
	bridge := Candidate{Infohash: "cc", Tracker: "tracker-a", Name: "Pack", TotalSize: 30}
	bridgeFiles := []CandidateFile{
		{FileIndex: 0, Path: "Pack/a.mkv", Size: 10, MediaFileID: firstFile.ID, MediaSize: 10, MediaModTime: firstFile.ModTime},
		{FileIndex: 1, Path: "Pack/b.mkv", Size: 20, MediaFileID: secondFile.ID, MediaSize: 20, MediaModTime: secondFile.ModTime},
	}
	if _, _, err := openedStore.SaveCandidate(ctx, bridge, bridgeFiles, testNow); err != nil {
		t.Fatal(err)
	}

	if err := openedStore.RegroupCandidates(ctx); err != nil {
		t.Fatal(err)
	}

	proposals, _ := openedStore.ListProposals(ctx, "")
	for _, proposal := range proposals {
		if proposal.GroupID != firstCandidate {
			t.Fatalf("gotValue group %d on %+v, expectedValue the merged group %d", proposal.GroupID, proposal, firstCandidate)
		}
	}
	if gotValue := openPrimaryIDs(t, openedStore); !slices.Equal(gotValue, []int64{firstProposal}) {
		t.Fatalf("gotValue primaries %v, expectedValue only %d", gotValue, firstProposal)
	}
}

func TestRegroupCandidates_electsAPrimaryForAGroupLeftWithoutOne(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10)
	firstCandidate, _ := saveTestCandidate(t, openedStore, "aa", mediaFile)
	secondCandidate, _ := saveTestCandidate(t, openedStore, "bb", mediaFile)
	if err := openedStore.RegroupCandidates(ctx); err != nil {
		t.Fatal(err)
	}
	for _, candidateID := range []int64{firstCandidate, secondCandidate} {
		details := json.RawMessage(`{"percent":100}`)
		// Rattachée à un ancien groupe : le regroupement doit la ramener et élire une principale.
		if _, _, err := openedStore.UpsertProposal(ctx, Proposal{CandidateID: candidateID, GroupID: 99, Kind: ProposalFull, Details: details}, testNow); err != nil {
			t.Fatal(err)
		}
	}

	if err := openedStore.RegroupCandidates(ctx); err != nil {
		t.Fatal(err)
	}

	gotValue := openPrimaryIDs(t, openedStore)
	proposals, _ := openedStore.ListProposals(ctx, "")
	if len(gotValue) != 1 || gotValue[0] != proposals[0].ID || proposals[0].PrimarySource != PrimaryAuto {
		t.Fatalf("gotValue primaries %v in %+v, expectedValue the lowest candidate's full proposal", gotValue, proposals)
	}
}

func TestSetGroupPrimary_leavesAppliedHistoryUntouched(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10)
	firstCandidate, _ := saveTestCandidate(t, openedStore, "aa", mediaFile)
	secondCandidate, _ := saveTestCandidate(t, openedStore, "bb", mediaFile)
	if err := openedStore.RegroupCandidates(ctx); err != nil {
		t.Fatal(err)
	}
	markVerified(t, openedStore, firstCandidate)
	appliedID := primaryFullProposal(t, openedStore, firstCandidate, 100)
	for _, decision := range []ProposalDecision{ProposalAccepted, ProposalApplied} {
		if err := openedStore.SetProposalDecision(ctx, appliedID, decision, testNow); err != nil {
			t.Fatal(err)
		}
	}

	primaryFullProposal(t, openedStore, secondCandidate, 100)

	proposals, _ := openedStore.ListProposals(ctx, "")
	if !proposals[0].Primary || proposals[0].PrimarySource != PrimaryAuto {
		t.Fatalf("gotValue %+v, expectedValue the applied primary kept as history", proposals[0])
	}
}

func TestStore_upgradeKeepsTheBestOfTwoOpenPrimariesBeforeIndexing(t *testing.T) {
	ctx := context.Background()
	databasePath := filepath.Join(t.TempDir(), "necromanciarr.db")
	openedStore, err := Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10)
	firstCandidate, _ := saveTestCandidate(t, openedStore, "aa", mediaFile)
	secondCandidate, _ := saveTestCandidate(t, openedStore, "bb", mediaFile)
	if _, err := openedStore.database.ExecContext(ctx, `DROP INDEX proposals_single_primary`); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		candidateID int64
		percent     int
	}{{firstCandidate, 90}, {secondCandidate, 100}} {
		if _, err := openedStore.database.ExecContext(ctx, `INSERT INTO proposals
	(candidate_id, group_id, kind, decision, warnings, details, created_at, is_primary, primary_source) VALUES (?, 1, 'full', 'pending', '[]', ?, 0, 1, 'auto')`,
			row.candidateID, fmt.Sprintf(`{"percent":%d}`, row.percent)); err != nil {
			t.Fatal(err)
		}
	}
	if err := openedStore.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(databasePath)
	if err != nil {
		t.Fatalf("gotValue %v, expectedValue the upgrade to dedupe primaries before creating the index", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	proposals, _ := reopened.ListProposals(ctx, "")
	if proposals[0].Primary || !proposals[1].Primary {
		t.Fatalf("gotValue %+v, expectedValue only the 100 %% proposal kept as primary", proposals)
	}
}

func TestRegroupCandidates_waitsForAConcurrentWriterInsteadOfFailingBusy(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	saveTestCandidate(t, openedStore, "aa", insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10))
	if err := openedStore.AcquireRunLock(ctx, "holder", "match", testNow, testNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	refresherDone := make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				refresherDone <- nil
				return
			default:
			}
			if err := openedStore.RefreshRunLock(ctx, "holder", testNow.Add(time.Hour)); err != nil {
				refresherDone <- err
				return
			}
		}
	}()

	var regroupErr error
	for attempt := 0; attempt < 50 && regroupErr == nil; attempt++ {
		regroupErr = openedStore.RegroupCandidates(ctx)
	}
	close(stop)

	if err := errors.Join(regroupErr, <-refresherDone); err != nil {
		t.Fatalf("gotValue %v, expectedValue writers serialized by the busy timeout", err)
	}
}

func TestSaveVerification_storesModeAndDefaultsToFull(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	candidateID, _ := saveTestCandidate(t, openedStore, "aa", insertTestMediaFile(t, openedStore, "/home/u/media/a.mkv", 10))
	modeCases := []struct{ writtenMode, expectedValue VerificationMode }{
		{VerificationModeFast, VerificationModeFast},
		{"", VerificationModeFull},
		{VerificationModeFull, VerificationModeFull},
	}
	for _, modeCase := range modeCases {
		verification := Verification{CandidateID: candidateID, TotalPieces: 1, State: VerificationInProgress, Mode: modeCase.writtenMode}
		if err := openedStore.SaveVerification(ctx, verification, testNow); err != nil {
			t.Fatal(err)
		}
		loaded, _, err := openedStore.LoadVerification(ctx, candidateID)
		if err != nil {
			t.Fatal(err)
		}
		if loaded.Mode != modeCase.expectedValue {
			t.Errorf("written %q: gotValue %q, expectedValue %q", modeCase.writtenMode, loaded.Mode, modeCase.expectedValue)
		}
	}

	unknown := Verification{CandidateID: candidateID, TotalPieces: 99, State: VerificationInProgress, Mode: "sampled"}
	if err := openedStore.SaveVerification(ctx, unknown, testNow); !errors.Is(err, ErrUnknownVerificationMode) {
		t.Fatalf("gotValue %v, expectedValue ErrUnknownVerificationMode", err)
	}
	loaded, _, err := openedStore.LoadVerification(ctx, candidateID)
	if err != nil || loaded.TotalPieces != 1 {
		t.Fatalf("unknown mode must write nothing: gotValue %+v (err %v)", loaded, err)
	}
	files := []AssignedFile{{TorrentFileIndex: 0, MediaFileID: 1, Path: "/home/u/media/a.mkv", Size: 10, ModTime: testNow}}
	if err := openedStore.CompleteVerification(ctx, unknown, files, testNow); !errors.Is(err, ErrUnknownVerificationMode) {
		t.Fatalf("complete: gotValue %v, expectedValue ErrUnknownVerificationMode", err)
	}
}

func TestUpgradeSchema_existingVerificationsReadAsFull(t *testing.T) {
	ctx := context.Background()
	databasePath := filepath.Join(t.TempDir(), "necromanciarr.db")
	currentStore, err := Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	candidateID, _ := saveTestCandidate(t, currentStore, "aa", insertTestMediaFile(t, currentStore, "/home/u/media/a.mkv", 10))
	if err := currentStore.SaveVerification(ctx, Verification{CandidateID: candidateID, TotalPieces: 1, State: VerificationComplete}, testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := currentStore.database.ExecContext(ctx, `ALTER TABLE verifications DROP COLUMN mode`); err != nil {
		t.Fatal(err)
	}
	if err := currentStore.Close(); err != nil {
		t.Fatal(err)
	}

	upgradedStore, err := Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = upgradedStore.Close() }()
	loaded, found, err := upgradedStore.LoadVerification(ctx, candidateID)
	if err != nil || !found {
		t.Fatalf("load: %v %v", found, err)
	}
	if loaded.Mode != VerificationModeFull {
		t.Fatalf("gotValue %q, expectedValue %q", loaded.Mode, VerificationModeFull)
	}
}

func TestListFastVerifiedCandidates_skipsCompleteFullAndApplied(t *testing.T) {
	ctx := context.Background()
	openedStore := openTestStore(t)
	type scenario struct {
		infohash    string
		mode        VerificationMode
		decision    ProposalDecision
		interrupted bool
	}
	scenarios := []scenario{
		{"aa", VerificationModeFast, ProposalPending, false},
		{"bb", VerificationModeFull, ProposalPending, false},
		{"cc", VerificationModeFast, ProposalApplied, false},
		{"dd", VerificationModeFull, ProposalPending, true},
	}
	candidateIDs := make([]int64, len(scenarios))
	for index, current := range scenarios {
		mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/"+current.infohash+".mkv", 10)
		candidateID, _ := saveTestCandidate(t, openedStore, current.infohash, mediaFile)
		candidateIDs[index] = candidateID
		if err := openedStore.SetCandidateState(ctx, candidateID, CandidateFetched, testNow); err != nil {
			t.Fatal(err)
		}
		files := []AssignedFile{{TorrentFileIndex: 0, MediaFileID: mediaFile.ID, Path: mediaFile.Path, Size: 10, ModTime: testNow}}
		verification := Verification{CandidateID: candidateID, TotalPieces: 1, Mode: current.mode}
		if err := openedStore.CompleteVerification(ctx, verification, files, testNow); err != nil {
			t.Fatal(err)
		}
		if current.interrupted {
			// Un re-hachage full interrompu remplace la vérification terminée par une vérification en cours.
			verification.State = VerificationInProgress
			if err := openedStore.SaveVerification(ctx, verification, testNow); err != nil {
				t.Fatal(err)
			}
		}
		proposalID, err := openedStore.CreateProposal(ctx, Proposal{CandidateID: candidateID, Kind: ProposalFull}, testNow)
		if err != nil {
			t.Fatal(err)
		}
		if current.decision == ProposalApplied {
			for _, step := range []ProposalDecision{ProposalAccepted, ProposalApplied} {
				if err := openedStore.SetProposalDecision(ctx, proposalID, step, testNow); err != nil {
					t.Fatal(err)
				}
			}
		}
	}

	gotValue, err := openedStore.ListFastVerifiedCandidates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	valeurAttendue := []int64{candidateIDs[0], candidateIDs[3]}
	var valeurObtenue []int64
	for _, candidate := range gotValue {
		valeurObtenue = append(valeurObtenue, candidate.ID)
	}
	if !slices.Equal(valeurObtenue, valeurAttendue) {
		t.Fatalf("valeurObtenue %v, valeurAttendue %v", valeurObtenue, valeurAttendue)
	}
}

// saveTrackerCandidate enregistre un candidat de ce tracker associé au fichier local donné.
func saveTrackerCandidate(t *testing.T, openedStore *Store, infohash, tracker string, mediaFile MediaFile) int64 {
	t.Helper()
	candidate := Candidate{Infohash: infohash, Tracker: tracker, Name: "Film", TotalSize: mediaFile.Size}
	files := []CandidateFile{{FileIndex: 0, Path: "Film/film.mkv", Size: mediaFile.Size, MediaFileID: mediaFile.ID, MediaSize: mediaFile.Size, MediaModTime: mediaFile.ModTime}}
	candidateID, _, err := openedStore.SaveCandidate(context.Background(), candidate, files, testNow)
	if err != nil {
		t.Fatal(err)
	}
	return candidateID
}

func contestedIDs(t *testing.T, openedStore *Store) []int64 {
	t.Helper()
	contested, err := openedStore.ListContestedCandidateIDs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return slices.Sorted(maps.Keys(contested))
}

func TestListContestedCandidateIDs_differentInfohashesOnTheSameFileAreBothContested(t *testing.T) {
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/film.mkv", 10)
	firstID := saveTrackerCandidate(t, openedStore, "aa", "tracker-a", mediaFile)
	secondID := saveTrackerCandidate(t, openedStore, "bb", "tracker-b", mediaFile)
	insertTestMediaFile(t, openedStore, "/home/u/media/other.mkv", 10)
	lonelyFile := insertTestMediaFile(t, openedStore, "/home/u/media/lonely.mkv", 20)
	saveTrackerCandidate(t, openedStore, "cc", "tracker-a", lonelyFile)

	valeurAttendue := []int64{firstID, secondID}
	valeurObtenue := contestedIDs(t, openedStore)
	if !slices.Equal(valeurObtenue, valeurAttendue) {
		t.Fatalf("valeurObtenue %v, valeurAttendue %v", valeurObtenue, valeurAttendue)
	}
}

func TestListContestedCandidateIDs_sameInfohashOnTwoTrackersIsNotContested(t *testing.T) {
	openedStore := openTestStore(t)
	mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/film.mkv", 10)
	saveTrackerCandidate(t, openedStore, "aa", "tracker-a", mediaFile)
	saveTrackerCandidate(t, openedStore, "aa", "tracker-b", mediaFile)

	valeurObtenue := contestedIDs(t, openedStore)
	if len(valeurObtenue) != 0 {
		t.Fatalf("valeurObtenue %v, valeurAttendue aucun candidat disputé", valeurObtenue)
	}
}

func TestListContestedCandidateIDs_staleOrFailedRivalDoesNotContest(t *testing.T) {
	for _, rivalState := range []CandidateState{CandidateStale, CandidateFailed} {
		t.Run(string(rivalState), func(t *testing.T) {
			openedStore := openTestStore(t)
			mediaFile := insertTestMediaFile(t, openedStore, "/home/u/media/film.mkv", 10)
			liveID := saveTrackerCandidate(t, openedStore, "aa", "tracker-a", mediaFile)
			rivalID := saveTrackerCandidate(t, openedStore, "bb", "tracker-b", mediaFile)
			if err := openedStore.SetCandidateState(context.Background(), rivalID, rivalState, testNow); err != nil {
				t.Fatal(err)
			}

			valeurAttendue := false
			valeurObtenue := slices.Contains(contestedIDs(t, openedStore), liveID)
			if valeurObtenue != valeurAttendue {
				t.Fatalf("candidat vivant disputé : valeurObtenue %v, valeurAttendue %v", valeurObtenue, valeurAttendue)
			}
		})
	}
}
