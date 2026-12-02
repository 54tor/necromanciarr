package pipeline

import (
	"context"
	"errors"
	"fmt"

	"necromanciarr/internal/store"
	"necromanciarr/internal/torrentcheck"
)

// VerifyMode dit comment Verify accepte un candidat : full hache chaque pièce, fast ne compare que les tailles.
type VerifyMode string

const (
	VerifyModeFull VerifyMode = "full"
	VerifyModeFast VerifyMode = "fast"
)

// ReasonFastVerified compte un candidat accepté sur ses seules tailles, sans aucune pièce hachée.
const ReasonFastVerified = "fast_verified"

// ErrUnknownVerifyMode signale un mode de vérification autre que full ou fast.
var ErrUnknownVerifyMode = errors.New("pipeline: unknown verify mode")

// ParseVerifyMode n'accepte que full et fast, en minuscules ; la chaîne vide est refusée.
func ParseVerifyMode(raw string) (VerifyMode, error) {
	mode := VerifyMode(raw)
	if mode != VerifyModeFull && mode != VerifyModeFast {
		return "", fmt.Errorf("%w: %q", ErrUnknownVerifyMode, raw)
	}
	return mode, nil
}

type verifyModeKey struct{}

// WithVerifyMode impose le mode de vérification à cette exécution, au-dessus de Deps.VerifyMode.
func WithVerifyMode(ctx context.Context, mode VerifyMode) context.Context {
	return context.WithValue(ctx, verifyModeKey{}, mode)
}

// VerifyModeOverride rend le mode imposé par WithVerifyMode, et false si le contexte n'en porte pas.
func VerifyModeOverride(ctx context.Context) (VerifyMode, bool) {
	mode, isSet := ctx.Value(verifyModeKey{}).(VerifyMode)
	return mode, isSet && mode != ""
}

// verifyMode est le mode du contexte s'il est posé, sinon Deps.VerifyMode, sinon full.
func (deps Deps) verifyMode(ctx context.Context) VerifyMode {
	if mode, isSet := VerifyModeOverride(ctx); isSet {
		return mode
	}
	if deps.VerifyMode != "" {
		return deps.VerifyMode
	}
	return VerifyModeFull
}

func (run candidateRun) isFast() bool { return run.mode == VerifyModeFast }

// storeMode traduit le mode de l'exécution en mode enregistré avec la vérification.
func (run candidateRun) storeMode() store.VerificationMode {
	if run.isFast() {
		return store.VerificationModeFast
	}
	return store.VerificationModeFull
}

// presenceCover est la couverture du mode fast : aucune lecture, aucun avancement enregistré.
func presenceCover(torrent *torrentcheck.Torrent, source compositeSource) (torrentcheck.Report, bool, error) {
	return torrentcheck.PresenceReport(torrent, source), true, nil
}
