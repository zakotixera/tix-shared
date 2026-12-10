package lifecycle

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestOrderedStartReverseShutdownRollbackAndHealth(t *testing.T) {
	var trace []string

	c1 := FuncComponent{
		ComponentName: "clock-sync",
		OnStart:       func(context.Context) error { trace = append(trace, "start:1"); return nil },
		OnStop:        func(context.Context) error { trace = append(trace, "stop:1"); return nil },
	}
	c2 := FuncComponent{
		ComponentName: "worker-pool",
		OnStart:       func(context.Context) error { trace = append(trace, "start:2"); return nil },
		OnStop:        func(context.Context) error { trace = append(trace, "stop:2"); return nil },
		OnProbe:       func(context.Context) (HealthState, string) { return HealthDegraded, "high queue latency" },
	}

	mgr := NewManager(c1, c2)
	if err := mgr.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}

	rep := mgr.CheckHealth(context.Background())
	if rep.Overall != HealthDegraded {
		t.Fatalf("expected HealthDegraded overall, got %s", rep.Overall)
	}

	if err := mgr.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	wantTrace := []string{"start:1", "start:2", "stop:2", "stop:1"}
	if !slices.Equal(trace, wantTrace) {
		t.Fatalf("trace = %v, want %v", trace, wantTrace)
	}

	// Verify automatic reverse rollback when 2nd component fails on boot!
	var rollbackTrace []string
	failMgr := NewManager(
		FuncComponent{
			ComponentName: "db",
			OnStart:       func(context.Context) error { rollbackTrace = append(rollbackTrace, "start:db"); return nil },
			OnStop:        func(context.Context) error { rollbackTrace = append(rollbackTrace, "stop:db"); return nil },
		},
		FuncComponent{
			ComponentName: "broken-listener",
			OnStart:       func(context.Context) error { return errors.New("bind port conflict") },
		},
	)
	if err := failMgr.Start(context.Background()); err == nil {
		t.Fatalf("expected boot failure")
	}
	if !slices.Equal(rollbackTrace, []string{"start:db", "stop:db"}) {
		t.Fatalf("expected automatic rollback of db, got %v", rollbackTrace)
	}
}
