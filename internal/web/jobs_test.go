package web

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"necromanciarr/internal/app"
	"necromanciarr/internal/i18n"
	"necromanciarr/internal/pipeline"
	"necromanciarr/internal/progress"
)

func decodeJob(t *testing.T, body string) Job {
	t.Helper()
	var job Job
	if err := json.Unmarshal([]byte(body), &job); err != nil {
		t.Fatalf("job body is not JSON: %q", body)
	}
	return job
}

func startJob(t *testing.T, handler http.Handler, target, body string) Job {
	t.Helper()
	response := serve(handler, apiRequest(http.MethodPost, target, body))
	if response.Code != http.StatusAccepted {
		t.Fatalf("%s: gotValue %d %q, expectedValue 202", target, response.Code, readBody(t, response))
	}
	return decodeJob(t, readBody(t, response))
}

// waitJob interroge /api/jobs/{id} jusqu'à la fin du job.
func waitJob(t *testing.T, handler http.Handler, jobID int64) Job {
	t.Helper()
	for range pollAttempts {
		job := decodeJob(t, readBody(t, serve(handler, apiRequest(http.MethodGet, "/api/jobs/"+strconv.FormatInt(jobID, 10), ""))))
		if job.State != JobRunning {
			return job
		}
		time.Sleep(pollInterval)
	}
	t.Fatalf("job %d still running", jobID)
	return Job{}
}

func TestJobs_oneAtATimeAndBounded(t *testing.T) {
	fake := &fakeService{stageGate: make(chan struct{})}
	handler := newTestHandler(t, fake, loopbackSettings())

	running := startJob(t, handler, "/api/stages/scan/run", `{}`)
	if running.State != JobRunning || running.Action != "run" || running.StartedAt.IsZero() {
		t.Fatalf("gotValue %+v, expectedValue a running job of the run action", running)
	}
	second := serve(handler, apiRequest(http.MethodPost, "/api/dedupe/plan", `{}`))
	expectError(t, "second job", readBody(t, second), second.Code, http.StatusConflict, app.ErrorCodeStageRunning)
	close(fake.stageGate)
	done := waitJob(t, handler, running.ID)
	if done.State != JobDone || done.FinishedAt == nil || done.Result == nil {
		t.Fatalf("gotValue %+v, expectedValue a done job with its result", done)
	}

	for range maxJobHistory + 5 {
		quick := startJob(t, handler, "/api/dedupe/plan", `{}`)
		waitJob(t, handler, quick.ID)
	}
	var history []Job
	if err := json.Unmarshal([]byte(readBody(t, serve(handler, apiRequest(http.MethodGet, "/api/jobs", "")))), &history); err != nil {
		t.Fatal(err)
	}
	if len(history) != maxJobHistory || history[0].ID <= history[len(history)-1].ID {
		t.Fatalf("gotValue %d jobs (first %d), expectedValue %d jobs newest first", len(history), history[0].ID, maxJobHistory)
	}
	evicted := serve(handler, apiRequest(http.MethodGet, "/api/jobs/"+strconv.FormatInt(running.ID, 10), ""))
	expectError(t, "evicted job", readBody(t, evicted), evicted.Code, http.StatusNotFound, app.ErrorCodeNotFound)
}

func TestJobs_failedJobCarriesTheStableErrorCode(t *testing.T) {
	fake := &fakeService{errors: map[string]error{"RunStage": pipeline.ErrStageRunning}}
	handler := newTestHandler(t, fake, loopbackSettings())

	failed := waitJob(t, handler, startJob(t, handler, "/api/stages/verify/run", `{}`).ID)

	if failed.State != JobFailed || failed.Error == nil || failed.Error.Code != app.ErrorCodeStageRunning || failed.Result != nil {
		t.Fatalf("gotValue %+v, expectedValue a failed job with the stage_running code", failed)
	}
}

func TestServerShutdownStillFailsTheJobInsteadOfCancelling(t *testing.T) {
	fake := &fakeService{stageGate: make(chan struct{})}
	serverContext, cancel := context.WithCancel(context.Background())
	handler := NewHandlerWithAssets(serverContext, fake, &fakeHealth{}, loopbackSettings(), builtAssets())
	running := startJob(t, handler, "/api/stages/link/run", `{}`)

	cancel()
	handler.Wait()

	stopped := decodeJob(t, readBody(t, serve(handler, apiRequest(http.MethodGet, "/api/jobs/"+strconv.FormatInt(running.ID, 10), ""))))
	if stopped.State != JobFailed {
		t.Fatalf("gotValue %+v, expectedValue the job cancelled by the server context", stopped)
	}
}

func TestJobs_maintenanceRoutesPassTheirOptions(t *testing.T) {
	fake := &fakeService{}
	handler := newTestHandler(t, fake, loopbackSettings())
	calls := []struct{ target, body, expectedCall string }{
		{"/api/dedupe/7/apply", `{"dry_run": true}`, "DedupeAccept 7 [2]"},
		{"/api/repair/scan", `{"directory": "/home/u/links"}`, "RepairScan /home/u/links"},
		{"/api/repair/9/apply", `{"accept_pending": true}`, "RepairAccept 9 [3]"},
	}
	for _, call := range calls {
		job := waitJob(t, handler, startJob(t, handler, call.target, call.body).ID)
		if job.State != JobDone || !fake.called(call.expectedCall) {
			t.Fatalf("%s: gotValue %+v, calls %v, expectedValue %q", call.target, job, fake.calls, call.expectedCall)
		}
	}
}

func TestJobs_refusedOnceTheServerStops(t *testing.T) {
	fake := &fakeService{}
	serverContext, cancel := context.WithCancel(context.Background())
	handler := NewHandlerWithAssets(serverContext, fake, &fakeHealth{}, loopbackSettings(), builtAssets())
	cancel()

	afterCancel := serve(handler, apiRequest(http.MethodPost, "/api/stages/scan/run", `{}`))

	expectError(t, "after cancel", readBody(t, afterCancel), afterCancel.Code, http.StatusServiceUnavailable, errorCodeShuttingDown)
	stillOpen := NewHandlerWithAssets(context.Background(), fake, &fakeHealth{}, loopbackSettings(), builtAssets())
	stillOpen.Wait()
	afterWait := serve(stillOpen, apiRequest(http.MethodPost, "/api/stages/scan/run", `{}`))
	expectError(t, "after wait", readBody(t, afterWait), afterWait.Code, http.StatusServiceUnavailable, errorCodeShuttingDown)
	handler.Wait()
	if fake.called("RunStage") {
		t.Fatal("gotValue a RunStage call, expectedValue none once stopping")
	}
}

func TestJobs_aPanickingJobFailsWithAnInternalErrorAndTheServerStaysUp(t *testing.T) {
	const providerToken = "fake-provider-token-value"
	fake := &fakeService{panicValue: "boom near " + providerToken}
	settings := loopbackSettings()
	settings.LibraryProviderToken = providerToken
	handler := newTestHandler(t, fake, settings)
	logged := captureLog(handler)

	failed := waitJob(t, handler, startJob(t, handler, "/api/stages/scan/run", `{}`).ID)

	if failed.State != JobFailed || failed.Error == nil || failed.Error.Message != fake.Translator().Text(i18n.KeyErrorInternal, nil) {
		t.Fatalf("gotValue %+v, expectedValue a failed job with an internal error", failed)
	}
	if strings.Contains(logged.String(), providerToken) || !strings.Contains(logged.String(), "code=job_panicked") {
		t.Fatalf("gotValue log %q, expectedValue the panic logged without the secret", logged.String())
	}
	fake.panicValue = nil
	if next := waitJob(t, handler, startJob(t, handler, "/api/stages/scan/run", `{}`).ID); next.State != JobDone {
		t.Fatalf("gotValue %+v, expectedValue the runner still usable after a panic", next)
	}
}

func TestDrainWaitsForRunningJobWithoutCancellingIt(t *testing.T) {
	fake := &fakeService{stageGate: make(chan struct{})}
	serverContext, cancel := context.WithCancel(context.Background())
	defer cancel()
	handler := NewHandlerWithAssets(serverContext, fake, &fakeHealth{}, loopbackSettings(), builtAssets())
	running := startJob(t, handler, "/api/stages/link/run", `{}`)
	drained := make(chan struct{})

	go func() {
		handler.Drain()
		close(drained)
	}()

	select {
	case <-drained:
		t.Fatal("gotValue Drain returned, expectedValue it waits for the running job")
	case <-time.After(100 * time.Millisecond):
	}
	if serverContext.Err() != nil {
		t.Fatalf("gotValue %v, expectedValue a server context left uncancelled", serverContext.Err())
	}
	close(fake.stageGate)
	select {
	case <-drained:
	case <-time.After(5 * time.Second):
		t.Fatal("gotValue Drain blocked after the job finished, expectedValue it returns")
	}
	finished := decodeJob(t, readBody(t, serve(handler, apiRequest(http.MethodGet, "/api/jobs/"+strconv.FormatInt(running.ID, 10), ""))))
	if finished.State != JobDone {
		t.Fatalf("gotValue %+v, expectedValue a job that ran to completion", finished)
	}
}

func TestDrainRefusesNewJobs(t *testing.T) {
	fake := &fakeService{}
	handler := NewHandlerWithAssets(context.Background(), fake, &fakeHealth{}, loopbackSettings(), builtAssets())

	handler.Drain()

	afterDrain := serve(handler, apiRequest(http.MethodPost, "/api/stages/scan/run", `{}`))
	expectError(t, "after drain", readBody(t, afterDrain), afterDrain.Code, http.StatusServiceUnavailable, errorCodeShuttingDown)
	if fake.called("RunStage") {
		t.Fatal("gotValue a RunStage call, expectedValue none after Drain")
	}
}

func newTestRunner(t *testing.T) *jobRunner {
	t.Helper()
	describe := func(error) (int, ErrorBody) { return http.StatusInternalServerError, ErrorBody{} }
	logLine := func(slog.Level, string, i18n.Key, map[string]string) {}
	runner := newJobRunner(context.Background(), describe, logLine)
	t.Cleanup(runner.wait)
	return runner
}

func TestJobExposesTheLatestProgressWhileRunning(t *testing.T) {
	runner := newTestRunner(t)
	published := make(chan struct{})
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	valeurAttendue := progress.Snapshot{Done: 2, Total: 4, Current: "b"}
	_, err := runner.start("run", func(ctx context.Context) (any, error) {
		progress.Report(ctx, progress.Snapshot{Done: 1, Total: 4, Current: "a"})
		progress.Report(ctx, valeurAttendue)
		close(published)
		<-release
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	<-published

	valeurObtenue := runner.list()[0].Progress

	if valeurObtenue == nil || *valeurObtenue != valeurAttendue {
		t.Fatalf("valeurObtenue %+v, valeurAttendue %+v", valeurObtenue, valeurAttendue)
	}
}

func TestJobKeepsItsLastProgressWhenFinished(t *testing.T) {
	cases := []struct {
		name       string
		stageError error
		finalState JobState
	}{
		{name: "done", stageError: nil, finalState: JobDone},
		{name: "failed", stageError: errors.New("boom"), finalState: JobFailed},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			runner := newTestRunner(t)
			valeurAttendue := progress.Snapshot{Done: 3, Total: 3, Processed: 3}
			started, err := runner.start("run", func(ctx context.Context) (any, error) {
				progress.Report(ctx, valeurAttendue)
				return nil, testCase.stageError
			})
			if err != nil {
				t.Fatal(err)
			}
			runner.group.Wait()

			job, _ := runner.get(started.ID)

			if job.State != testCase.finalState || job.Progress == nil || *job.Progress != valeurAttendue {
				t.Fatalf("valeurObtenue %+v %+v, valeurAttendue %s with %+v", job.State, job.Progress, testCase.finalState, valeurAttendue)
			}
		})
	}
}

func TestJobProgressReadsAreRaceFree(t *testing.T) {
	runner := newTestRunner(t)
	const publications = 500
	started, err := runner.start("run", func(ctx context.Context) (any, error) {
		for done := range publications {
			progress.Report(ctx, progress.Snapshot{Done: done, Total: publications})
		}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for range publications {
		listed := runner.list()
		if listed[0].Progress != nil {
			listed[0].Progress.Done = -1
		}
		fetched, _ := runner.get(started.ID)
		if fetched.Progress != nil && fetched.Progress.Done == -1 {
			t.Fatal("valeurObtenue a snapshot shared with a reader, valeurAttendue a copy")
		}
	}
}

func cancelJobRequest(handler http.Handler, jobID int64) (int, string) {
	response := serve(handler, apiRequest(http.MethodPost, "/api/jobs/"+strconv.FormatInt(jobID, 10)+"/cancel", ""))
	return response.Code, response.Body.String()
}

func TestCancelJobEndsTheRunningJobAsCancelled(t *testing.T) {
	fake := &fakeService{stageGate: make(chan struct{})}
	handler := newTestHandler(t, fake, loopbackSettings())
	running := startJob(t, handler, "/api/stages/match/run", `{}`)

	gotStatus, body := cancelJobRequest(handler, running.ID)
	if gotStatus != http.StatusOK || decodeJob(t, body).ID != running.ID {
		t.Fatalf("gotValue %d %q, expectedValue 200 with the cancelled job", gotStatus, body)
	}

	valeurObtenue := waitJob(t, handler, running.ID)
	valeurAttendue := JobCancelled
	if valeurObtenue.State != valeurAttendue || valeurObtenue.Error != nil || valeurObtenue.FinishedAt == nil {
		t.Fatalf("gotValue %+v, expectedValue a finished %q job without error", valeurObtenue, valeurAttendue)
	}
}

func TestCancelJobWritesNoFailureLog(t *testing.T) {
	var loggedCodes []string
	describe := func(error) (int, ErrorBody) { return http.StatusInternalServerError, ErrorBody{} }
	logLine := func(_ slog.Level, code string, _ i18n.Key, _ map[string]string) {
		loggedCodes = append(loggedCodes, code)
	}
	runner := newJobRunner(context.Background(), describe, logLine)
	started := make(chan struct{})
	job, err := runner.start("match", func(ctx context.Context) (any, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	<-started

	if _, err := runner.cancel(job.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	runner.wait()

	if len(loggedCodes) != 0 {
		t.Fatalf("gotValue log codes %v, expectedValue none for a cancelled job", loggedCodes)
	}
}

func TestCancelJobRefusesAFinishedJob(t *testing.T) {
	handler := newTestHandler(t, &fakeService{}, loopbackSettings())
	finished := waitJob(t, handler, startJob(t, handler, "/api/dedupe/plan", `{}`).ID)

	gotStatus, body := cancelJobRequest(handler, finished.ID)

	expectError(t, "finished job", body, gotStatus, http.StatusConflict, errorCodeJobNotRunning)
}

func TestCancelJobRefusesAnUnknownJob(t *testing.T) {
	handler := newTestHandler(t, &fakeService{}, loopbackSettings())

	gotStatus, body := cancelJobRequest(handler, 999)

	expectError(t, "unknown job", body, gotStatus, http.StatusNotFound, errorCodeNotFound)
}
