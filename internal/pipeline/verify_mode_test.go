package pipeline

import (
	"context"
	"errors"
	"testing"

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
