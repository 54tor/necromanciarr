package pipeline

import (
	"context"
	"errors"
	"slices"
	"testing"

	"necromanciarr/internal/progress"
	"necromanciarr/internal/qbit"
	"necromanciarr/internal/store"
)

func otherOnly() []torrentEntry {
	return []torrentEntry{{path: "other.mkv", content: patternBytes(7, 48), localName: "other.mkv"}}
}

func piecesLabel(candidate store.Candidate, checkedPieces, totalPieces string) string {
	return candidate.Infohash[:12] + " — pieces " + checkedPieces + "/" + totalPieces
}

func TestVerifyReportsOneSnapshotPerCandidateWithTheTotal(t *testing.T) {
	fixture := newVerifyFixture(t)
	first := fixture.addCandidate("Movie.A", "", movieOnly())
	second := fixture.addCandidate("Other.B", "", otherOnly())
	var snapshots []progress.Snapshot

	_, err := fixture.run(contextWithRecorder(&snapshots))
	if err != nil {
		t.Fatal(err)
	}

	valeurAttendue := []progress.Snapshot{
		{Done: 0, Total: 2, Current: first.Infohash[:12]},
		{Done: 0, Total: 2, Current: piecesLabel(first, "1", "3")},
		{Done: 0, Total: 2, Current: piecesLabel(first, "2", "3")},
		{Done: 0, Total: 2, Current: piecesLabel(first, "3", "3")},
		{Done: 1, Total: 2, Processed: 1, Current: second.Infohash[:12]},
		{Done: 1, Total: 2, Processed: 1, Current: piecesLabel(second, "1", "3")},
		{Done: 1, Total: 2, Processed: 1, Current: piecesLabel(second, "2", "3")},
		{Done: 1, Total: 2, Processed: 1, Current: piecesLabel(second, "3", "3")},
		{Done: 2, Total: 2, Processed: 2},
	}
	if !slices.Equal(snapshots, valeurAttendue) {
		t.Fatalf("valeurObtenue %+v, valeurAttendue %+v", snapshots, valeurAttendue)
	}
}

func TestVerifyStopsPromptlyWhenCancelledEvenWithAReporter(t *testing.T) {
	fixture := newVerifyFixture(t)
	first := fixture.addCandidate("Movie.A", "", movieOnly())
	second := fixture.addCandidate("Other.B", "", otherOnly())
	var snapshots []progress.Snapshot
	ctx, cancel := context.WithCancel(contextWithRecorder(&snapshots))
	defer cancel()
	limiter := &cancellingLimiter{cancel: cancel}
	fixture.limiter = limiter

	_, err := fixture.run(ctx)

	if !errors.Is(err, context.Canceled) || limiter.calls != 1 {
		t.Fatalf("valeurObtenue %v after %d limiter calls, valeurAttendue context.Canceled after 1", err, limiter.calls)
	}
	if valeurObtenue := fixture.candidate(second.Infohash).State; valeurObtenue != store.CandidateMatched {
		t.Fatalf("valeurObtenue second state %s, valeurAttendue matched", valeurObtenue)
	}
	valeurAttendue := []progress.Snapshot{{Done: 0, Total: 2, Current: first.Infohash[:12]}}
	if !slices.Equal(snapshots, valeurAttendue) {
		t.Fatalf("valeurObtenue %+v, valeurAttendue %+v", snapshots, valeurAttendue)
	}
}

// acceptedPair vérifie deux candidats indépendants et accepte leurs propositions complètes.
func acceptedPair(fixture *applyFixture) (store.Candidate, store.Candidate) {
	fixture.t.Helper()
	first := fixture.addCandidate("Movie.A", "", movieOnly())
	second := fixture.addCandidate("Other.B", "", otherOnly())
	fixture.mustRun()
	fixture.accept(fixture.proposalOf(first.ID, store.ProposalFull).ID)
	fixture.accept(fixture.proposalOf(second.ID, store.ProposalFull).ID)
	return first, second
}

func TestLinkReportsOneSnapshotPerProposal(t *testing.T) {
	fixture := newApplyFixture(t)
	first, second := acceptedPair(fixture)
	var snapshots []progress.Snapshot

	_, err := Run(contextWithRecorder(&snapshots), StageLink, fixture.applyDeps())
	if err != nil {
		t.Fatal(err)
	}

	valeurAttendue := []progress.Snapshot{
		{Done: 0, Total: 2, Current: first.Infohash[:12]},
		{Done: 1, Total: 2, Processed: 1, Current: second.Infohash[:12]},
		{Done: 2, Total: 2, Processed: 2},
	}
	if !slices.Equal(snapshots, valeurAttendue) {
		t.Fatalf("valeurObtenue %+v, valeurAttendue %+v", snapshots, valeurAttendue)
	}
}

func TestSeedReportsEachProposalAndItsRecheck(t *testing.T) {
	fixture := newApplyFixture(t)
	first, second := acceptedPair(fixture)
	fixture.mustRunStage(StageLink)
	fixture.client.guardResults[first.Infohash] = qbit.RecheckResult{Progress: 1, Complete: true}
	fixture.client.guardResults[second.Infohash] = qbit.RecheckResult{Progress: 1, Complete: true}
	var snapshots []progress.Snapshot

	_, err := Run(contextWithRecorder(&snapshots), StageSeed, fixture.applyDeps())
	if err != nil {
		t.Fatal(err)
	}

	valeurAttendue := []progress.Snapshot{
		{Done: 0, Total: 2, Current: first.Infohash[:12]},
		{Done: 0, Total: 2, Current: first.Infohash[:12] + " — recheck"},
		{Done: 1, Total: 2, Processed: 1, Current: second.Infohash[:12]},
		{Done: 1, Total: 2, Processed: 1, Current: second.Infohash[:12] + " — recheck"},
		{Done: 2, Total: 2, Processed: 2},
	}
	if !slices.Equal(snapshots, valeurAttendue) {
		t.Fatalf("valeurObtenue %+v, valeurAttendue %+v", snapshots, valeurAttendue)
	}
}
