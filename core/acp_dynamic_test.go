//go:build linux

package core

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
)

func dynamicRegistry(t *testing.T, cwd string, pass []string) *Registry {
	t.Helper()
	return &Registry{
		Runtimes: map[string]RuntimeSpec{"local": {Protocol: "acp", Command: []string{os.Args[0], "-test.run=^TestACPWireFixture$", "--", "agentiplex-acp-fixture"}, PassEnv: pass}},
		Agents:   map[string]AgentSpec{"lead": {Runtime: "local", Cwd: cwd}},
	}
}

func TestDynamicACPRegistration(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Storage = t.TempDir()
	cfg.HealthInterval = 0
	cwd := t.TempDir()
	reg := dynamicRegistry(t, cwd, nil)
	ctx := context.Background()
	b, err := openBus(ctx, cfg, nil, reg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if b != nil {
			b.Close()
		}
	}()

	var wins, conflicts atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.RegisterBinding(ctx, "dev", "acp", "", "", "", "local", cwd, nil)
			switch {
			case err == nil:
				wins.Add(1)
			case errors.Is(err, ErrConflict):
				conflicts.Add(1)
			default:
				t.Errorf("unexpected: %v", err)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 || conflicts.Load() != 7 {
		t.Fatalf("wins=%d conflicts=%d", wins.Load(), conflicts.Load())
	}
	for name, in := range map[string][3]string{"unknown runtime": {"x", "nope", cwd}, "relative cwd": {"x", "local", "rel"}, "missing cwd": {"x", "local", cwd + "/missing"}, "declared ID": {"lead", "local", cwd}} {
		if _, err := b.RegisterBinding(ctx, in[0], "acp", "", "", "", in[1], in[2], nil); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := b.RegisterBinding(ctx, "x", "acp", "http://a", "", "", "local", cwd, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("mixed params: %v", err)
	}
	if _, err := b.Agent("x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rejected registration left a record: %v", err)
	}
	// given a dynamic registration, the response must equal the persisted record
	reg1, err := b.RegisterBinding(ctx, "dev2", "acp", "", "", "", "local", cwd, nil)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := b.Agent("dev2")
	if err != nil || reg1.UpdatedAt.IsZero() || reg1.ObservedAt == nil || !reg1.UpdatedAt.Equal(stored.UpdatedAt) || stored.ObservedAt == nil || !reg1.ObservedAt.Equal(*stored.ObservedAt) {
		t.Fatalf("response %+v differs from stored %+v (%v)", reg1, stored, err)
	}
	first, err := b.Agent("dev")
	if err != nil || first.ACP == nil || first.ACP.Blocked != "" || first.Endpoint == "" {
		t.Fatalf("dev: %+v %v", first, err)
	}
	if err = b.RemoveAgent(ctx, "dev"); err != nil {
		t.Fatal(err)
	}
	if _, err = b.RegisterBinding(ctx, "dev", "acp", "", "", "", "local", cwd, nil); err != nil {
		t.Fatal(err)
	}
	b.Close()

	// Restart restores the dynamic binding; a changed runtime definition is refused.
	b, err = openBus(ctx, cfg, nil, reg)
	if err != nil {
		t.Fatal(err)
	}
	again, err := b.Agent("dev")
	if err != nil || again.Reachability != "reachable" || again.ACP.Blocked != "" {
		t.Fatalf("not restored: %+v %v", again, err)
	}
	b.Close()
	t.Setenv("DYNAMIC_ACP_ENV", "1")
	if b, err = openBus(ctx, cfg, nil, dynamicRegistry(t, cwd, []string{"DYNAMIC_ACP_ENV"})); err == nil {
		b.Close()
		t.Fatal("runtime change accepted")
	}
	b = nil
	// Dynamic binding without its runtime declaration fails loudly.
	other := &Registry{Runtimes: map[string]RuntimeSpec{"alt": reg.Runtimes["local"]}, Agents: map[string]AgentSpec{"lead": {Runtime: "alt", Cwd: cwd}}}
	if b, err = openBus(ctx, cfg, nil, other); err == nil {
		b.Close()
		t.Fatal("missing runtime accepted")
	}
}

func TestSendRejectsBlockedACPAgent(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Storage = t.TempDir()
	cfg.HealthInterval = 0
	cwd := t.TempDir()
	ctx := context.Background()
	b, err := openBus(ctx, cfg, nil, dynamicRegistry(t, cwd, nil))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if _, err = b.RegisterBinding(ctx, "dev", "acp", "", "", "", "local", cwd, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = b.Send(ctx, "dev", "hello", "ok-1"); err != nil {
		t.Fatalf("healthy agent refused: %v", err)
	}
	a, err := b.Agent("dev")
	if err != nil {
		t.Fatal(err)
	}
	a.ACP.Blocked = "session creation outcome unknown; operator reconciliation required"
	if _, err = b.writeACPAgent(a, false); err != nil {
		t.Fatal(err)
	}
	if _, err = b.Send(ctx, "dev", "hello", "blocked-1"); !errors.Is(err, ErrConflict) {
		t.Fatalf("blocked agent accepted work: %v", err)
	}
	if _, err = b.rawDelivery("blocked-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("blocked send left a delivery: %v", err)
	}
}
