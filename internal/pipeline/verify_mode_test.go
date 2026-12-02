package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"necromanciarr/internal/crossseed"
	"necromanciarr/internal/i18n"
	"necromanciarr/internal/libraryprovider"
	"necromanciarr/internal/store"
)

func TestParseVerifyMode_acceptsOnlyFullAndFast(t *testing.T) {
	accepted := map[string]VerifyMode{"full": VerifyModeFull, "fast": VerifyModeFast}
	for raw, valeurAttendue := range accepted {
		valeurObtenue, err := ParseVerifyMode(raw)
		if err != nil || valeurObtenue != valeurAttendue {
			t.Fatalf("ParseVerifyMode(%q): valeurObtenue %q, %v ; valeurAttendue %q", raw, valeurObtenue, err, valeurAttendue)
		}
	}
	for _, raw := range []string{"", "FAST", "sampled"} {
		if _, err := ParseVerifyMode(raw); !errors.Is(err, ErrUnknownVerifyMode) {
			t.Fatalf("ParseVerifyMode(%q): valeurObtenue %v, valeurAttendue ErrUnknownVerifyMode", raw, err)
		}
	}
}

// runWithMode exécute Verify avec Deps.VerifyMode posé, sous le contexte donné.
func (fixture *verifyFixture) runWithMode(ctx context.Context, mode VerifyMode) Result {
	fixture.t.Helper()
	deps := fixture.deps()
	deps.VerifyMode = mode
	result, err := Run(ctx, StageVerify, deps)
	if err != nil {
		fixture.t.Fatalf("verify: %v (result %+v)", err, result)
	}
	return result
}

func hasWarning(proposal store.Proposal, key i18n.Key) bool {
	for _, warning := range proposal.Warnings {
		if warning.Key == key {
			return true
		}
	}
	return false
}

func TestVerify_fastModeReadsNoMediaByte(t *testing.T) {
	fixture := newVerifyFixture(t)
	candidate := fixture.addCandidate("Movie.2020", "", movieOnly())

	result := fixture.runWithMode(context.Background(), VerifyModeFast)

	verification, found := fixture.verification(candidate.ID)
	proposal := singleProposalOfKind(t, fixture.proposalsOf(candidate.ID), store.ProposalFull)
	details := decodeDetails(t, proposal)
	isExpected := found && fixture.candidate(candidate.Infohash).State == store.CandidateVerified && result.Verified == 1 &&
		result.Reasons[ReasonFastVerified] == 1 && verification.Mode == store.VerificationModeFast &&
		countBits(verification.VerifiedBitset, verification.TotalPieces) == 0 &&
		countBits(verification.CheckedBitset, verification.TotalPieces) == 0 &&
		hasWarning(proposal, i18n.KeyWarningNotHashed) && details.VerifyMode == "fast"
	if valeurObtenue := fixture.opener.total(); valeurObtenue != 0 || !isExpected {
		t.Fatalf("valeurObtenue %d bytes read, verification %+v, result %+v, proposal %+v details %+v ; "+
			"valeurAttendue 0 byte read, a fast verified candidate with a not-hashed warning", valeurObtenue, verification, result, proposal, details)
	}
}

// nfoForbiddenChain fait échouer le test à toute demande de .nfo au fournisseur.
type nfoForbiddenChain struct {
	fakeChain
	t *testing.T
}

func (chain nfoForbiddenChain) Nfos(context.Context, string, string) ([]libraryprovider.Nfo, error) {
	chain.t.Fatal("fast mode must never fetch an nfo variant")
	return nil, nil
}

func TestVerify_fastModeNeverFetchesNfoVariant(t *testing.T) {
	fixture := newVerifyFixture(t)
	fixture.chain = nfoForbiddenChain{fakeChain: fakeChain{fetcher: fixture.fetcher}, t: t}
	candidate := fixture.addCandidate("Movie.2020", "", movieWithAnnex(patternBytes(50, nfoSize)))

	fixture.runWithMode(context.Background(), VerifyModeFast)

	proposal := singleProposalOfKind(t, fixture.proposalsOf(candidate.ID), store.ProposalPartialAnnex)
	if !hasWarning(proposal, i18n.KeyWarningNotHashed) {
		t.Fatalf("valeurObtenue warnings %+v, valeurAttendue the not-hashed warning", proposal.Warnings)
	}
}

func wrongContentMovie() []torrentEntry {
	entries := movieOnly()
	entries[0].localContent = patternBytes(99, movieSize)
	return entries
}

func TestVerify_fastModeWrongContentSameSizeIsAccepted(t *testing.T) {
	fast := newVerifyFixture(t)
	fastCandidate := fast.addCandidate("Movie.2020", "", wrongContentMovie())
	fast.runWithMode(context.Background(), VerifyModeFast)

	full := newVerifyFixture(t)
	fullCandidate := full.addCandidate("Movie.2020", "", wrongContentMovie())
	fullResult := full.runWithMode(context.Background(), VerifyModeFull)

	fastState := fast.candidate(fastCandidate.Infohash).State
	fullState := full.candidate(fullCandidate.Infohash).State
	isExpected := fastState == store.CandidateVerified && fullState == store.CandidateFailed &&
		fullResult.Reasons[ReasonMediaHashFailed] == 1
	if !isExpected {
		t.Fatalf("valeurObtenue fast %s, full %s (result %+v) ; valeurAttendue verified in fast, failed/media_hash_failed in full",
			fastState, fullState, fullResult)
	}
}

func TestVerify_contextModeOverridesDeps(t *testing.T) {
	fixture := newVerifyFixture(t)
	candidate := fixture.addCandidate("Movie.2020", "", movieOnly())

	fixture.runWithMode(WithVerifyMode(context.Background(), VerifyModeFull), VerifyModeFast)

	verification, _ := fixture.verification(candidate.ID)
	if valeurObtenue := fixture.opener.total(); valeurObtenue == 0 || verification.Mode != store.VerificationModeFull {
		t.Fatalf("valeurObtenue %d bytes read, mode %q ; valeurAttendue hashed pieces in full mode", valeurObtenue, verification.Mode)
	}
}

func TestVerify_emptyDepsModeHashes(t *testing.T) {
	fixture := newVerifyFixture(t)
	candidate := fixture.addCandidate("Movie.2020", "", movieOnly())

	fixture.runWithMode(context.Background(), "")

	verification, _ := fixture.verification(candidate.ID)
	valeurAttendue := verification.TotalPieces
	valeurObtenue := countBits(verification.VerifiedBitset, verification.TotalPieces)
	if fixture.opener.total() == 0 || verification.Mode != store.VerificationModeFull || valeurObtenue != valeurAttendue {
		t.Fatalf("valeurObtenue %d verified pieces, mode %q ; valeurAttendue %d hashed pieces in full mode",
			valeurObtenue, verification.Mode, valeurAttendue)
	}
}

func pendingProposals(proposals []store.Proposal) []store.Proposal {
	var pending []store.Proposal
	for _, proposal := range proposals {
		if proposal.Decision == store.ProposalPending {
			pending = append(pending, proposal)
		}
	}
	return pending
}

func TestVerify_fullRunRehashesFastVerifiedCandidate(t *testing.T) {
	fixture := newVerifyFixture(t)
	candidate := fixture.addCandidate("Movie.2020", "", movieOnly())
	fixture.runWithMode(context.Background(), VerifyModeFast)

	result := fixture.runWithMode(context.Background(), VerifyModeFull)

	verification, _ := fixture.verification(candidate.ID)
	proposal := singleProposalOfKind(t, fixture.proposalsOf(candidate.ID), store.ProposalFull)
	details := decodeDetails(t, proposal)
	valeurAttendue := verification.TotalPieces
	valeurObtenue := countBits(verification.VerifiedBitset, verification.TotalPieces)
	isExpected := fixture.opener.total() > 0 && verification.Mode == store.VerificationModeFull && valeurObtenue == valeurAttendue &&
		!hasWarning(proposal, i18n.KeyWarningNotHashed) && details.VerifyMode == "" && result.Resumed == 0 &&
		fixture.candidate(candidate.Infohash).State == store.CandidateVerified
	if !isExpected {
		t.Fatalf("valeurObtenue %d verified pieces, verification %+v, result %+v, proposal %+v details %+v ; "+
			"valeurAttendue %d hashed pieces in full mode and a proposal without the not-hashed warning",
			valeurObtenue, verification, result, proposal, details, valeurAttendue)
	}
}

func TestVerify_fullRunFailsFastVerifiedCandidateWithWrongContent(t *testing.T) {
	fixture := newVerifyFixture(t)
	candidate := fixture.addCandidate("Movie.2020", "", wrongContentMovie())
	fixture.runWithMode(context.Background(), VerifyModeFast)
	fastState := fixture.candidate(candidate.Infohash).State

	result := fixture.runWithMode(context.Background(), VerifyModeFull)

	valeurObtenue := fixture.candidate(candidate.Infohash).State
	pending := pendingProposals(fixture.proposalsOf(candidate.ID))
	isExpected := fastState == store.CandidateVerified && valeurObtenue == store.CandidateFailed &&
		result.Reasons[ReasonMediaHashFailed] == 1 && len(pending) == 0
	if !isExpected {
		t.Fatalf("valeurObtenue fast %s then %s, result %+v, pending %+v ; "+
			"valeurAttendue verified then failed/media_hash_failed without pending proposal", fastState, valeurObtenue, result, pending)
	}
}

func TestVerify_fastRunLeavesFastVerifiedCandidatesAlone(t *testing.T) {
	fixture := newVerifyFixture(t)
	fixture.addCandidate("Movie.2020", "", movieOnly())
	fixture.runWithMode(context.Background(), VerifyModeFast)

	result := fixture.runWithMode(context.Background(), VerifyModeFast)

	if valeurObtenue := result.Processed; valeurObtenue != 0 {
		t.Fatalf("valeurObtenue %d processed (result %+v), valeurAttendue 0", valeurObtenue, result)
	}
}

func TestVerify_fullRunResumesAnInterruptedRehashOfAFastVerifiedCandidate(t *testing.T) {
	fixture := newVerifyFixture(t)
	candidate := fixture.addCandidate("Movie.2020", "", []torrentEntry{
		{path: "movie.mkv", content: patternBytes(3, 4*verifyPieceLength), localName: "movie.mkv"},
	})
	fixture.runWithMode(context.Background(), VerifyModeFast)
	interruptedCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fixture.limiter = &cancellingLimiter{cancel: cancel, letReadThrough: true}
	interruptedDeps := fixture.deps()
	interruptedDeps.VerifyMode = VerifyModeFull
	_, _ = Run(interruptedCtx, StageVerify, interruptedDeps)
	interrupted, _ := fixture.verification(candidate.ID)
	fixture.limiter = nil

	result := fixture.runWithMode(context.Background(), VerifyModeFull)

	verification, _ := fixture.verification(candidate.ID)
	proposal := singleProposalOfKind(t, fixture.proposalsOf(candidate.ID), store.ProposalFull)
	valeurAttendue := verification.TotalPieces
	valeurObtenue := countBits(verification.VerifiedBitset, verification.TotalPieces)
	isExpected := interrupted.State == store.VerificationInProgress && result.Resumed == 1 &&
		verification.State == store.VerificationComplete && verification.Mode == store.VerificationModeFull &&
		valeurObtenue == valeurAttendue && !hasWarning(proposal, i18n.KeyWarningNotHashed)
	if !isExpected {
		t.Fatalf("valeurObtenue %d verified pieces, interrupted %+v, verification %+v, result %+v, proposal %+v ; "+
			"valeurAttendue the interrupted rehash resumed and completed in full mode, without the not-hashed warning",
			valeurObtenue, interrupted, verification, result, proposal)
	}
}

// rivalMovie est un autre torrent (autre infohash) qui réclame le même movie.mkv local ; seed change son contenu.
func rivalMovie(seed byte) []torrentEntry {
	return []torrentEntry{{path: "movie.mkv", content: patternBytes(seed, movieSize), localName: "movie.mkv"}}
}

// verdictProposalsAreHashed dit si chaque proposition de verdict du candidat est sans marque du mode fast.
func verdictProposalsAreHashed(t *testing.T, proposals []store.Proposal) bool {
	t.Helper()
	for _, proposal := range proposals {
		if hasWarning(proposal, i18n.KeyWarningNotHashed) || decodeDetails(t, proposal).VerifyMode != "" {
			return false
		}
	}
	return len(proposals) > 0
}

func TestVerify_fastModeHashesCandidatesContestingTheSameFile(t *testing.T) {
	fixture := newVerifyFixture(t)
	first := fixture.addCandidate("Movie.2020", "", movieOnly())
	second := fixture.addCandidate("Movie.2020.Other", "tracker-a", rivalMovie(1))

	result := fixture.runWithMode(context.Background(), VerifyModeFast)

	firstVerification, _ := fixture.verification(first.ID)
	secondVerification, _ := fixture.verification(second.ID)
	isExpected := firstVerification.Mode == store.VerificationModeFull && secondVerification.Mode == store.VerificationModeFull &&
		verdictProposalsAreHashed(t, fixture.proposalsOf(first.ID)) && verdictProposalsAreHashed(t, fixture.proposalsOf(second.ID)) &&
		result.Reasons[ReasonContestedHashed] == 2 && result.Reasons[ReasonFastVerified] == 0
	if valeurObtenue := fixture.opener.total(); valeurObtenue == 0 || !isExpected {
		t.Fatalf("valeurObtenue %d bytes read, verifications %+v / %+v, result %+v, proposals %+v ; "+
			"valeurAttendue both contested candidates hashed in full mode, without the not-hashed warning",
			valeurObtenue, firstVerification, secondVerification, result, fixture.proposals())
	}
}

func TestVerify_fastModeFailsTheContestedCandidateWithWrongContent(t *testing.T) {
	fixture := newVerifyFixture(t)
	right := fixture.addCandidate("Movie.2020", "", movieOnly())
	wrong := fixture.addCandidate("Movie.2020.Other", "tracker-a", rivalMovie(7))

	result := fixture.runWithMode(context.Background(), VerifyModeFast)

	rightState := fixture.candidate(right.Infohash).State
	valeurObtenue := fixture.candidate(wrong.Infohash).State
	isExpected := rightState == store.CandidateVerified && valeurObtenue == store.CandidateFailed &&
		result.Reasons[ReasonMediaHashFailed] == 1
	if !isExpected {
		t.Fatalf("valeurObtenue right %s, wrong %s, result %+v ; valeurAttendue verified and failed/media_hash_failed",
			rightState, valeurObtenue, result)
	}
}

func TestVerify_fastRunHashesAFastVerifiedCandidateOnceARivalAppears(t *testing.T) {
	fixture := newVerifyFixture(t)
	first := fixture.addCandidate("Movie.2020", "", movieOnly())
	fixture.runWithMode(context.Background(), VerifyModeFast)
	readBeforeRival := fixture.opener.total()
	second := fixture.addCandidate("Movie.2020.Other", "tracker-a", rivalMovie(1))

	result := fixture.runWithMode(context.Background(), VerifyModeFast)

	firstVerification, _ := fixture.verification(first.ID)
	secondVerification, _ := fixture.verification(second.ID)
	isExpected := readBeforeRival == 0 && fixture.opener.total() > 0 && result.Reasons[ReasonContestedHashed] == 2 &&
		firstVerification.Mode == store.VerificationModeFull && secondVerification.Mode == store.VerificationModeFull &&
		verdictProposalsAreHashed(t, fixture.proposalsOf(first.ID))
	if !isExpected {
		t.Fatalf("valeurObtenue %d then %d bytes read, verifications %+v / %+v, result %+v ; "+
			"valeurAttendue no read before the rival, then both candidates hashed in full mode",
			readBeforeRival, fixture.opener.total(), firstVerification, secondVerification, result)
	}
}

func TestVerify_fastModeSameSizeLocalTwinsMakeAConflictWithoutReading(t *testing.T) {
	fixture := newVerifyFixture(t)
	candidate := fixture.addCandidate("Movie.2020", "", []torrentEntry{
		{path: "movie.mkv", content: patternBytes(1, movieSize), localName: "movie.mkv", twinLocalName: "movie-copy.mkv"},
	})

	fixture.runWithMode(context.Background(), VerifyModeFast)

	proposal := singleProposalOfKind(t, fixture.proposalsOf(candidate.ID), store.ProposalConflict)
	if valeurObtenue := fixture.opener.total(); valeurObtenue != 0 || len(decodeDetails(t, proposal).AmbiguousFiles) != 1 {
		t.Fatalf("valeurObtenue %d bytes read, proposal %+v ; valeurAttendue 0 byte read and a conflict on the twin files",
			valeurObtenue, proposal)
	}
}

func TestVerify_fullRehashSupersedesTheFastVerdictOfAnotherKind(t *testing.T) {
	fixture := newVerifyFixture(t)
	candidate := fixture.addCandidate("Movie.2020", "", movieWithAnnex([]byte("ab\r\ncd")))
	fixture.runWithMode(context.Background(), VerifyModeFast)
	fastKinds := kindsOf(pendingProposals(fixture.proposalsOf(candidate.ID)))
	fixture.fetcher.nfos[candidate.Infohash] = []libraryprovider.Nfo{{Label: "canonical", Data: []byte("ab\r\ncd")}}

	fixture.runWithMode(context.Background(), VerifyModeFull)

	pending := pendingProposals(fixture.proposalsOf(candidate.ID))
	valeurAttendue := []store.ProposalKind{store.ProposalFull}
	valeurObtenue := kindsOf(pending)
	isExpected := slices.Equal(fastKinds, []store.ProposalKind{store.ProposalPartialAnnex}) &&
		slices.Equal(valeurObtenue, valeurAttendue) && verdictProposalsAreHashed(t, pending) && pending[0].Primary
	if !isExpected {
		t.Fatalf("valeurObtenue fast %v then %v (%+v) ; valeurAttendue partial_annex then a single hashed primary %v",
			fastKinds, valeurObtenue, pending, valeurAttendue)
	}
}

func TestVerify_fullRehashClearsTheNotHashedMarkOfAnAcceptedVerdict(t *testing.T) {
	fixture := newVerifyFixture(t)
	candidate := fixture.addCandidate("Movie.2020", "", movieOnly())
	fixture.runWithMode(context.Background(), VerifyModeFast)
	accepted := singleProposalOfKind(t, fixture.proposalsOf(candidate.ID), store.ProposalFull)
	if err := fixture.store.AcceptProposals(context.Background(), []int64{accepted.ID}, fixedNow); err != nil {
		t.Fatal(err)
	}

	fixture.runWithMode(context.Background(), VerifyModeFull)

	proposal := singleProposalOfKind(t, fixture.proposalsOf(candidate.ID), store.ProposalFull)
	valeurAttendue := store.ProposalAccepted
	valeurObtenue := proposal.Decision
	if valeurObtenue != valeurAttendue || !verdictProposalsAreHashed(t, []store.Proposal{proposal}) {
		t.Fatalf("valeurObtenue %s %+v ; valeurAttendue %s without the not-hashed mark", valeurObtenue, proposal, valeurAttendue)
	}
}

func TestNativeCrossSeed_fastMemberCarriesTheNotHashedMark(t *testing.T) {
	fixture := newVerifyFixture(t)
	fixture.crossSeed = crossseed.Native
	fixture.addCandidate("Movie.2020", "tracker-a", movieOnly())
	second := fixture.addCandidate("Movie.2020", "tracker-b", movieOnly())

	fixture.runWithMode(context.Background(), VerifyModeFast)

	member := fixture.proposalOf(second.ID, store.ProposalCrossSeed)
	valeurAttendue := "fast"
	valeurObtenue := decodeDetails(t, member).VerifyMode
	if valeurObtenue != valeurAttendue || !hasWarning(member, i18n.KeyWarningNotHashed) {
		t.Fatalf("valeurObtenue verify_mode %q, warnings %+v ; valeurAttendue %q with the not-hashed warning",
			valeurObtenue, member.Warnings, valeurAttendue)
	}
}

func TestElectPrimary_hashedFullBeatsAFastFullOfEqualPercent(t *testing.T) {
	fastDetails := json.RawMessage(`{"percent":100,"verify_mode":"fast"}`)
	hashedDetails := json.RawMessage(`{"percent":100}`)
	group := proposalGroup{
		groupID: 1,
		members: []store.Candidate{{ID: 1}, {ID: 2}},
		open: map[int64][]store.Proposal{
			1: {{ID: 10, CandidateID: 1, Kind: store.ProposalFull, Decision: store.ProposalPending, Details: fastDetails}},
			2: {{ID: 20, CandidateID: 2, Kind: store.ProposalFull, Decision: store.ProposalPending, Details: hashedDetails}},
		},
	}

	valeurAttendue := int64(20)
	valeurObtenue := group.bestFull().ID
	if valeurObtenue != valeurAttendue {
		t.Fatalf("valeurObtenue %d, valeurAttendue %d (the hashed full)", valeurObtenue, valeurAttendue)
	}
}
