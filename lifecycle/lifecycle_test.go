package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"
)

type recorder struct{ calls []string }

func (r *recorder) hook(name string, startErr error) Hook {
	return Hook{
		Name: name,
		OnStart: func(context.Context) error {
			r.calls = append(r.calls, "start:"+name)
			return startErr
		},
		OnStop: func(context.Context) error {
			r.calls = append(r.calls, "stop:"+name)
			return nil
		},
	}
}

func TestStartOrderAndReverseStop(t *testing.T) {
	var r recorder
	var m Manager
	m.Append(r.hook("a", nil))
	m.Append(r.hook("b", nil))
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := m.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{"start:a", "start:b", "stop:b", "stop:a"}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("calls = %v, want %v", r.calls, want)
	}
}

func TestStartFailureRollsBackStartedHooks(t *testing.T) {
	var r recorder
	var m Manager
	m.Append(r.hook("a", nil))
	m.Append(r.hook("b", nil))
	boom := errors.New("boom")
	m.Append(r.hook("c", boom))
	err := m.Start(context.Background())
	var he *HookError
	if !errors.As(err, &he) || he.Hook != "c" || he.Phase != PhaseStart || !errors.Is(err, boom) {
		t.Fatalf("err = %v, want a start HookError for c wrapping boom", err)
	}
	want := []string{"start:a", "start:b", "start:c", "stop:b", "stop:a"}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("calls = %v, want %v", r.calls, want)
	}
}

func TestInsertRemoveIndex(t *testing.T) {
	var m Manager
	m.Append(Hook{Name: "a"})
	m.Append(Hook{Name: "c"})
	m.Insert(m.Index("c"), Hook{Name: "b"})
	m.Insert(-5, Hook{Name: "first"})
	m.Insert(99, Hook{Name: "last"})

	names := func() []string {
		var out []string
		for _, h := range m.Hooks() {
			out = append(out, h.Name)
		}
		return out
	}
	if got, want := names(), []string{"first", "a", "b", "c", "last"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after insert = %v, want %v", got, want)
	}
	if !m.Remove("b") || m.Remove("missing") {
		t.Fatal("Remove reported the wrong result")
	}
	if got, want := names(), []string{"first", "a", "c", "last"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after remove = %v, want %v", got, want)
	}
}

func TestHooksReturnsACopy(t *testing.T) {
	var m Manager
	m.Append(Hook{Name: "a"})
	hs := m.Hooks()
	hs[0].Name = "mutated"
	if m.Hooks()[0].Name != "a" {
		t.Fatal("Hooks exposed the manager's backing slice")
	}
}

// Every stop failure stays reachable, not only its text.
func TestStopJoinsHookErrors(t *testing.T) {
	errA, errB := errors.New("a failed"), errors.New("b failed")
	var m Manager
	m.Append(Hook{Name: "a", OnStop: func(context.Context) error { return errA }})
	m.Append(Hook{OnStop: func(context.Context) error { return errB }})
	m.Append(Hook{Name: "c", OnStop: func(context.Context) error { return nil }})
	err := m.Stop(context.Background())
	if !errors.Is(err, errA) || !errors.Is(err, errB) {
		t.Fatalf("err = %v, want both stop errors reachable", err)
	}
	var he *HookError
	if !errors.As(err, &he) || he.Hook != "hook[1]" || he.Phase != PhaseStop {
		t.Fatalf("first HookError = %+v, want the unnamed hook[1] stop", he)
	}
}

// A Manager's own logger gets every transition, so a host's logger covers the
// chains a library builds.
func TestManagerLog(t *testing.T) {
	var buf bytes.Buffer
	m := Manager{Log: slog.New(slog.NewTextHandler(&buf, nil))}
	m.Append(Hook{Name: "a", OnStart: func(context.Context) error { return nil }, OnStop: func(context.Context) error { return nil }})
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := m.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"lifecycle: starting", "lifecycle: started", "lifecycle: stopping", "lifecycle: stopped"} {
		if !strings.Contains(buf.String(), `msg="`+line+`" hook=a`) {
			t.Errorf("log lacks %q:\n%s", line, buf.String())
		}
	}
}
