package policy

import (
	"errors"
	"testing"
)

func TestValidate(t *testing.T) {
	for _, c := range []struct {
		st Settings
		ok bool
	}{
		{Settings{}, true},
		{Settings{Track: Stable, Install: Security}, true},
		{Settings{Track: Pin, Version: "1.2.3"}, true},
		{Settings{Track: "nightly"}, false},
		{Settings{Install: "sometimes"}, false},
		{Settings{Track: Stable, Version: "1.2.3"}, false},
		{Settings{Track: Pin}, false},
	} {
		if err := c.st.Validate(); (err == nil) != c.ok || (err != nil && !errors.Is(err, ErrInvalid)) {
			t.Errorf("%+v: err = %v, want ok=%v", c.st, err, c.ok)
		}
	}
	if err := (Settings{Track: Pin, Version: "1.2.3"}).ValidateDefault(); !errors.Is(err, ErrInvalid) {
		t.Errorf("a pinned default: err = %v", err)
	}
}

func TestValidScope(t *testing.T) {
	for scope, want := range map[string]bool{
		GroupScope("org"): true, ClientScope("agent:org:a"): true,
		"group:": false, "org:x": false, "": false,
	} {
		if got := ValidScope(scope); got != want {
			t.Errorf("ValidScope(%q) = %v, want %v", scope, got, want)
		}
	}
}
