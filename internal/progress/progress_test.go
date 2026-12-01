package progress

import (
	"context"
	"testing"
)

func TestReportWithoutReporterDoesNothing(t *testing.T) {
	Report(context.Background(), Snapshot{Done: 1})
}

func TestReportReachesTheReporterOfTheContext(t *testing.T) {
	valeurAttendue := Snapshot{Done: 2, Total: 5, Processed: 1, Skipped: 1, Current: "a.mkv"}
	var valeurObtenue Snapshot
	ctx := WithReporter(context.Background(), func(snapshot Snapshot) { valeurObtenue = snapshot })

	Report(ctx, valeurAttendue)

	if valeurObtenue != valeurAttendue {
		t.Fatalf("valeurObtenue %+v, valeurAttendue %+v", valeurObtenue, valeurAttendue)
	}
}
