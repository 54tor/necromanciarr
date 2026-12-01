package i18n

// Clés du journal du serveur : chaque ligne porte aussi un attribut « code » stable, jamais traduit.
const (
	KeyLogJobFailed          Key = "log.job_failed"
	KeyLogJobPanicked        Key = "log.job_panicked"
	KeyLogServerListening    Key = "log.server_listening"
	KeyLogServerReloading    Key = "log.server_reloading"
	KeyLogServerReloadFailed Key = "log.server_reload_failed"
	KeyLogNonLoopbackWarning Key = "log.non_loopback_warning"
	KeyLogHealthcheckFailed  Key = "log.healthcheck_failed"
	KeyLogAPIInternalError   Key = "log.api_internal_error"
	KeyLogAPIUnauthorized    Key = "log.api_unauthorized"
	KeyLogAPIPanicked        Key = "log.api_panicked"
	KeyLogHTTPServerError    Key = "log.http_server_error"
	KeyLogSealedClearFailed  Key = "log.sealed_clear_failed"
)

var logKeys = []Key{
	KeyLogJobFailed, KeyLogJobPanicked, KeyLogServerListening, KeyLogNonLoopbackWarning,
	KeyLogHealthcheckFailed, KeyLogAPIInternalError, KeyLogAPIUnauthorized, KeyLogAPIPanicked, KeyLogHTTPServerError,
	KeyLogSealedClearFailed, KeyLogServerReloading, KeyLogServerReloadFailed,
}
