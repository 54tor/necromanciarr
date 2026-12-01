package web

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"necromanciarr/internal/i18n"
	"necromanciarr/internal/progress"
)

// maxJobHistory borne l'historique en mémoire : les jobs ne sont pas persistés, le résultat durable est en base.
const maxJobHistory = 50

// JobState est l'état d'un job : running, puis done, failed ou cancelled.
type JobState string

// États d'un job.
const (
	JobRunning   JobState = "running"
	JobDone      JobState = "done"
	JobFailed    JobState = "failed"
	JobCancelled JobState = "cancelled"
)

// Job suit une action longue lancée par l'API : Result est le DTO de l'action une fois finie, Error son erreur au
// format stable.
type Job struct {
	ID         int64              `json:"id"`
	Action     string             `json:"action"`
	State      JobState           `json:"state"`
	StartedAt  time.Time          `json:"started_at"`
	FinishedAt *time.Time         `json:"finished_at,omitempty"`
	Result     any                `json:"result,omitempty"`
	Error      *ErrorBody         `json:"error,omitempty"`
	Progress   *progress.Snapshot `json:"progress,omitempty"`
}

// copy rend le job avec son propre snapshot : le lecteur ne partage aucune mémoire avec le lanceur.
func (job *Job) copy() Job {
	duplicate := *job
	if job.Progress != nil {
		snapshot := *job.Progress
		duplicate.Progress = &snapshot
	}
	return duplicate
}

// jobRunner exécute un job à la fois dans un contexte dérivé de celui du serveur (jamais celui de la requête, qui
// finit avec la réponse) : un arrêt du serveur fait échouer le job en cours, cancel l'arrête.
type jobRunner struct {
	describe      func(error) (int, ErrorBody)
	logLine       func(level slog.Level, code string, key i18n.Key, params map[string]string)
	ctx           context.Context
	mutex         sync.Mutex
	history       []*Job
	running       bool
	cancelCurrent context.CancelCauseFunc
	closed        bool
	lastID        int64
	group         sync.WaitGroup
}

func newJobRunner(ctx context.Context, describe func(error) (int, ErrorBody), logLine func(slog.Level, string, i18n.Key, map[string]string)) *jobRunner {
	return &jobRunner{ctx: ctx, describe: describe, logLine: logLine}
}

// errJobRunning : un job tourne déjà ; même code que le verrou d'étape du Service.
var errJobRunning = newAPIError(http.StatusConflict, errorCodeStageRunning, i18n.Message{Key: i18n.KeyErrorWebJobRunning})

// errJobNotFound : aucun job de l'historique ne porte cet identifiant.
var errJobNotFound = newAPIError(http.StatusNotFound, errorCodeNotFound, i18n.Message{Key: i18n.KeyErrorWebJobNotFound})

// errJobNotRunning : le job est déjà fini, il n'y a rien à arrêter.
var errJobNotRunning = newAPIError(http.StatusConflict, errorCodeJobNotRunning, i18n.Message{Key: i18n.KeyErrorWebJobNotRunning})

// errJobCancelled est la cause d'annulation d'un job arrêté par cancel, différente de l'arrêt du serveur.
var errJobCancelled = errors.New("job cancelled")

// errShuttingDown : le serveur s'arrête, aucun job ne démarre plus (WaitGroup.Go après Wait serait une course).
var errShuttingDown = newAPIError(http.StatusServiceUnavailable, errorCodeShuttingDown, i18n.Message{Key: i18n.KeyErrorWebShuttingDown})

// startJob lance work en arrière-plan et répond 202 avec le job ; le résultat et l'erreur sont masqués à la lecture
// (writeJSON), comme toute réponse.
func (handler *Handler) startJob(action string, work func(ctx context.Context) (any, error)) (any, int, error) {
	job, err := handler.jobs.start(action, work)
	if err != nil {
		return nil, 0, err
	}
	return job, http.StatusAccepted, nil
}

func (runner *jobRunner) start(action string, work func(ctx context.Context) (any, error)) (Job, error) {
	runner.mutex.Lock()
	defer runner.mutex.Unlock()
	if runner.closed || runner.ctx.Err() != nil {
		return Job{}, errShuttingDown
	}
	if runner.running {
		return Job{}, errJobRunning
	}
	runner.lastID++
	job := &Job{ID: runner.lastID, Action: action, State: JobRunning, StartedAt: time.Now().UTC()}
	runner.history = append(runner.history, job)
	if len(runner.history) > maxJobHistory {
		runner.history = slices.Delete(runner.history, 0, len(runner.history)-maxJobHistory)
	}
	jobContext, cancelCurrent := context.WithCancelCause(runner.ctx)
	runner.running, runner.cancelCurrent = true, cancelCurrent
	runner.group.Go(func() { runner.finish(jobContext, job, work) })
	return job.copy(), nil
}

// cancel arrête le job en cours ; il finit cancelled dès que son travail rend la main.
func (runner *jobRunner) cancel(jobID int64) (Job, error) {
	runner.mutex.Lock()
	defer runner.mutex.Unlock()
	job := runner.find(jobID)
	if job == nil {
		return Job{}, errJobNotFound
	}
	if job.State != JobRunning {
		return Job{}, errJobNotRunning
	}
	runner.cancelCurrent(errJobCancelled)
	return job.copy(), nil
}

// reporterOf publie les snapshots dans job sous le verrou du lanceur, le temps d'une copie.
func (runner *jobRunner) reporterOf(job *Job) progress.Reporter {
	return func(snapshot progress.Snapshot) {
		runner.mutex.Lock()
		defer runner.mutex.Unlock()
		job.Progress = &snapshot
	}
}

func (runner *jobRunner) finish(jobContext context.Context, job *Job, work func(ctx context.Context) (any, error)) {
	result, err := runner.runRecovering(jobContext, job, work)
	runner.mutex.Lock()
	defer runner.mutex.Unlock()
	finishedAt := time.Now().UTC()
	job.FinishedAt, job.State, job.Result = &finishedAt, JobDone, result
	stoppedByCancel := err != nil && errors.Is(context.Cause(jobContext), errJobCancelled)
	switch {
	case stoppedByCancel:
		job.State, job.Result = JobCancelled, nil
	case err != nil:
		status, body := runner.describe(err)
		if status == http.StatusInternalServerError {
			runner.logLine(slog.LevelError, LogCodeJobFailed, i18n.KeyLogJobFailed, jobParams(job, err.Error()))
		}
		job.State, job.Result, job.Error = JobFailed, nil, &body
	}
	runner.cancelCurrent(nil)
	runner.running, runner.cancelCurrent = false, nil
}

// errJobPanicked : le job a paniqué ; le serveur reste debout et le job échoue sans rien révéler.
var errJobPanicked = errors.New("job panicked")

// runRecovering exécute work et change une panique en échec du job ; la valeur de la panique n'est écrite que
// masquée, dans le journal du serveur.
func (runner *jobRunner) runRecovering(jobContext context.Context, job *Job, work func(ctx context.Context) (any, error)) (result any, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			runner.logLine(slog.LevelError, LogCodeJobPanicked, i18n.KeyLogJobPanicked, jobParams(job, fmt.Sprint(recovered)))
			result, err = nil, errJobPanicked
		}
	}()
	return work(progress.WithReporter(jobContext, runner.reporterOf(job)))
}

// list renvoie une copie de l'historique, le plus récent d'abord.
func (runner *jobRunner) list() []Job {
	runner.mutex.Lock()
	defer runner.mutex.Unlock()
	jobs := make([]Job, 0, len(runner.history))
	for index := len(runner.history) - 1; index >= 0; index-- {
		jobs = append(jobs, runner.history[index].copy())
	}
	return jobs
}

func (runner *jobRunner) get(jobID int64) (Job, bool) {
	runner.mutex.Lock()
	defer runner.mutex.Unlock()
	job := runner.find(jobID)
	if job == nil {
		return Job{}, false
	}
	return job.copy(), true
}

// find cherche un job dans l'historique ; l'appelant tient le verrou.
func (runner *jobRunner) find(jobID int64) *Job {
	for _, job := range runner.history {
		if job.ID == jobID {
			return job
		}
	}
	return nil
}

// wait ferme le lanceur (sous le verrou, avant d'attendre) puis attend le job en cours.
func (runner *jobRunner) wait() {
	runner.mutex.Lock()
	runner.closed = true
	runner.mutex.Unlock()
	runner.group.Wait()
}
