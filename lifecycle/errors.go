package lifecycle

import "fmt"

// Phase is the half of a hook that ran.
type Phase string

const (
	PhaseStart Phase = "start"
	PhaseStop  Phase = "stop"
)

// words are the phase's forms in log lines: in progress, then finished.
func (p Phase) words() (doing, done string) {
	if p == PhaseStop {
		return "stopping", "stopped"
	}
	return "starting", "started"
}

// HookError is a hook that failed. A caller finds the failing step with
// errors.As instead of parsing the message, and still reaches the hook's own
// error through Unwrap.
type HookError struct {
	// Hook is the hook's Name, or hook[i] when it has none.
	Hook  string
	Phase Phase
	Err   error
}

func (e *HookError) Error() string { return fmt.Sprintf("lifecycle %s %q: %v", e.Phase, e.Hook, e.Err) }

func (e *HookError) Unwrap() error { return e.Err }
