package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"necromanciarr/internal/app"
	"necromanciarr/internal/config"
	"necromanciarr/internal/pipeline"
)

const (
	reloadTestToken     = "reload-test-token-reload-test-token"
	reloadTestListen    = "127.0.0.1:8787"
	openingWaitTimeout  = 10 * time.Second
	noOpeningQuietDelay = 300 * time.Millisecond
)

// serviceOpening est un appel à openService, avec les Deps que ses options auraient posées.
type serviceOpening struct {
	settings config.Config
	deps     app.Deps
	service  app.Service
}

// reloadHarness remplace openService par un faux qui échoue aux ouvertures listées dans failures (numérotées dès 1).
type reloadHarness struct {
	openings     chan serviceOpening
	addresses    chan string
	service      app.Service
	failures     map[int]error
	openingCount atomic.Int32
	// beforeOpening, s'il est posé, s'exécute avant chaque ouverture ; une ouverture sous un contexte annulé échoue.
	beforeOpening func(openingNumber int)
}

func useReloadHarness(t *testing.T, service app.Service, failures map[int]error) *reloadHarness {
	t.Helper()
	harness := &reloadHarness{openings: make(chan serviceOpening, 8), addresses: useLoopbackListen(t), service: service, failures: failures}
	previousService := openService
	openService = func(ctx context.Context, settings config.Config, _ app.StoredConfigLoader, options ...app.Option) (app.Service, io.Closer, error) {
		openingNumber := int(harness.openingCount.Add(1))
		if harness.beforeOpening != nil {
			harness.beforeOpening(openingNumber)
		}
		harness.openings <- serviceOpening{settings: settings, deps: depsFrom(options), service: service}
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if failure := harness.failures[openingNumber]; failure != nil {
			return nil, nil, failure
		}
		return service, &pingCloser{}, nil
	}
	t.Cleanup(func() { openService = previousService })
	return harness
}

// useRealOpenings garde le vrai Service et signale chaque ouverture.
func useRealOpenings(t *testing.T) (chan serviceOpening, chan string) {
	t.Helper()
	openings := make(chan serviceOpening, 8)
	previousService := openService
	openService = func(ctx context.Context, settings config.Config, loadStored app.StoredConfigLoader, options ...app.Option) (app.Service, io.Closer, error) {
		service, closer, err := app.NewFromConfig(ctx, settings, loadStored, options...)
		openings <- serviceOpening{settings: settings, deps: depsFrom(options), service: service}
		return service, closer, err
	}
	t.Cleanup(func() { openService = previousService })
	return openings, useLoopbackListen(t)
}

func depsFrom(options []app.Option) app.Deps {
	var deps app.Deps
	for _, option := range options {
		option(&deps)
	}
	return deps
}

func useLoopbackListen(t *testing.T) chan string {
	t.Helper()
	addresses := make(chan string, 8)
	previousListen := listen
	listen = func(string) (net.Listener, error) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err == nil {
			addresses <- listener.Addr().String()
		}
		return listener, err
	}
	t.Cleanup(func() { listen = previousListen })
	return addresses
}

// mutableEnvironment tient lieu d'environnement, modifiable pendant que serve tourne.
type mutableEnvironment struct {
	mutex     sync.Mutex
	variables map[string]string
}

func useMutableEnvironment(t *testing.T, variables map[string]string) *mutableEnvironment {
	t.Helper()
	environment := &mutableEnvironment{variables: variables}
	previousLookup := lookupEnv
	lookupEnv = func(name string) (string, bool) {
		environment.mutex.Lock()
		defer environment.mutex.Unlock()
		value, found := environment.variables[name]
		return value, found
	}
	t.Cleanup(func() { lookupEnv = previousLookup })
	return environment
}

func (environment *mutableEnvironment) set(name, value string) {
	environment.mutex.Lock()
	defer environment.mutex.Unlock()
	environment.variables[name] = value
}

// blockingJobService fait durer chaque RunStage jusqu'à release (ou l'annulation de son contexte).
type blockingJobService struct {
	*fakeService
	started             chan struct{}
	release             chan struct{}
	finished            chan struct{}
	jobContextCancelled atomic.Bool
}

func newBlockingJobService() *blockingJobService {
	return &blockingJobService{fakeService: &fakeService{}, started: make(chan struct{}, 1), release: make(chan struct{}), finished: make(chan struct{}, 1)}
}

func (service *blockingJobService) RunStage(ctx context.Context, stage pipeline.Stage) (pipeline.Result, error) {
	service.started <- struct{}{}
	select {
	case <-service.release:
	case <-ctx.Done():
	}
	service.jobContextCancelled.Store(ctx.Err() != nil)
	service.finished <- struct{}{}
	return pipeline.Result{Stage: stage}, nil
}

func receiveOpening(t *testing.T, openings chan serviceOpening) serviceOpening {
	t.Helper()
	select {
	case opening := <-openings:
		return opening
	case <-time.After(openingWaitTimeout):
		t.Fatal("valeurObtenue no service opening, valeurAttendue one")
		return serviceOpening{}
	}
}

func expectNoOpening(t *testing.T, openings chan serviceOpening, reason string) {
	t.Helper()
	select {
	case opening := <-openings:
		t.Fatalf("valeurObtenue an opening with %+v, valeurAttendue none: %s", opening.settings.LinkCategory, reason)
	case <-time.After(noOpeningQuietDelay):
	}
}

func receiveSignal(t *testing.T, signals chan struct{}, what string) {
	t.Helper()
	select {
	case <-signals:
	case <-time.After(openingWaitTimeout):
		t.Fatalf("valeurObtenue nothing, valeurAttendue %s", what)
	}
}

func postRunStage(t *testing.T, address string) int {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, "http://"+address+"/api/stages/scan/run", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	request.Host = reloadTestListen
	request.Header.Set("Authorization", "Bearer "+reloadTestToken)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	return response.StatusCode
}

func reloadEnvironment(category string) map[string]string {
	return map[string]string{"NECROMANCIARR_AUTH_TOKEN": reloadTestToken, "NECROMANCIARR_SEED_CATEGORY": category}
}

func TestServeReloadsConfigurationOnRequest(t *testing.T) {
	useMutableEnvironment(t, reloadEnvironment(""))
	openings, addresses := useRealOpenings(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	outcome := startServe(ctx, []string{"--config-dir", t.TempDir(), "--language", "en"})
	first := receiveOpening(t, openings)
	<-addresses

	if err := first.service.SetSetting(ctx, "linkCategory", json.RawMessage(`"reloaded"`)); err != nil {
		t.Fatal(err)
	}
	second := receiveOpening(t, openings)
	probe(t, <-addresses)
	cancel()
	result := waitOutcome(t, outcome)

	valeurAttendue, valeurObtenue := "reloaded", second.settings.LinkCategory
	if valeurObtenue != valeurAttendue || second.deps.RequestReload == nil || second.deps.ReloadError != "" {
		t.Fatalf("valeurObtenue %q (hook %v, error %q), valeurAttendue %q with the hook and no error", valeurObtenue, second.deps.RequestReload != nil, second.deps.ReloadError, valeurAttendue)
	}
	if result.exitCode != successExitCode || !strings.Contains(result.stdout, "code=server_reloading") || strings.Count(result.stdout, "code=server_listening") != 2 {
		t.Fatalf("valeurObtenue %+v, valeurAttendue exit 0, one reloading line and two listening lines", result)
	}
}

func TestServeReloadSkippedForARefusedWrite(t *testing.T) {
	useMutableEnvironment(t, reloadEnvironment(""))
	openings, _ := useRealOpenings(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	outcome := startServe(ctx, []string{"--config-dir", t.TempDir(), "--listen", reloadTestListen})
	first := receiveOpening(t, openings)

	refusal := first.service.SetSetting(ctx, "linkCategory", json.RawMessage(`42`))

	if refusal == nil {
		t.Fatal("valeurObtenue nil, valeurAttendue the invalid write refused")
	}
	if err := first.service.SetSetting(ctx, "linkCategory", json.RawMessage(`"after"`)); err != nil {
		t.Fatal(err)
	}
	next := receiveOpening(t, openings)
	cancel()
	waitOutcome(t, outcome)

	valeurAttendue, valeurObtenue := "after", next.settings.LinkCategory
	if valeurObtenue != valeurAttendue || len(openings) != 0 {
		t.Fatalf("valeurObtenue %q then %d more openings, valeurAttendue %q only: a refused write must not reload", valeurObtenue, len(openings), valeurAttendue)
	}
}

func TestServeReloadWaitsForRunningJob(t *testing.T) {
	useMutableEnvironment(t, reloadEnvironment(""))
	service := newBlockingJobService()
	harness := useReloadHarness(t, service, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	outcome := startServe(ctx, []string{"--config-dir", t.TempDir(), "--listen", reloadTestListen})
	first := receiveOpening(t, harness.openings)
	address := <-harness.addresses
	if status := postRunStage(t, address); status != http.StatusAccepted {
		t.Fatalf("valeurObtenue %d, valeurAttendue 202 for the first job", status)
	}
	receiveSignal(t, service.started, "the job started")

	first.deps.RequestReload()
	expectNoOpening(t, harness.openings, "the reload waits for the running job")
	refusedDuringDrain := postRunStage(t, address)
	close(service.release)
	receiveSignal(t, service.finished, "the job finished")
	receiveOpening(t, harness.openings)
	cancel()
	waitOutcome(t, outcome)

	valeurAttendue, valeurObtenue := http.StatusServiceUnavailable, refusedDuringDrain
	if valeurObtenue != valeurAttendue {
		t.Fatalf("valeurObtenue %d, valeurAttendue %d for a job started while draining", valeurObtenue, valeurAttendue)
	}
	if service.jobContextCancelled.Load() {
		t.Fatal("valeurObtenue the running job cancelled, valeurAttendue it finished on its own")
	}
}

func TestServeReloadFailureKeepsPreviousConfiguration(t *testing.T) {
	environment := useMutableEnvironment(t, reloadEnvironment("first"))
	unreachable := errors.New("cross-seed webhook unreachable with " + reloadTestToken)
	harness := useReloadHarness(t, &fakeService{}, map[int]error{2: unreachable})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	outcome := startServe(ctx, []string{"--config-dir", t.TempDir(), "--language", "en"})
	first := receiveOpening(t, harness.openings)

	environment.set("NECROMANCIARR_SEED_CATEGORY", "second")
	first.deps.RequestReload()
	failed := receiveOpening(t, harness.openings)
	reopened := receiveOpening(t, harness.openings)
	cancel()
	result := waitOutcome(t, outcome)

	valeurAttendue, valeurObtenue := "first", reopened.settings.LinkCategory
	if failed.settings.LinkCategory != "second" || valeurObtenue != valeurAttendue {
		t.Fatalf("valeurObtenue %q then %q, valeurAttendue second then %q", failed.settings.LinkCategory, valeurObtenue, valeurAttendue)
	}
	if !strings.Contains(reopened.deps.ReloadError, "unreachable") || strings.Contains(reopened.deps.ReloadError, reloadTestToken) {
		t.Fatalf("valeurObtenue %q, valeurAttendue the redacted reopen error", reopened.deps.ReloadError)
	}
	if result.exitCode != successExitCode || !strings.Contains(result.stderr, "code=server_reload_failed") || strings.Contains(result.stdout+result.stderr, reloadTestToken) {
		t.Fatalf("valeurObtenue %+v, valeurAttendue exit 0 and a redacted reload failure line", result)
	}
}

func TestServeReloadRereadFailureKeepsPreviousConfiguration(t *testing.T) {
	environment := useMutableEnvironment(t, reloadEnvironment("first"))
	harness := useReloadHarness(t, &fakeService{}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	outcome := startServe(ctx, []string{"--config-dir", t.TempDir(), "--listen", reloadTestListen})
	first := receiveOpening(t, harness.openings)

	environment.set("NECROMANCIARR_PARTIAL_MAX_MISSING_PERCENT", "not-a-number")
	first.deps.RequestReload()
	reopened := receiveOpening(t, harness.openings)
	cancel()
	waitOutcome(t, outcome)

	valeurAttendue, valeurObtenue := "first", reopened.settings.LinkCategory
	if valeurObtenue != valeurAttendue || reopened.deps.ReloadError == "" {
		t.Fatalf("valeurObtenue %q (error %q), valeurAttendue %q with the re-read error", valeurObtenue, reopened.deps.ReloadError, valeurAttendue)
	}
}

func TestServeStopsOnContextCancellationWithoutReloading(t *testing.T) {
	useMutableEnvironment(t, reloadEnvironment(""))
	service := newBlockingJobService()
	harness := useReloadHarness(t, service, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	outcome := startServe(ctx, []string{"--config-dir", t.TempDir(), "--listen", reloadTestListen})
	first := receiveOpening(t, harness.openings)
	if status := postRunStage(t, <-harness.addresses); status != http.StatusAccepted {
		t.Fatalf("valeurObtenue %d, valeurAttendue 202 for the job", status)
	}
	receiveSignal(t, service.started, "the job started")

	first.deps.RequestReload()
	cancel()
	result := waitOutcome(t, outcome)

	valeurAttendue, valeurObtenue := int32(1), harness.openingCount.Load()
	if valeurObtenue != valeurAttendue || result.exitCode != successExitCode {
		t.Fatalf("valeurObtenue %d openings exit %d, valeurAttendue %d opening and exit 0", valeurObtenue, result.exitCode, valeurAttendue)
	}
}

func TestServeCoalescesConcurrentReloadRequests(t *testing.T) {
	environment := useMutableEnvironment(t, reloadEnvironment(""))
	harness := useReloadHarness(t, &fakeService{}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	outcome := startServe(ctx, []string{"--config-dir", t.TempDir(), "--listen", reloadTestListen})
	first := receiveOpening(t, harness.openings)

	first.deps.RequestReload()
	first.deps.RequestReload()
	second := receiveOpening(t, harness.openings)
	environment.set("NECROMANCIARR_SEED_CATEGORY", "marker")
	second.deps.RequestReload()
	marker := receiveOpening(t, harness.openings)
	cancel()
	waitOutcome(t, outcome)

	if marker.settings.LinkCategory != "marker" {
		t.Fatalf("valeurObtenue %q, valeurAttendue the marker reload right after the coalesced one", marker.settings.LinkCategory)
	}
	valeurAttendue, valeurObtenue := int32(3), harness.openingCount.Load()
	if valeurObtenue != valeurAttendue {
		t.Fatalf("valeurObtenue %d openings, valeurAttendue %d", valeurObtenue, valeurAttendue)
	}
}

func putSetting(t *testing.T, address, key, value string) (int, string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodPut, "http://"+address+"/api/config/settings/"+key, strings.NewReader(`{"value":`+value+`}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Host = reloadTestListen
	request.Header.Set("Authorization", "Bearer "+reloadTestToken)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, string(body)
}

func TestServeReloadAnswersTheSavingRequestBeforeReloading(t *testing.T) {
	useMutableEnvironment(t, reloadEnvironment(""))
	openings, addresses := useRealOpenings(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	outcome := startServe(ctx, []string{"--config-dir", t.TempDir(), "--listen", reloadTestListen})
	receiveOpening(t, openings)

	status, body := putSetting(t, <-addresses, "linkCategory", `"saved"`)
	next := receiveOpening(t, openings)
	cancel()
	waitOutcome(t, outcome)

	var view struct {
		ReloadPending bool `json:"reloadPending"`
	}
	decodeErr := json.Unmarshal([]byte(body), &view)
	valeurAttendue, valeurObtenue := http.StatusOK, status
	if valeurObtenue != valeurAttendue || decodeErr != nil || !view.ReloadPending {
		t.Fatalf("valeurObtenue %d %s, valeurAttendue %d with reloadPending true", valeurObtenue, body, valeurAttendue)
	}
	if next.settings.LinkCategory != "saved" || len(openings) != 0 {
		t.Fatalf("valeurObtenue %q then %d more openings, valeurAttendue one reopening with the saved value", next.settings.LinkCategory, len(openings))
	}
}

func TestServeStopsCleanlyWhenCancelledDuringTheReopen(t *testing.T) {
	useMutableEnvironment(t, reloadEnvironment(""))
	harness := useReloadHarness(t, &fakeService{}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	harness.beforeOpening = func(openingNumber int) {
		if openingNumber == 2 {
			cancel()
		}
	}
	outcome := startServe(ctx, []string{"--config-dir", t.TempDir(), "--listen", reloadTestListen})
	first := receiveOpening(t, harness.openings)

	first.deps.RequestReload()
	result := waitOutcome(t, outcome)

	valeurAttendue, valeurObtenue := successExitCode, result.exitCode
	if valeurObtenue != valeurAttendue || strings.Contains(result.stdout+result.stderr, "server_reload_failed") || harness.openingCount.Load() != 2 {
		t.Fatalf("valeurObtenue %+v after %d openings, valeurAttendue exit %d, no reload failure, no fallback opening", result, harness.openingCount.Load(), valeurAttendue)
	}
}

func TestServeReloadErrorRedactsPreviousAndNewSecrets(t *testing.T) {
	const newToken = "reload-new-token-reload-new-token-x"
	environment := useMutableEnvironment(t, reloadEnvironment(""))
	failure := errors.New("store refused " + reloadTestToken + " and " + newToken)
	harness := useReloadHarness(t, &fakeService{}, map[int]error{2: failure})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	outcome := startServe(ctx, []string{"--config-dir", t.TempDir(), "--listen", reloadTestListen})
	first := receiveOpening(t, harness.openings)

	environment.set("NECROMANCIARR_AUTH_TOKEN", newToken)
	first.deps.RequestReload()
	receiveOpening(t, harness.openings)
	reopened := receiveOpening(t, harness.openings)
	cancel()
	result := waitOutcome(t, outcome)

	valeurObtenue := reopened.deps.ReloadError + result.stdout + result.stderr
	leaksASecret := strings.Contains(valeurObtenue, reloadTestToken) || strings.Contains(valeurObtenue, newToken)
	if !strings.Contains(reopened.deps.ReloadError, "store refused") || leaksASecret {
		t.Fatalf("valeurObtenue %q, valeurAttendue the error with both tokens masked", valeurObtenue)
	}
}
