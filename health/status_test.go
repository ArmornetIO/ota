package health

import "testing"

func TestKnown(t *testing.T) {
	for _, s := range []string{StatusStarting, StatusOK, StatusRecoverableError, StatusPermanentError, StatusFatalError, StatusStopping, StatusStopped} {
		if !Known(s) {
			t.Errorf("Known(%q) = false", s)
		}
	}
	for _, s := range []string{"", "ok", "Healthy"} {
		if Known(s) {
			t.Errorf("Known(%q) = true", s)
		}
	}
}

func TestHTTPStatus(t *testing.T) {
	want := map[string]int{
		StatusOK: 200, StatusRecoverableError: 200, StatusPermanentError: 200,
		StatusStarting: 503, StatusStopping: 503, StatusStopped: 503,
		StatusFatalError: 500, "unknown": 503,
	}
	for s, code := range want {
		if got := HTTPStatus(s); got != code {
			t.Errorf("HTTPStatus(%q) = %d, want %d", s, got, code)
		}
	}
}
