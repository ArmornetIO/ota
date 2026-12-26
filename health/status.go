package health

import "net/http"

// The OpenTelemetry Collector component status values. Defined here rather
// than imported: the updater core takes no dependency on any health library.
const (
	StatusStarting         = "Starting"
	StatusOK               = "OK"
	StatusRecoverableError = "RecoverableError"
	StatusPermanentError   = "PermanentError"
	StatusFatalError       = "FatalError"
	StatusStopping         = "Stopping"
	StatusStopped          = "Stopped"
)

// statusInfo is what this package knows about one status value.
type statusInfo struct {
	// rank orders statuses for worst-wins rollup; higher is worse.
	rank int
	// http is the code a health endpoint answers with, following the
	// OpenTelemetry health check extension v2.
	http int
}

// statuses is the one table of the seven status values; Known, Worse and
// HTTPStatus all read it.
var statuses = map[string]statusInfo{
	StatusOK:               {rank: 0, http: http.StatusOK},
	StatusRecoverableError: {rank: 1, http: http.StatusOK},
	StatusPermanentError:   {rank: 2, http: http.StatusOK},
	StatusStarting:         {rank: 3, http: http.StatusServiceUnavailable},
	StatusStopping:         {rank: 4, http: http.StatusServiceUnavailable},
	StatusStopped:          {rank: 5, http: http.StatusServiceUnavailable},
	StatusFatalError:       {rank: 6, http: http.StatusInternalServerError},
}

// Known reports whether s is one of the seven status values.
func Known(s string) bool {
	_, ok := statuses[s]
	return ok
}

// Worse returns the more severe of two status strings.
func Worse(a, b string) string {
	if statuses[b].rank > statuses[a].rank {
		return b
	}
	return a
}

// HTTPStatus maps a component status to an HTTP status code, following the
// OTel health check extension v2 convention. An unknown status is 503, as a
// component that has not said it is up.
func HTTPStatus(s string) int {
	if info, ok := statuses[s]; ok {
		return info.http
	}
	return http.StatusServiceUnavailable
}
