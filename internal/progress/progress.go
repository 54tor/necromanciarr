// Package progress porte, dans le contexte d'une étape, le rapporteur qui publie sa progression en direct.
package progress

import "context"

// Snapshot est l'état d'avancement d'une étape : Total vaut 0 tant qu'il est inconnu.
type Snapshot struct {
	Done      int    `json:"done"`
	Total     int    `json:"total"`
	Processed int    `json:"processed"`
	Skipped   int    `json:"skipped"`
	Failed    int    `json:"failed"`
	Current   string `json:"current"`
}

// Reporter reçoit chaque snapshot publié ; il doit rendre la main vite.
type Reporter func(Snapshot)

type reporterKey struct{}

// WithReporter rend un contexte dérivé qui porte reporter.
func WithReporter(ctx context.Context, reporter Reporter) context.Context {
	return context.WithValue(ctx, reporterKey{}, reporter)
}

// Report publie snapshot au rapporteur du contexte ; sans rapporteur (CLI, tests), il ne fait rien.
func Report(ctx context.Context, snapshot Snapshot) {
	reporter, found := ctx.Value(reporterKey{}).(Reporter)
	if found && reporter != nil {
		reporter(snapshot)
	}
}
