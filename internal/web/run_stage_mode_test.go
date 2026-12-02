package web

import (
	"net/http"
	"slices"
	"testing"
)

func runStageVerifyModeSeen(t *testing.T, target string) []string {
	t.Helper()
	fake := &fakeService{}
	handler := newTestHandler(t, fake, loopbackSettings())
	job := startJob(t, handler, target, `{}`)
	waitJob(t, handler, job.ID)
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return slices.Clone(fake.verifyModeSeen)
}

func TestRunStage_verifyModeQueryReachesTheStage(t *testing.T) {
	for _, mode := range []string{"full", "fast"} {
		valeurObtenue := runStageVerifyModeSeen(t, "/api/stages/verify/run?mode="+mode)
		if valeurAttendue := []string{mode}; !slices.Equal(valeurObtenue, valeurAttendue) {
			t.Fatalf("mode=%s: valeurObtenue %v, valeurAttendue %v", mode, valeurObtenue, valeurAttendue)
		}
	}
}

func TestRunStage_verifyWithoutModeUsesSetting(t *testing.T) {
	valeurObtenue := runStageVerifyModeSeen(t, "/api/stages/verify/run")
	if valeurAttendue := []string{""}; !slices.Equal(valeurObtenue, valeurAttendue) {
		t.Fatalf("valeurObtenue %v, valeurAttendue %v (aucun mode posé)", valeurObtenue, valeurAttendue)
	}
}

func TestRunStage_modeOnOtherStageIsUsageError(t *testing.T) {
	for _, target := range []string{"/api/stages/scan/run?mode=fast", "/api/stages/match/run?mode=full"} {
		fake := &fakeService{}
		handler := newTestHandler(t, fake, loopbackSettings())
		response := serve(handler, apiRequest(http.MethodPost, target, `{}`))
		expectError(t, target, readBody(t, response), response.Code, http.StatusBadRequest, errorCodeUsage)
		if fake.called("RunStage") {
			t.Fatalf("%s: valeurObtenue a RunStage call, valeurAttendue none", target)
		}
	}
}

func TestRunStage_unknownModeIsUsageError(t *testing.T) {
	for _, query := range []string{"mode=sampled", "mode=", "mode=FAST", "mode=fast&mode=full", "mode"} {
		fake := &fakeService{}
		handler := newTestHandler(t, fake, loopbackSettings())
		response := serve(handler, apiRequest(http.MethodPost, "/api/stages/verify/run?"+query, `{}`))
		expectError(t, query, readBody(t, response), response.Code, http.StatusBadRequest, errorCodeUsage)
		if fake.called("RunStage") {
			t.Fatalf("%s: valeurObtenue a RunStage call, valeurAttendue none", query)
		}
	}
}
