package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"necromanciarr/internal/config"
	"necromanciarr/internal/dedupe"
	"necromanciarr/internal/doctor"
	"necromanciarr/internal/fsys"
	"necromanciarr/internal/fsys/fsystest"
	"necromanciarr/internal/hashsource"
	"necromanciarr/internal/i18n"
	"necromanciarr/internal/linker"
	"necromanciarr/internal/pipeline"
	"necromanciarr/internal/qbit"
	"necromanciarr/internal/repair"
	"necromanciarr/internal/store"
)

// agedModTime est assez ancien pour que dedupe ne tienne aucun fichier pour « en cours d'écriture ».
var agedModTime = time.Now().Add(-time.Hour).Truncate(time.Second)

// clientTorrentRoot est la vue du client torrent sur la racine torrent du test.
const clientTorrentRoot = "/data/torrents"

// fakeMaintenanceClient enregistre les chemins recontrôlés (vue du client) ; il n'a aucun moyen de reprendre un torrent.
type fakeMaintenanceClient struct {
	recheckedPaths []string
	recheckErr     error
	readOnly       bool
	listingErr     error
	listedPaths    []string
}

func (client *fakeMaintenanceClient) ReadOnly() bool { return client.readOnly }

func (client *fakeMaintenanceClient) TorrentsCovering(_ context.Context, path string) ([]string, error) {
	client.listedPaths = append(client.listedPaths, path)
	return nil, client.listingErr
}

func (client *fakeMaintenanceClient) RecheckPath(_ context.Context, path string) error {
	client.recheckedPaths = append(client.recheckedPaths, path)
	return client.recheckErr
}

func (*fakeMaintenanceClient) TorrentForPath(context.Context, string) (repair.TorrentRef, bool, error) {
	return repair.TorrentRef{}, false, nil
}

type maintenanceFixture struct {
	t           *testing.T
	store       *store.Store
	libraryDir  string
	torrentRoot string
	linkDir     string
	moviePath   string
	copyPath    string
	client      *fakeMaintenanceClient
	resumer     *fakeResumer
	settings    config.Config
}

func writeAgedFile(t *testing.T, path string, content []byte, modTime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatal(err)
	}
}

// newMaintenanceFixture : un film dans la bibliothèque, sa copie identique sous la racine torrent.
func newMaintenanceFixture(t *testing.T) *maintenanceFixture {
	t.Helper()
	fixture := &maintenanceFixture{
		t: t, store: openTestStore(t), libraryDir: t.TempDir(), torrentRoot: t.TempDir(), linkDir: t.TempDir(),
		client: &fakeMaintenanceClient{}, resumer: &fakeResumer{},
	}
	content := bytes.Repeat([]byte("necromanciarr"), 512)
	fixture.moviePath = filepath.Join(fixture.libraryDir, "movie.mkv")
	fixture.copyPath = filepath.Join(fixture.torrentRoot, "Movie", "movie.mkv")
	writeAgedFile(t, fixture.moviePath, content, agedModTime)
	writeAgedFile(t, fixture.copyPath, content, agedModTime)
	fixture.addMedia(fixture.moviePath)
	fixture.settings = config.Config{
		LibraryRoots: []string{fixture.libraryDir}, LinkDirs: []string{fixture.linkDir},
		Dedupe: config.Dedupe{TorrentRoots: []string{fixture.torrentRoot}, Kinds: []string{"symlink"}, RelativeSymlinks: true, RecheckAfter: true, Verify: "full"},
	}
	return fixture
}

// registry déclare la bibliothèque du cas ; la racine torrent et le dossier de liens sont des dossiers distincts.
func (fixture *maintenanceFixture) registry() *fsys.Registry {
	return fsystest.LocalRegistry(fixture.t, fixture.libraryDir)
}

func (fixture *maintenanceFixture) addMedia(path string) {
	fixture.t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		fixture.t.Fatal(err)
	}
	if err := fixture.store.UpsertMediaFile(context.Background(), store.MediaFile{Path: path, Size: info.Size(), ModTime: info.ModTime()}); err != nil {
		fixture.t.Fatal(err)
	}
}

func (fixture *maintenanceFixture) service() Service {
	mapper := linker.NewMapper([]config.PathRule{{From: fixture.torrentRoot, To: clientTorrentRoot}})
	deps := Deps{
		Store: fixture.store, Stages: pipeline.Deps{Store: fixture.store, ClientMapper: mapper, Registry: fixture.registry()}, Client: fixture.resumer,
		Config: fixture.settings, Now: func() time.Time { return fixedNow },
	}
	if fixture.client != nil {
		deps.Maintenance = fixture.client
	}
	return New(deps)
}

func (fixture *maintenanceFixture) proposalsOfKind(kind store.ProposalKind) []store.Proposal {
	fixture.t.Helper()
	proposals, err := fixture.store.ListProposals(context.Background(), "")
	if err != nil {
		fixture.t.Fatal(err)
	}
	var ofKind []store.Proposal
	for _, proposal := range proposals {
		if proposal.Kind == kind {
			ofKind = append(ofKind, proposal)
		}
	}
	return ofKind
}

func (fixture *maintenanceFixture) decisionOf(proposalID int64) store.ProposalDecision {
	fixture.t.Helper()
	for _, proposal := range fixture.proposalsOfKind(store.ProposalDedupe) {
		if proposal.ID == proposalID {
			return proposal.Decision
		}
	}
	for _, proposal := range fixture.proposalsOfKind(store.ProposalRepair) {
		if proposal.ID == proposalID {
			return proposal.Decision
		}
	}
	fixture.t.Fatalf("proposal %d not found", proposalID)
	return ""
}

func (fixture *maintenanceFixture) planOne(service Service) DedupeProposal {
	fixture.t.Helper()
	proposals, err := service.DedupePlan(context.Background())
	if err != nil || len(proposals) != 1 {
		fixture.t.Fatalf("gotValue %+v %v, expectedValue one dedupe proposal", proposals, err)
	}
	return proposals[0]
}

func isRegularFile(t *testing.T, path string) bool {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().IsRegular()
}

func TestApp_dedupePlanPersistsIdempotentProposalsAfterRecover(t *testing.T) {
	fixture := newMaintenanceFixture(t)
	service := fixture.service()
	leftover := fixture.copyPath + dedupe.TemporaryMarker + "6656-interrupted"
	writeAgedFile(t, leftover, []byte("leftover"), agedModTime)

	first := fixture.planOne(service)

	if _, err := os.Lstat(leftover); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("gotValue %v, expectedValue the interrupted entry removed by Recover before the plan", err)
	}
	details := first.Details
	isExpected := first.Decision == store.ProposalPending && details.TorrentPath == fixture.copyPath &&
		details.LibraryPath == fixture.moviePath && details.Kind == "symlink" && details.Actionable &&
		details.SavedBytes == details.Size && details.BytesToRead == 2*details.Size && details.Method == "full"
	if !isExpected {
		t.Fatalf("gotValue %+v, expectedValue a pending actionable symlink proposal with its read estimate", first)
	}
	second := fixture.planOne(service)
	if second.ID != first.ID || len(fixture.proposalsOfKind(store.ProposalDedupe)) != 1 {
		t.Fatalf("gotValue %d (%d stored), expectedValue the same proposal %d on rerun", second.ID, len(fixture.proposalsOfKind(store.ProposalDedupe)), first.ID)
	}

	changedModTime := agedModTime.Add(-time.Minute)
	if err := os.Chtimes(fixture.copyPath, changedModTime, changedModTime); err != nil {
		t.Fatal(err)
	}
	third := fixture.planOne(service)

	if third.ID == first.ID || fixture.decisionOf(first.ID) != store.ProposalSuperseded {
		t.Fatalf("gotValue %d and old %s, expectedValue a new proposal superseding the old one", third.ID, fixture.decisionOf(first.ID))
	}
}

func TestApp_dedupePlanRefusesTorrentRootsInsideTheLibraryBeforeRecover(t *testing.T) {
	fixture := newMaintenanceFixture(t)
	leftover := filepath.Join(fixture.libraryDir, "movie.mkv"+dedupe.TemporaryMarker+"6656-x")
	writeAgedFile(t, leftover, []byte("x"), agedModTime)
	fixture.settings.Dedupe.TorrentRoots = []string{fixture.libraryDir}

	_, err := fixture.service().DedupePlan(context.Background())

	if _, statErr := os.Lstat(leftover); !errors.Is(err, dedupe.ErrTorrentRootOverlapsLibrary) || statErr != nil {
		t.Fatalf("gotValue %v (leftover stat %v), expectedValue a refusal before any library change", err, statErr)
	}
}

func TestApp_dedupeAcceptAppliesOnlyAcceptedProposals(t *testing.T) {
	fixture := newMaintenanceFixture(t)
	service := fixture.service()
	ctx := context.Background()
	proposal := fixture.planOne(service)

	if _, err := service.DedupeAccept(ctx, proposal.ID); !errors.Is(err, ErrNotAccepted) || !isRegularFile(t, fixture.copyPath) {
		t.Fatalf("pending: gotValue %v, expectedValue ErrNotAccepted and no change", err)
	}
	if err := service.Choose(ctx, proposal.ID); !errors.Is(err, ErrNotATorrentProposal) {
		t.Fatalf("choose: gotValue %v, expectedValue ErrNotATorrentProposal", err)
	}
	if _, err := service.Force(ctx, proposal.ID); !errors.Is(err, ErrNotATorrentProposal) {
		t.Fatalf("force: gotValue %v, expectedValue ErrNotATorrentProposal", err)
	}
	if err := service.Accept(ctx, proposal.ID); err != nil {
		t.Fatal(err)
	}
	dryRun, err := service.DedupeAccept(ctx, proposal.ID, DryRun)
	if err != nil || !dryRun.DryRun || dryRun.Applied || dryRun.LinkTarget == "" || !isRegularFile(t, fixture.copyPath) ||
		fixture.decisionOf(proposal.ID) != store.ProposalAccepted {
		t.Fatalf("dry run: gotValue %+v %v, expectedValue checks only", dryRun, err)
	}

	applied, err := service.DedupeAccept(ctx, proposal.ID)

	if err != nil || !applied.Applied || fixture.decisionOf(proposal.ID) != store.ProposalApplied || isRegularFile(t, fixture.copyPath) {
		t.Fatalf("gotValue %+v %v, expectedValue the copy replaced by a link and the proposal applied", applied, err)
	}
	resolved, err := filepath.EvalSymlinks(fixture.copyPath)
	if expectedValue, _ := filepath.EvalSymlinks(fixture.moviePath); err != nil || resolved != expectedValue {
		t.Fatalf("gotValue %s %v, expectedValue a link to the library file", resolved, err)
	}
	links, err := fixture.store.ListLinks(ctx, "")
	if err != nil || len(links) != 1 || links[0].LinkPath != fixture.copyPath {
		t.Fatalf("gotValue %+v %v, expectedValue the link recorded", links, err)
	}
}

func TestApp_acceptRefusesADedupeProposalListedForInformationOnly(t *testing.T) {
	fixture := newMaintenanceFixture(t)
	details, err := json.Marshal(DedupeDetails{TorrentPath: fixture.copyPath, Ambiguous: []string{"/home/u/a.mkv", "/home/u/b.mkv"}})
	if err != nil {
		t.Fatal(err)
	}
	proposalID, err := fixture.store.CreateProposal(context.Background(), store.Proposal{Kind: store.ProposalDedupe, Details: details}, fixedNow)
	if err != nil {
		t.Fatal(err)
	}

	if err := fixture.service().Accept(context.Background(), proposalID); !errors.Is(err, ErrNotActionable) {
		t.Fatalf("gotValue %v, expectedValue ErrNotActionable", err)
	}
}

func TestApp_dedupeRechecksThroughClientViewPathAndKeepsIncompleteTorrentsPaused(t *testing.T) {
	fixture := newMaintenanceFixture(t)
	fixture.client.recheckErr = fmt.Errorf("%w: aa (progress 0.9)", qbit.ErrIncompleteAfterRecheck)
	service := fixture.service()
	ctx := context.Background()
	proposal := fixture.planOne(service)
	if err := service.Accept(ctx, proposal.ID); err != nil {
		t.Fatal(err)
	}

	result, err := service.DedupeAccept(ctx, proposal.ID)

	expectedPath := clientTorrentRoot + "/Movie/movie.mkv"
	if err != nil || !result.Applied || !slices.Equal(fixture.client.recheckedPaths, []string{expectedPath}) {
		t.Fatalf("gotValue %+v %v %v, expectedValue one recheck of %s", result, err, fixture.client.recheckedPaths, expectedPath)
	}
	stored := fixture.proposalsOfKind(store.ProposalDedupe)[0]
	if !hasWarning(result.Warnings, i18n.KeyWarningPausedIncompleteAfterRecheck) || !hasStoredWarning(stored.Warnings, i18n.KeyWarningPausedIncompleteAfterRecheck) ||
		len(fixture.resumer.resumed) != 0 {
		t.Fatalf("gotValue %+v and stored %v, resumed %v, expectedValue the paused warning and no resume", result, stored.Warnings, fixture.resumer.resumed)
	}

	quiet := newMaintenanceFixture(t)
	quiet.settings.Dedupe.RecheckAfter = false
	quietService := quiet.service()
	quietProposal := quiet.planOne(quietService)
	if err := quietService.Accept(ctx, quietProposal.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := quietService.DedupeAccept(ctx, quietProposal.ID); err != nil || len(quiet.client.recheckedPaths) != 0 {
		t.Fatalf("recheckAfter off: gotValue %v %v, expectedValue no recheck", err, quiet.client.recheckedPaths)
	}
}

// brokenLink pose sous directory un lien symbolique vers une cible absente et l'enregistre avec la taille, la date
// et l'empreinte du fichier renommé attendu.
func (fixture *maintenanceFixture) brokenLink(directory, name, expectedPath string) string {
	fixture.t.Helper()
	linkPath := filepath.Join(directory, name)
	oldTarget := filepath.Join(fixture.libraryDir, "old-"+name)
	if err := os.MkdirAll(filepath.Dir(linkPath), 0o750); err != nil {
		fixture.t.Fatal(err)
	}
	if err := os.Symlink(oldTarget, linkPath); err != nil {
		fixture.t.Fatal(err)
	}
	info, err := os.Stat(expectedPath)
	if err != nil {
		fixture.t.Fatal(err)
	}
	fingerprint, _, err := dedupe.HeadTailFingerprint(context.Background(), nil, nil, expectedPath, info.Size(), info.ModTime(), true)
	if err != nil {
		fixture.t.Fatal(err)
	}
	link := store.Link{
		Kind: "symlink", LinkPath: linkPath, TargetPath: oldTarget, Size: info.Size(), Fingerprint: fingerprint,
		State: store.LinkOK, ModTime: info.ModTime(), CreatedAt: fixedNow, VerifiedAt: fixedNow,
	}
	if err := fixture.store.RecordLink(context.Background(), link); err != nil {
		fixture.t.Fatal(err)
	}
	return linkPath
}

// repairLayout : un lien réparable (cible renommée), un lien ambigu (deux fichiers identiques) et un lien perdu.
func (fixture *maintenanceFixture) repairLayout() (repairable, ambiguous, lost string) {
	fixture.t.Helper()
	renamed := filepath.Join(fixture.libraryDir, "renamed.mkv")
	writeAgedFile(fixture.t, renamed, bytes.Repeat([]byte("renamed"), 300), agedModTime)
	twinContent := bytes.Repeat([]byte("twin"), 700)
	firstTwin, secondTwin := filepath.Join(fixture.libraryDir, "twin-a.mkv"), filepath.Join(fixture.libraryDir, "twin-b.mkv")
	writeAgedFile(fixture.t, firstTwin, twinContent, agedModTime)
	writeAgedFile(fixture.t, secondTwin, twinContent, agedModTime)
	for _, path := range []string{renamed, firstTwin, secondTwin} {
		fixture.addMedia(path)
	}
	repairable = fixture.brokenLink(fixture.linkDir, "Movie/movie.mkv", renamed)
	ambiguous = fixture.brokenLink(fixture.linkDir, "Twin/twin.mkv", firstTwin)
	lostTarget := filepath.Join(fixture.t.TempDir(), "unknown.mkv")
	writeAgedFile(fixture.t, lostTarget, []byte("no library file of this size"), agedModTime)
	lost = fixture.brokenLink(fixture.linkDir, "Lost/lost.mkv", lostTarget)
	return repairable, ambiguous, lost
}

func repairByLink(proposals []RepairProposal, linkPath string) RepairProposal {
	for _, proposal := range proposals {
		if proposal.Details.LinkPath == linkPath {
			return proposal
		}
	}
	return RepairProposal{}
}

func TestApp_repairScanListsAmbiguousButNotActionable(t *testing.T) {
	fixture := newMaintenanceFixture(t)
	repairablePath, ambiguousPath, lostPath := fixture.repairLayout()
	service := fixture.service()
	ctx := context.Background()

	proposals, err := service.RepairScan(ctx, "")

	repairable, ambiguous, lost := repairByLink(proposals, repairablePath), repairByLink(proposals, ambiguousPath), repairByLink(proposals, lostPath)
	isExpected := err == nil && len(proposals) == 3 && repairable.Details.Actionable &&
		repairable.Details.NewTarget == filepath.Join(fixture.libraryDir, "renamed.mkv") && !ambiguous.Details.Actionable &&
		len(ambiguous.Details.Candidates) == 2 && lost.Details.Status == RepairStatusLost && !lost.Details.Actionable
	if !isExpected {
		t.Fatalf("gotValue %+v %v, expectedValue one repairable, one ambiguous and one lost link", proposals, err)
	}
	for _, informative := range []int64{ambiguous.ID, lost.ID} {
		if err := service.Accept(ctx, informative); !errors.Is(err, ErrNotActionable) {
			t.Fatalf("proposal %d: gotValue %v, expectedValue ErrNotActionable", informative, err)
		}
	}
	rerun, err := service.RepairScan(ctx, "")
	if err != nil || repairByLink(rerun, repairablePath).ID != repairable.ID || len(fixture.proposalsOfKind(store.ProposalRepair)) != 3 {
		t.Fatalf("gotValue %+v %v, expectedValue the same three proposals", rerun, err)
	}
	if _, err := service.RepairScan(ctx, fixture.libraryDir); !errors.Is(err, ErrDirectoryInLibrary) {
		t.Fatalf("library dir: gotValue %v, expectedValue ErrDirectoryInLibrary", err)
	}
}

func TestApp_repairAcceptReplacesOnlyBrokenLinksInsideRoots(t *testing.T) {
	fixture := newMaintenanceFixture(t)
	renamed := filepath.Join(fixture.libraryDir, "renamed.mkv")
	writeAgedFile(t, renamed, bytes.Repeat([]byte("renamed"), 300), agedModTime)
	fixture.addMedia(renamed)
	insideLink := fixture.brokenLink(fixture.linkDir, "Movie/movie.mkv", renamed)
	outsideLink := fixture.brokenLink(t.TempDir(), "Elsewhere/movie.mkv", renamed)
	service := fixture.service()
	ctx := context.Background()
	proposals, err := service.RepairScan(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	inside, outside := repairByLink(proposals, insideLink), repairByLink(proposals, outsideLink)

	if _, err := service.RepairAccept(ctx, inside.ID); !errors.Is(err, ErrNotAccepted) {
		t.Fatalf("pending: gotValue %v, expectedValue ErrNotAccepted", err)
	}
	for _, proposalID := range []int64{inside.ID, outside.ID} {
		if err := service.Accept(ctx, proposalID); err != nil {
			t.Fatal(err)
		}
	}
	applied, err := service.RepairAccept(ctx, inside.ID)
	resolved, resolveErr := filepath.EvalSymlinks(insideLink)
	expectedTarget, _ := filepath.EvalSymlinks(renamed)
	if err != nil || !applied.Applied || resolveErr != nil || resolved != expectedTarget || fixture.decisionOf(inside.ID) != store.ProposalApplied {
		t.Fatalf("inside: gotValue %+v %v (%s %v), expectedValue the link repaired", applied, err, resolved, resolveErr)
	}
	links, err := fixture.store.ListLinks(ctx, "")
	if err != nil || !slices.ContainsFunc(links, func(link store.Link) bool { return link.LinkPath == insideLink && link.TargetPath == renamed }) {
		t.Fatalf("gotValue %+v %v, expectedValue the record pointing at the new target", links, err)
	}

	_, err = service.RepairAccept(ctx, outside.ID)

	target, readErr := os.Readlink(outsideLink)
	if !errors.Is(err, repair.ErrOutsideRoots) || fixture.decisionOf(outside.ID) != store.ProposalFailed || readErr != nil ||
		!strings.Contains(target, "old-") {
		t.Fatalf("outside: gotValue %v (%s), expectedValue ErrOutsideRoots, a failed proposal and the link untouched", err, target)
	}
}

func TestApp_doctorWrapsDoctorPackage(t *testing.T) {
	libraryDir := t.TempDir()
	writeAgedFile(t, filepath.Join(libraryDir, "film.mkv"), []byte("x"), agedModTime)
	settings := config.Config{
		LibraryRoots: []string{libraryDir}, TorrentClients: []config.TorrentClient{{Type: "qbittorrent", BaseURL: "http://example.com:8080"}},
	}
	blocking := doctor.Deps{NewTorrentClient: func(config.TorrentClient) (doctor.TorrentClient, error) { return blockingClient{}, nil }}
	service := New(Deps{Config: settings, DoctorDeps: blocking})
	ctx := context.Background()

	report, err := service.Doctor(ctx, DoctorOptions{CheckIDs: []string{"library-roots"}})
	if err != nil || len(report.Checks) != 1 || report.Checks[0].Result.Status != doctor.OK || report.Worst != doctor.OK {
		t.Fatalf("gotValue %+v %v, expectedValue one passing library check", report, err)
	}
	if _, err := service.Doctor(ctx, DoctorOptions{CheckIDs: []string{"nope"}}); !errors.Is(err, ErrUnknownCheck) || !strings.Contains(err.Error(), "library-roots") {
		t.Fatalf("gotValue %v, expectedValue ErrUnknownCheck listing the valid ids", err)
	}
	started := time.Now()
	report, err = service.Doctor(ctx, DoctorOptions{CheckIDs: []string{doctor.IDQbittorrent}, Timeout: 20 * time.Millisecond})
	if err != nil || report.Worst != doctor.Fail || report.Checks[0].Result.Code != doctor.CodeCheckTimeout || time.Since(started) > 5*time.Second {
		t.Fatalf("gotValue %+v %v, expectedValue the check stopped by its timeout", report, err)
	}
}

type blockingClient struct{}

func (blockingClient) Version(ctx context.Context) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

func (blockingClient) CountTorrents(ctx context.Context) (int, bool, error) {
	<-ctx.Done()
	return 0, false, ctx.Err()
}

func TestApp_applyWithAcceptPendingChecksKindAndDecisionBeforeAccepting(t *testing.T) {
	fixture := newMaintenanceFixture(t)
	service := fixture.service()
	ctx := context.Background()
	dedupeProposal := fixture.planOne(service)
	repairDetails, err := json.Marshal(RepairDetails{Status: RepairStatusRepairable, LinkPath: "/home/u/links/a.mkv", Actionable: true})
	if err != nil {
		t.Fatal(err)
	}
	repairID, err := fixture.store.CreateProposal(ctx, store.Proposal{Kind: store.ProposalRepair, Details: repairDetails}, fixedNow)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := service.DedupeAccept(ctx, repairID, AcceptPending); !errors.Is(err, ErrWrongProposalKind) || fixture.decisionOf(repairID) != store.ProposalPending {
		t.Fatalf("wrong kind: gotValue %v (%s), expectedValue ErrWrongProposalKind and the proposal untouched", err, fixture.decisionOf(repairID))
	}
	if _, err := service.RepairAccept(ctx, dedupeProposal.ID, AcceptPending); !errors.Is(err, ErrWrongProposalKind) || fixture.decisionOf(dedupeProposal.ID) != store.ProposalPending {
		t.Fatalf("wrong kind: gotValue %v, expectedValue ErrWrongProposalKind and the proposal untouched", err)
	}
	if err := service.Reject(ctx, repairID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RepairAccept(ctx, repairID, AcceptPending); !errors.Is(err, ErrNotAccepted) || fixture.decisionOf(repairID) != store.ProposalRejected {
		t.Fatalf("rejected: gotValue %v (%s), expectedValue ErrNotAccepted and still rejected", err, fixture.decisionOf(repairID))
	}

	applied, err := service.DedupeAccept(ctx, dedupeProposal.ID, AcceptPending)

	if err != nil || !applied.Applied || fixture.decisionOf(dedupeProposal.ID) != store.ProposalApplied {
		t.Fatalf("gotValue %+v %v, expectedValue the pending proposal accepted then applied", applied, err)
	}
}

func TestApp_dedupeApplyOfAFileChangedSincePlanIsStale(t *testing.T) {
	fixture := newMaintenanceFixture(t)
	service := fixture.service()
	ctx := context.Background()
	proposal := fixture.planOne(service)
	if err := service.Accept(ctx, proposal.ID); err != nil {
		t.Fatal(err)
	}
	changedModTime := agedModTime.Add(-time.Minute)
	if err := os.Chtimes(fixture.copyPath, changedModTime, changedModTime); err != nil {
		t.Fatal(err)
	}

	_, err := service.DedupeAccept(ctx, proposal.ID)

	if !errors.Is(err, ErrStaleProposal) || fixture.decisionOf(proposal.ID) != store.ProposalSuperseded || !isRegularFile(t, fixture.copyPath) {
		t.Fatalf("gotValue %v (%s), expectedValue ErrStaleProposal, superseded and no link", err, fixture.decisionOf(proposal.ID))
	}
}

func TestApp_rejectedDedupeProposalStaysRejectedOnAnIdenticalRerun(t *testing.T) {
	fixture := newMaintenanceFixture(t)
	service := fixture.service()
	proposal := fixture.planOne(service)
	if err := service.Reject(context.Background(), proposal.ID); err != nil {
		t.Fatal(err)
	}

	rerun := fixture.planOne(service)

	if rerun.ID != proposal.ID || rerun.Decision != store.ProposalRejected || len(fixture.proposalsOfKind(store.ProposalDedupe)) != 1 {
		t.Fatalf("gotValue %+v, expectedValue the same rejected proposal and no new one", rerun)
	}
}

func TestApp_repairScanWithoutDirKeepsProposalsOfAnEarlierDirScan(t *testing.T) {
	fixture := newMaintenanceFixture(t)
	scanDir := t.TempDir()
	unknownLink := filepath.Join(scanDir, "Show", "episode.mkv")
	if err := os.MkdirAll(filepath.Dir(unknownLink), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(fixture.libraryDir, "gone.mkv"), unknownLink); err != nil {
		t.Fatal(err)
	}
	service := fixture.service()
	ctx := context.Background()

	fromDir, err := service.RepairScan(ctx, scanDir+string(filepath.Separator)+".")
	found := repairByLink(fromDir, unknownLink)
	if err != nil || found.ID == 0 || found.Details.ScanDirectory != scanDir {
		t.Fatalf("gotValue %+v %v, expectedValue the unknown link listed with its cleaned absolute scan directory", fromDir, err)
	}
	if _, err := service.RepairScan(ctx, ""); err != nil {
		t.Fatal(err)
	}

	if fixture.decisionOf(found.ID) != store.ProposalPending {
		t.Fatalf("gotValue %s, expectedValue the --dir proposal left open by a plain scan", fixture.decisionOf(found.ID))
	}
}

func TestApp_repairRechecksTheRepointedLinkThroughTheClientAndNeverResumes(t *testing.T) {
	fixture := newMaintenanceFixture(t)
	fixture.client.recheckErr = fmt.Errorf("%w: aa (progress 0.9)", qbit.ErrIncompleteAfterRecheck)
	repairablePath, _, _ := fixture.repairLayout()
	service := fixture.service()
	ctx := context.Background()
	proposals, err := service.RepairScan(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	repairable := repairByLink(proposals, repairablePath)
	if err := service.Accept(ctx, repairable.ID); err != nil {
		t.Fatal(err)
	}

	result, err := service.RepairAccept(ctx, repairable.ID)

	if err != nil || !result.Applied || !slices.Equal(fixture.client.recheckedPaths, []string{repairablePath}) {
		t.Fatalf("gotValue %+v %v %v, expectedValue one recheck of the repaired link", result, err, fixture.client.recheckedPaths)
	}
	if !hasWarning(result.Warnings, i18n.KeyWarningPausedIncompleteAfterRecheck) || len(fixture.resumer.resumed) != 0 {
		t.Fatalf("gotValue %+v resumed %v, expectedValue the paused warning and no resume", result, fixture.resumer.resumed)
	}
}

func TestApp_repairWithoutClientKeepsHeuristicMethodsNonActionable(t *testing.T) {
	fixture := newMaintenanceFixture(t)
	repairablePath, _, _ := fixture.repairLayout()
	service := New(Deps{Store: fixture.store, Stages: pipeline.Deps{Store: fixture.store, Registry: fixture.registry()}, Config: fixture.settings, Now: func() time.Time { return fixedNow }})
	ctx := context.Background()

	proposals, err := service.RepairScan(ctx, "")

	repairable := repairByLink(proposals, repairablePath)
	isHeuristic := repairable.Details.Method == string(repair.BySizeAndModTime) || repairable.Details.Method == string(repair.ByFingerprint)
	if err != nil || !isHeuristic || repairable.Details.Actionable || repairable.Details.Reason != RepairReasonNeedsClientRecheck {
		t.Fatalf("gotValue %+v %v, expectedValue a listed but non-actionable repair needing a client recheck", repairable, err)
	}
	if err := service.Accept(ctx, repairable.ID); !errors.Is(err, ErrNotActionable) {
		t.Fatalf("gotValue %v, expectedValue ErrNotActionable", err)
	}
}

func TestApp_dedupePlanWarnsWhenNoClientWillRecheckALinkToTheLibrary(t *testing.T) {
	testCases := map[string]struct {
		withClient      bool
		recheckAfter    bool
		expectedWarning bool
	}{
		"client and recheck":   {withClient: true, recheckAfter: true, expectedWarning: false},
		"no client":            {withClient: false, recheckAfter: true, expectedWarning: true},
		"recheck switched off": {withClient: true, recheckAfter: false, expectedWarning: true},
	}
	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			fixture := newMaintenanceFixture(t)
			fixture.settings.Dedupe.RecheckAfter = testCase.recheckAfter
			if !testCase.withClient {
				fixture.client = nil
			}

			proposal := fixture.planOne(fixture.service())

			gotWarning := hasWarning(proposal.Warnings, i18n.KeyWarningNoClientRecheck)
			if gotWarning != testCase.expectedWarning {
				t.Fatalf("gotValue %v, expectedValue warning %v", proposal.Warnings, testCase.expectedWarning)
			}
		})
	}
}

func TestApp_dedupeAsksTheStorageForTheHashesRecordedInTheCapabilityCache(t *testing.T) {
	fixture := newMaintenanceFixture(t)
	mountPath := filepath.Join(t.TempDir(), "remote")
	fixture.settings.FSProviders = []config.FSProvider{{
		Type: config.FSProviderTypeRclone, Name: "remote", Mounts: []config.FSMount{{LocalPath: mountPath, Target: "remote:bucket/prefix"}},
		Binary: filepath.Join(t.TempDir(), "absent-rclone"),
	}}
	registry, err := hashsource.NewFromConfig(fixture.settings.FSProviders, hashsource.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	recorded := store.MountCapabilities{MountPath: mountPath, Provider: "remote", Hashes: []string{string(hashsource.SHA1)}, ProbedAt: fixedNow}
	if err := fixture.store.SaveMountCapabilities(context.Background(), recorded); err != nil {
		t.Fatal(err)
	}
	built := New(Deps{Store: fixture.store, Stages: pipeline.Deps{Store: fixture.store}, Config: fixture.settings, HashSources: registry}).(*service)

	gotAlgorithms := built.dedupeOptions(context.Background()).HashAlgorithms

	if expectedAlgorithms := []hashsource.Algorithm{hashsource.SHA1}; !slices.Equal(gotAlgorithms, expectedAlgorithms) {
		t.Fatalf("gotValue %v, expectedValue %v read from the capability cache", gotAlgorithms, expectedAlgorithms)
	}
}

func TestApp_aReadOnlyClientCountsAsNoRecheck(t *testing.T) {
	repairFixture := newMaintenanceFixture(t)
	repairFixture.client.readOnly = true
	repairablePath, _, _ := repairFixture.repairLayout()

	proposals, err := repairFixture.service().RepairScan(context.Background(), "")

	repairable := repairByLink(proposals, repairablePath)
	if err != nil || repairable.Details.Actionable || repairable.Details.Reason != RepairReasonNeedsClientRecheck {
		t.Fatalf("repair: gotValue %+v %v, expectedValue non-actionable with needs_client_recheck", repairable, err)
	}
	dedupeFixture := newMaintenanceFixture(t)
	dedupeFixture.client.readOnly = true
	if planned := dedupeFixture.planOne(dedupeFixture.service()); !hasWarning(planned.Warnings, i18n.KeyWarningNoClientRecheck) {
		t.Fatalf("dedupe: gotValue %v, expectedValue the no_client_recheck warning", planned.Warnings)
	}
}

func TestApp_repairByPresumptionRefusesWhenTheCoveringTorrentsCannotBeListed(t *testing.T) {
	fixture := newMaintenanceFixture(t)
	repairablePath, _, _ := fixture.repairLayout()
	service := fixture.service()
	ctx := context.Background()
	proposals, err := service.RepairScan(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	repairable := repairByLink(proposals, repairablePath)
	if err := service.Accept(ctx, repairable.ID); err != nil {
		t.Fatal(err)
	}
	fixture.client.listingErr = errors.New("listing too large")
	before, _ := os.Readlink(repairablePath)

	_, err = service.RepairAccept(ctx, repairable.ID)

	after, _ := os.Readlink(repairablePath)
	if !errors.Is(err, ErrRecheckUnavailable) || after != before || len(fixture.client.recheckedPaths) != 0 || len(fixture.client.listedPaths) != 1 {
		t.Fatalf("gotValue %v link %q→%q rechecks %v, expectedValue a refusal before the rename", err, before, after, fixture.client.recheckedPaths)
	}
}

func TestApp_dedupeNeverRelinksAnIsolatedCopy(t *testing.T) {
	for _, kind := range []string{linker.Copy.String(), linker.Reflink.String()} {
		t.Run(kind, func(t *testing.T) {
			fixture := newMaintenanceFixture(t)
			link := store.Link{Kind: kind, LinkPath: fixture.copyPath, TargetPath: fixture.moviePath, State: store.LinkOK, CreatedAt: fixedNow, VerifiedAt: fixedNow}
			if err := fixture.store.RecordLink(context.Background(), link); err != nil {
				t.Fatal(err)
			}
			service := fixture.service()

			planned := fixture.planOne(service)

			if planned.Details.Actionable || planned.Details.Reason != DedupeReasonIsolatedCopy {
				t.Fatalf("gotValue %+v, expectedValue the isolated copy listed but not actionable", planned.Details)
			}
			if err := service.Accept(context.Background(), planned.ID); !errors.Is(err, ErrNotActionable) {
				t.Fatalf("gotValue %v, expectedValue ErrNotActionable", err)
			}
		})
	}
}

func hasWarning(warnings []Warning, key i18n.Key) bool {
	return slices.ContainsFunc(warnings, func(warning Warning) bool { return warning.Code == string(key) })
}

func hasStoredWarning(warnings []i18n.Message, key i18n.Key) bool {
	return slices.ContainsFunc(warnings, func(warning i18n.Message) bool { return warning.Key == key })
}
