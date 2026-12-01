package main

import (
	"context"
	"io"
	"log/slog"
	"net"

	"necromanciarr/internal/app"
	"necromanciarr/internal/config"
	"necromanciarr/internal/i18n"
	"necromanciarr/internal/web"
)

// reloadLoop sert tour après tour ; reloadRequests (capacité 1) fusionne les demandes rapprochées.
type reloadLoop struct {
	out            *printer
	args           []string
	reloadRequests chan struct{}
}

// servedRound est ce qu'un tour a ouvert : configuration, Service, sa sonde et l'écoute.
type servedRound struct {
	settings config.Config
	service  app.Service
	closer   io.Closer
	health   web.HealthChecker
	listener net.Listener
}

// serveLoop sert jusqu'à l'annulation de ctx ; une écriture de la configuration rouvre le service avec la configuration
// relue, ou avec la précédente si la relecture ou la réouverture échoue.
func serveLoop(ctx context.Context, args []string, out *printer, settings config.Config) int {
	loop := reloadLoop{out: out, args: args, reloadRequests: make(chan struct{}, 1)}
	round, err := loop.open(ctx, settings, "")
	if err != nil {
		return out.failure(err)
	}
	for {
		reloadRequested, exitCode := loop.serve(ctx, round)
		if !reloadRequested {
			return exitCode
		}
		round, err = loop.reload(ctx, round.settings)
		if err != nil {
			return out.failure(err)
		}
	}
}

func (loop reloadLoop) requestReload() {
	select {
	case loop.reloadRequests <- struct{}{}:
	default:
	}
}

// clearPendingRequests oublie les demandes arrivées pendant la vidange : la relecture qui suit les couvre.
func (loop reloadLoop) clearPendingRequests() {
	select {
	case <-loop.reloadRequests:
	default:
	}
}

func (loop reloadLoop) open(ctx context.Context, settings config.Config, previousError string) (servedRound, error) {
	loop.out.useSettings(settings)
	service, closer, err := openService(ctx, settings, storedConfigLoader(loop.args), app.WithReload(loop.requestReload, previousError))
	if err != nil {
		return servedRound{}, err
	}
	health, canPing := closer.(web.HealthChecker)
	if !canPing {
		_ = closer.Close()
		return servedRound{}, errNoHealthProbe
	}
	listener, err := listen(settings.ListenAddr)
	if err != nil {
		_ = closer.Close()
		return servedRound{}, err
	}
	return servedRound{settings: settings, service: service, closer: closer, health: health, listener: listener}, nil
}

func (loop reloadLoop) reload(ctx context.Context, previousSettings config.Config) (servedRound, error) {
	loop.clearPendingRequests()
	loop.logInfo(ctx, web.LogCodeServerReloading, i18n.KeyLogServerReloading, nil)
	settings, err := loop.reread()
	if err == nil {
		round, openErr := loop.open(ctx, settings, "")
		if openErr == nil {
			return round, nil
		}
		err = openErr
	}
	reloadError := loop.out.redact(errorMessage(loop.out.translator, err))
	web.LogLine(ctx, web.NewLogger(loop.out.stderr), loop.out.translator, slog.LevelWarn, web.LogCodeServerReloadFailed,
		i18n.KeyLogServerReloadFailed, map[string]string{"error": reloadError}, loop.out.secrets...)
	return loop.open(ctx, previousSettings, reloadError)
}

func (loop reloadLoop) reread() (config.Config, error) {
	settings, err := loadConfig(loop.args)
	if err != nil {
		return config.Config{}, err
	}
	return settings, config.ValidateServe(settings)
}

// serve sert un tour ; il rend true quand une demande de rechargement l'a terminé.
func (loop reloadLoop) serve(ctx context.Context, round servedRound) (bool, int) {
	defer func() { _ = round.closer.Close() }()
	loop.logStartup(ctx, round)
	roundContext, cancelRound := context.WithCancel(ctx)
	defer cancelRound()
	handler := web.NewHandler(roundContext, round.service, round.health, round.settings)
	handler.UseLogger(web.NewLogger(loop.out.stderr))
	reloadDecision := make(chan bool, 1)
	go loop.awaitReload(ctx, roundContext, handler, cancelRound, reloadDecision)
	err := web.Run(roundContext, round.listener, handler)
	cancelRound()
	reloadRequested := <-reloadDecision
	if err != nil {
		return false, loop.out.failure(err)
	}
	return reloadRequested, successExitCode
}

// awaitReload vide les jobs avant d'arrêter le tour ; une annulation de ctx pendant la vidange l'emporte.
func (loop reloadLoop) awaitReload(ctx, roundContext context.Context, handler *web.Handler, cancelRound context.CancelFunc, decision chan<- bool) {
	select {
	case <-roundContext.Done():
		decision <- false
	case <-loop.reloadRequests:
		handler.Drain()
		decision <- ctx.Err() == nil
		cancelRound()
	}
}

func (loop reloadLoop) logStartup(ctx context.Context, round servedRound) {
	loop.logInfo(ctx, web.LogCodeServerListening, i18n.KeyLogServerListening, map[string]string{"url": "http://" + round.listener.Addr().String()})
	if !config.IsLoopbackAddress(round.settings.ListenAddr) {
		web.LogLine(ctx, web.NewLogger(loop.out.stderr), loop.out.translator, slog.LevelWarn, web.LogCodeNonLoopbackWarning, i18n.KeyLogNonLoopbackWarning, nil)
	}
}

func (loop reloadLoop) logInfo(ctx context.Context, code string, key i18n.Key, params map[string]string) {
	web.LogLine(ctx, web.NewLogger(loop.out.stdout), loop.out.translator, slog.LevelInfo, code, key, params, loop.out.secrets...)
}
