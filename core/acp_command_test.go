//go:build linux

package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// commandFixture is a wrapper script around the deterministic ACP fixture: it
// appends one line per launch (with its exact argv) to a log, then execs the fixture.
func commandFixture(t *testing.T) (script, log string) {
	t.Helper()
	dir := t.TempDir()
	script, log = filepath.Join(dir, "agent.sh"), filepath.Join(dir, "launches")
	body := fmt.Sprintf("#!/bin/sh\nprintf 'launch %%s\\n' \"$*\" >> %q\nexec %q -test.run='^TestACPWireFixture$' -- agentiplex-acp-fixture\n", log, os.Args[0])
	if err := os.WriteFile(script, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	return script, log
}

func launches(t *testing.T, log string) []string {
	t.Helper()
	raw, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

func commandBus(t *testing.T, storage string, allow bool) *Bus {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Storage = storage
	cfg.HealthInterval = 0
	cfg.AllowCommandACP = allow
	cfg.RetryDelay = time.Second
	cfg.TaskPollInterval = time.Second
	b, err := openBus(context.Background(), cfg, nil, &Registry{})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCommandACPZeroStaticRuntimes(t *testing.T) {
	ctx := context.Background()
	script, log := commandFixture(t)
	cwd := t.TempDir()
	b := commandBus(t, t.TempDir(), true)
	defer b.Close()
	a, err := b.RegisterBinding(ctx, "dev", "acp", "", "", "", "", cwd, []string{script, "--flag=a b", "-x"})
	if err != nil {
		t.Fatal(err)
	}
	if a.ACP == nil || a.ACP.Blocked != "" || a.ACP.Runtime != "cmd.dev" || a.Endpoint != "cmd.dev/s-1" || a.Reachability != "reachable" {
		t.Fatalf("binding: %+v", a)
	}
	want := []string{script, "--flag=a b", "-x"}
	if fmt.Sprint(a.ACP.Command) != fmt.Sprint(want) || a.ACP.ConfigHash == "" {
		t.Fatalf("command not pinned exactly: %v", a.ACP.Command)
	}
	if got := launches(t, log); len(got) != 1 || got[0] != "launch --flag=a b -x" {
		t.Fatalf("argv not preserved: %q", got)
	}
	if _, err = b.RegisterBinding(ctx, "dev2", "acp", "", "", "", "", cwd, []string{script}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"dev", "dev2"} {
		d, err := b.Send(ctx, id, "hello", "k-"+id)
		if err != nil {
			t.Fatal(err)
		}
		got := waitBindingState(t, b, d.ID, "completed")
		if !strings.Contains(string(got.Result), "s-1:1:hello") {
			t.Fatalf("%s: %s", id, got.Result)
		} // each agent has its own process: both are s-1
	}
	if n := len(launches(t, log)); n != 2 {
		t.Fatalf("expected one process per registration, got %d", n)
	}
}

func TestCommandACPRejectionsStartNothing(t *testing.T) {
	ctx := context.Background()
	script, log := commandFixture(t)
	cwd := t.TempDir()
	off := commandBus(t, t.TempDir(), false)
	defer off.Close()
	if _, err := off.RegisterBinding(ctx, "dev", "acp", "", "", "", "", cwd, []string{script}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("disabled: %v", err)
	}
	b := commandBus(t, t.TempDir(), true)
	defer b.Close()
	for name, in := range map[string]struct {
		id, proto, url, runtime, cwd string
		cmd                          []string
	}{
		"runtime and command": {"x", "acp", "", "local", cwd, []string{script}},
		"url and command":     {"x", "acp", "http://h", "", cwd, []string{script}},
		"a2a with command":    {"x", "a2a", "http://h", "", cwd, []string{script}},
		"no cwd":              {"x", "acp", "", "", "", []string{script}},
		"relative cwd":        {"x", "acp", "", "", "rel", []string{script}},
		"missing cwd":         {"x", "acp", "", "", cwd + "/missing", []string{script}},
		"missing exe":         {"x", "acp", "", "", cwd, []string{cwd + "/nope"}},
		"not executable":      {"x", "acp", "", "", cwd, []string{cwd}},
		"blank exe":           {"x", "acp", "", "", cwd, []string{" "}},
		"NUL arg":             {"x", "acp", "", "", cwd, []string{script, "a\x00b"}},
		"bad id":              {"../x", "acp", "", "", cwd, []string{script}},
		"empty command":       {"x", "acp", "", "", cwd, []string{}},
	} {
		if _, err := b.RegisterBinding(ctx, in.id, in.proto, in.url, "", "", in.runtime, in.cwd, in.cmd); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", name, err)
		}
	}
	if as, _ := b.Agents("", ""); len(as) != 0 || len(launches(t, log)) != 0 {
		t.Fatalf("rejections left state: %+v %v", as, launches(t, log))
	}
	// A child that exits during initialization releases the ID and leaves no record.
	if _, err := b.RegisterBinding(ctx, "dev", "acp", "", "", "", "", cwd, []string{"/bin/false"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("start failure: %v", err)
	}
	if _, err := b.Agent("dev"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("start failure left a record: %v", err)
	}
	if _, err := b.RegisterBinding(ctx, "dev", "acp", "", "", "", "", cwd, []string{script}); err != nil {
		t.Fatalf("retry: %v", err)
	}
}

func TestCommandACPConcurrentDuplicateSpawnsOnce(t *testing.T) {
	ctx := context.Background()
	script, log := commandFixture(t)
	cwd := t.TempDir()
	b := commandBus(t, t.TempDir(), true)
	defer b.Close()
	var wins, conflicts atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.RegisterBinding(ctx, "dev", "acp", "", "", "", "", cwd, []string{script})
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
	if wins.Load() != 1 || conflicts.Load() != 7 || len(launches(t, log)) != 1 {
		t.Fatalf("wins=%d conflicts=%d launches=%d", wins.Load(), conflicts.Load(), len(launches(t, log)))
	}
}

func TestCommandACPAmbiguousCreationKeepsIntentAndReapsChild(t *testing.T) {
	ctx := context.Background()
	script, log := commandFixture(t)
	storage := t.TempDir()
	cwd := filepath.Join(t.TempDir(), "ambiguous")
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	b := commandBus(t, storage, true)
	if _, err := b.RegisterBinding(ctx, "dev", "acp", "", "", "", "", cwd, []string{script}); err == nil {
		t.Fatal("ambiguous creation reported success")
	}
	a, err := b.Agent("dev")
	if err != nil || a.ACP == nil || a.ACP.Blocked == "" || a.Endpoint != "" || len(a.ACP.Command) == 0 {
		t.Fatalf("intent lost: %+v %v", a, err)
	}
	if b.localRuntimes.Get("cmd.dev") != nil {
		t.Fatal("failed creation left its child registered")
	}
	if _, err = b.Send(ctx, "dev", "hi", "k"); !errors.Is(err, ErrConflict) {
		t.Fatalf("blocked agent accepted work: %v", err)
	}
	if _, err = b.RegisterBinding(ctx, "dev", "acp", "", "", "", "", t.TempDir(), []string{script}); !errors.Is(err, ErrConflict) {
		t.Fatalf("ID reusable before explicit removal: %v", err)
	}
	b.Close()
	// Restart neither spawns a child nor creates a replacement session for the blocked intent.
	b = commandBus(t, storage, true)
	defer b.Close()
	if n := len(launches(t, log)); n != 1 {
		t.Fatalf("restart spawned a child: %d launches", n)
	}
	if a, err = b.Agent("dev"); err != nil || a.ACP.Blocked == "" {
		t.Fatalf("blocked intent lost: %+v %v", a, err)
	}
	if err = b.RemoveAgent(ctx, "dev"); err != nil {
		t.Fatal(err)
	}
	if _, err = b.RegisterBinding(ctx, "dev", "acp", "", "", "", "", t.TempDir(), []string{script}); err != nil {
		t.Fatalf("re-register after removal: %v", err)
	}
}

func TestCommandACPRestartRestoresExactSessionThenRemovalPersists(t *testing.T) {
	ctx := context.Background()
	script, log := commandFixture(t)
	storage := t.TempDir()
	cwd := t.TempDir()
	b := commandBus(t, storage, true)
	var endpoint string
	for _, id := range []string{"keep", "drop"} {
		a, err := b.RegisterBinding(ctx, id, "acp", "", "", "", "", cwd, []string{script, id})
		if err != nil {
			t.Fatal(err)
		}
		if id == "keep" {
			endpoint = a.Endpoint
		}
	}
	d, err := b.Send(ctx, "keep", "first", "k1")
	if err != nil {
		t.Fatal(err)
	}
	waitBindingState(t, b, d.ID, "completed")
	b.Close()

	if _, err = openBus(ctx, func() Config { c := DefaultConfig(); c.Storage = storage; c.HealthInterval = 0; return c }(), nil, &Registry{}); err == nil || !strings.Contains(err.Error(), "requires command registration") {
		t.Fatalf("restart without opt-in: %v", err)
	}
	b = commandBus(t, storage, true)
	a, err := b.Agent("keep")
	if err != nil || a.Endpoint != endpoint || a.Reachability != "reachable" || a.ACP.Blocked != "" {
		t.Fatalf("not restored: %+v %v", a, err)
	}
	d, err = b.Send(ctx, "keep", "second", "k2")
	if err != nil {
		t.Fatal(err)
	}
	got := waitBindingState(t, b, d.ID, "completed")
	if !strings.Contains(string(got.Result), "s-1:1:second") || strings.Contains(string(got.Result), "first") {
		t.Fatalf("session/load or replay: %s", got.Result)
	}
	if n := len(launches(t, log)); n != 4 {
		t.Fatalf("want 2 launches before and 2 after restart, got %d", n)
	}

	if err = b.RemoveAgent(ctx, "drop"); err != nil {
		t.Fatal(err)
	}
	if b.localRuntimes.Get("cmd.drop") != nil || b.localRuntimes.Get("cmd.keep") == nil {
		t.Fatal("removal must reap only its own child")
	}
	b.Close()
	b = commandBus(t, storage, true)
	if _, err = b.Agent("drop"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed agent resurrected: %v", err)
	}
	if n := len(launches(t, log)); n != 5 {
		t.Fatalf("removed agent's child was restarted: %d launches", n)
	}
	b.Close()

	// A withdrawn executable or workspace aborts startup; nothing is substituted.
	if err = os.Remove(script); err != nil {
		t.Fatal(err)
	}
	if b, err = openBus(ctx, func() Config {
		c := DefaultConfig()
		c.Storage = storage
		c.HealthInterval = 0
		c.AllowCommandACP = true
		return c
	}(), nil, &Registry{}); err == nil {
		b.Close()
		t.Fatal("missing executable accepted")
	}
}

func TestCommandACPPendingWorkBlocksRemoval(t *testing.T) {
	ctx := context.Background()
	script, _ := commandFixture(t)
	b := commandBus(t, t.TempDir(), true)
	defer b.Close()
	if _, err := b.RegisterBinding(ctx, "dev", "acp", "", "", "", "", t.TempDir(), []string{script}); err != nil {
		t.Fatal(err)
	}
	d, err := b.Send(ctx, "dev", "hold", "k")
	if err != nil {
		t.Fatal(err)
	}
	waitBindingState(t, b, d.ID, "accepted")
	if err = b.RemoveAgent(ctx, "dev"); !errors.Is(err, ErrConflict) {
		t.Fatalf("pending removal: %v", err)
	}
	if b.localRuntimes.Get("cmd.dev") == nil {
		t.Fatal("refused removal reaped the child")
	}
}

func TestCommandACPConcurrentRegisterRemoveShutdown(t *testing.T) {
	ctx := context.Background()
	script, _ := commandFixture(t)
	cwd := t.TempDir()
	b := commandBus(t, t.TempDir(), true)
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprintf("a%d", i)
			if _, err := b.RegisterBinding(ctx, id, "acp", "", "", "", "", cwd, []string{script}); err != nil {
				return
			} // shutdown may win
			_ = b.RemoveAgent(ctx, id)
		}()
	}
	b.Close()
	wg.Wait()
	for i := range 6 {
		if b.localRuntimes.Get(fmt.Sprintf("cmd.a%d", i)) != nil {
			t.Fatalf("child a%d survived shutdown", i)
		}
	}
}
