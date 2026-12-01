package web

import (
	"net/http"
	"testing"
)

func runStageFreshSearchSeen(t *testing.T, target string) bool {
	t.Helper()
	fake := &fakeService{}
	handler := newTestHandler(t, fake, loopbackSettings())
	job := startJob(t, handler, target, `{}`)
	waitJob(t, handler, job.ID)
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	if len(fake.freshSearchSeen) != 1 {
		t.Fatalf("%s: valeurObtenue %d RunStage calls, valeurAttendue 1", target, len(fake.freshSearchSeen))
	}
	return fake.freshSearchSeen[0]
}

func TestRunStageMatchWithRefreshPassesTheFreshFlag(t *testing.T) {
	for _, value := range []string{"1", "true"} {
		if valeurObtenue := runStageFreshSearchSeen(t, "/api/stages/match/run?refresh="+value); !valeurObtenue {
			t.Fatalf("refresh=%s: valeurObtenue %v, valeurAttendue true", value, valeurObtenue)
		}
	}
}

func TestRunStageWithoutRefreshKeepsTheCacheFlagOff(t *testing.T) {
	for _, target := range []string{"/api/stages/match/run", "/api/stages/match/run?refresh=0", "/api/stages/match/run?refresh=false", "/api/stages/scan/run?refresh=0"} {
		if valeurObtenue := runStageFreshSearchSeen(t, target); valeurObtenue {
			t.Fatalf("%s: valeurObtenue %v, valeurAttendue false", target, valeurObtenue)
		}
	}
}

func TestRunStageRefreshOnAnotherStageIsRefused(t *testing.T) {
	fake := &fakeService{}
	handler := newTestHandler(t, fake, loopbackSettings())

	response := serve(handler, apiRequest(http.MethodPost, "/api/stages/scan/run?refresh=1", `{}`))

	expectError(t, "refresh on scan", readBody(t, response), response.Code, http.StatusBadRequest, errorCodeUsage)
	handler.Wait()
	if fake.called("RunStage") {
		t.Fatal("valeurObtenue a RunStage call, valeurAttendue none")
	}
}

func TestRunStageRefreshWithAnUnreadableValueIsRefusedAndLeavesTheRunnerFree(t *testing.T) {
	fake := &fakeService{}
	handler := newTestHandler(t, fake, loopbackSettings())
	for _, query := range []string{"refresh=yes", "refresh=", "refresh=1&refresh=1", "refresh=TRUE", "refresh"} {
		response := serve(handler, apiRequest(http.MethodPost, "/api/stages/match/run?"+query, `{}`))
		expectError(t, query, readBody(t, response), response.Code, http.StatusBadRequest, errorCodeUsage)
	}
	handler.Wait()
	if fake.called("RunStage") {
		t.Fatal("valeurObtenue a RunStage call, valeurAttendue none")
	}
	if valeurObtenue := runStageFreshSearchSeen(t, "/api/stages/match/run?refresh=1"); !valeurObtenue {
		t.Fatal("valeurObtenue false, valeurAttendue the valid request to start after the refusals")
	}
}

func TestRunStageUnknownQueryParameterIsRefusedBeforeAnyJob(t *testing.T) {
	for _, target := range []string{"/api/stages/match/run?refesh=1", "/api/stages/scan/run?x=1", "/api/stages/match/run?refresh=1&x=1"} {
		fake := &fakeService{}
		handler := newTestHandler(t, fake, loopbackSettings())
		response := serve(handler, apiRequest(http.MethodPost, target, `{}`))
		expectError(t, target, readBody(t, response), response.Code, http.StatusBadRequest, errorCodeUsage)
		handler.Wait()
		if fake.called("RunStage") {
			t.Fatalf("%s: valeurObtenue a RunStage call, valeurAttendue none", target)
		}
	}
}
