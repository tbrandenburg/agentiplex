//go:build linux

package integration_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tbrandenburg/agentiplex/core"
)

func TestDaemonCommandACPLifecycle(t *testing.T) {
	dir := t.TempDir()
	bin, cli := filepath.Join(dir, "agentiplexd"), filepath.Join(dir, "agentiplex")
	for _, build := range []struct{ path, pkg string }{{bin, "agentiplexd"}, {cli, "agentiplex"}} {
		if out, err := exec.Command("go", "build", "-o", build.path, "github.com/tbrandenburg/agentiplex/cmd/"+build.pkg).CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", build.pkg, err, out)
		}
	}
	fixture, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(dir, "transcript")
	t.Setenv("ACP_TEST_PRIVATE", "must-not-inherit")
	t.Setenv("AGENTIPLEX_OPERATOR_TOKEN", "must-not-inherit")
	for _, id := range []string{"dev", "dev2", "busy", "interrupted"} {
		if err := os.Mkdir(filepath.Join(dir, id), 0700); err != nil {
			t.Fatal(err)
		}
	}
	command := []string{fixture, "-test.run=^TestDaemonACPFixture$", "--", "transcript=" + transcript, "agentiplex-daemon-acp-fixture"}
	configPath := filepath.Join(dir, "config.yaml")
	config := func(allow bool, listen string) {
		raw := fmt.Sprintf("server:\n  listen: %q\n  trusted_network: %v\nbroker:\n  storage: %q\nobservability:\n  dashboard: false\nregistry:\n  allow_command_registration: %v\n  health_interval: 0s\ndelivery:\n  timeout: 4s\n  retry_delay: 1s\n  task_poll_interval: 1s\n", listen, !strings.HasPrefix(listen, "127."), filepath.Join(dir, "data"), allow)
		if err := os.WriteFile(configPath, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var api string
	var daemon *exec.Cmd
	start := func(allow bool) {
		config(allow, "127.0.0.1:0")
		api, daemon = startDaemon(t, bin, configPath)
	}
	kill := func() { _ = daemon.Process.Kill(); _ = daemon.Wait() }
	t.Cleanup(func() {
		if daemon != nil {
			kill()
		}
	})
	run := func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, cli, append([]string{"--server", api}, args...)...).CombinedOutput()
		return string(out), err
	}
	register := func(id, cwd string) (string, error) {
		return run(append([]string{"register", id, "acp", "--cwd", filepath.Join(dir, cwd), "--"}, command...)...)
	}
	pids := func() []int {
		var out []int
		for _, m := range regexp.MustCompile(`(?m)^pid (\d+)$`).FindAllStringSubmatch(acpTranscript(t, transcript), -1) {
			n, _ := strconv.Atoi(m[1])
			out = append(out, n)
		}
		return out
	}
	count := func(sub string) int { return strings.Count(acpTranscript(t, transcript), sub) }

	// Disabled by default: refused, nothing started.
	start(false)
	if out, err := register("dev", "dev"); err == nil || !strings.Contains(out, "HTTP 403") {
		t.Fatalf("disabled mode: %v\n%s", err, out)
	}
	kill()
	if len(pids()) != 0 {
		t.Fatal("disabled registration started a process")
	}

	// Opt-in without any ACP declaration.
	start(true)
	for name, in := range map[string]map[string]any{
		"runtime and command": {"id": "x", "protocol": "acp", "runtime": "local", "cwd": dir, "command": command},
		"url and command":     {"id": "x", "protocol": "acp", "url": "http://127.0.0.1:1", "cwd": dir, "command": command},
		"a2a command":         {"id": "x", "protocol": "a2a", "cwd": dir, "command": command},
		"missing executable":  {"id": "x", "protocol": "acp", "cwd": dir, "command": []string{filepath.Join(dir, "nope")}},
		"missing cwd":         {"id": "x", "protocol": "acp", "cwd": filepath.Join(dir, "missing"), "command": command},
	} {
		if code := call(t, "POST", api+"/api/v1/agents", in, nil); code != 400 {
			t.Errorf("%s: HTTP %d", name, code)
		}
	}
	if out, err := run("register", "x", "acp", "--cwd", dir, "--"); err == nil {
		t.Fatalf("empty command accepted: %s", out)
	}
	if len(pids()) != 0 {
		t.Fatalf("rejected requests started a process: %v", pids())
	}

	if out, err := register("dev", "dev"); err != nil {
		t.Fatalf("register: %v\n%s", err, out)
	}
	var dev core.Agent
	if code := call(t, "GET", api+"/api/v1/agents/dev", nil, &dev); code != 200 || dev.ACP == nil || dev.ACP.Blocked != "" || len(dev.ACP.Command) != len(command) || dev.ACP.Command[0] != fixture || dev.Reachability != "reachable" {
		t.Fatalf("get: %d %+v", code, dev)
	}
	if out, err := run("send", "dev", "hello", "--wait"); err != nil || !strings.Contains(out, "fixture hello") {
		t.Fatalf("send: %v\n%s", err, out)
	}
	if out, err := register("dev2", "dev2"); err != nil {
		t.Fatalf("second: %v\n%s", err, out)
	}
	if len(pids()) != 2 || count("new ") != 2 {
		t.Fatalf("want two dedicated processes and sessions: %s", acpTranscript(t, transcript))
	}
	if out, err := run("send", "dev", "still", "--wait"); err != nil || !strings.Contains(out, "fixture still") {
		t.Fatalf("first agent after second registration: %v\n%s", err, out)
	}
	if strings.Contains(acpTranscript(t, transcript), "unexpected secret") {
		t.Fatal("child inherited secrets")
	}

	// Concurrent duplicate IDs: exactly one process.
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := register("race", "dev2"); err == nil {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if wins != 1 || len(pids()) != 3 {
		t.Fatalf("duplicate race: wins=%d pids=%v", wins, pids())
	}
	if out, err := run("agents", "remove", "race"); err != nil {
		t.Fatalf("remove race: %v\n%s", err, out)
	}

	// Pending work blocks removal; an ambiguous session/new keeps a blocked intent and reaps its child.
	if out, err := register("busy", "busy"); err != nil {
		t.Fatalf("register busy: %v\n%s", err, out)
	}
	var held core.Delivery
	if code := call(t, "POST", api+"/api/v1/messages", map[string]string{"target": "busy", "text": "hold", "idempotencyKey": "held"}, &held); code != 202 {
		t.Fatalf("admission: %d", code)
	}
	acpEventually(t, "accepted prompt", func() bool {
		var d core.Delivery
		call(t, "GET", api+"/api/v1/deliveries/"+held.ID, nil, &d)
		return d.State == "accepted" && strings.Contains(acpTranscript(t, transcript), " hold\n")
	})
	if out, err := run("agents", "remove", "busy"); err == nil {
		t.Fatalf("pending removal accepted: %s", out)
	}
	if out, err := register("interrupted", "interrupted"); err == nil {
		t.Fatalf("ambiguous create reported success: %s", out)
	}
	all := pids()
	acpEventually(t, "interrupted child reaped", func() bool { return acpStopped(all[len(all)-1]) })
	var blocked core.Agent
	if code := call(t, "GET", api+"/api/v1/agents/interrupted", nil, &blocked); code != 200 || blocked.ACP == nil || blocked.ACP.Blocked == "" || blocked.Endpoint != "" {
		t.Fatalf("intent lost: %d %+v", code, blocked)
	}
	before := len(pids())
	sessions := count("new ")
	devNative := dev.Endpoint

	// SIGKILL: only the unblocked idle agent is restored, by session/load of the exact session.
	kill()
	start(true)
	var after core.Agent
	call(t, "GET", api+"/api/v1/agents/dev", nil, &after)
	if after.Endpoint != devNative || after.Reachability != "reachable" || after.ACP.Blocked != "" {
		t.Fatalf("not restored: %+v", after)
	}
	if count("new ") != sessions || count("load ") < 1 || count(" hold\n") != 1 {
		t.Fatalf("recreated or replayed: %s", acpTranscript(t, transcript))
	}
	if n := len(pids()); n != before+2 {
		t.Fatalf("unexpected restart processes: before=%d after=%d", before, n)
	}
	acpEventually(t, "quarantined held agent", func() bool {
		var a core.Agent
		call(t, "GET", api+"/api/v1/agents/busy", nil, &a)
		return a.ACP != nil && a.ACP.Blocked != ""
	})
	if out, err := run("send", "dev", "after-restart", "--wait"); err != nil || !strings.Contains(out, "fixture after-restart") {
		t.Fatalf("restored send: %v\n%s", err, out)
	}

	// Idle removal reaps only its child and persists across restart.
	if out, err := run("agents", "remove", "dev2"); err != nil {
		t.Fatalf("remove idle: %v\n%s", err, out)
	}
	if out, err := run("send", "dev", "other-still-works", "--wait"); err != nil || !strings.Contains(out, "fixture other-still-works") {
		t.Fatalf("unrelated agent disrupted: %v\n%s", err, out)
	}
	kill()
	n := len(pids())
	start(true)
	if code := call(t, "GET", api+"/api/v1/agents/dev2", nil, nil); code != 404 {
		t.Fatalf("removed agent resurrected: %d", code)
	}
	if len(pids()) != n+1 {
		t.Fatalf("removed or blocked agents were started: %d -> %d", n, len(pids()))
	}
	kill()

	// Persisted command-backed bindings are refused without the opt-in; nothing is started.
	config(false, "127.0.0.1:0")
	n = len(pids())
	if out, err := exec.Command(bin, "--config", configPath).CombinedOutput(); err == nil || !strings.Contains(string(out), "requires command registration") {
		t.Fatalf("opt-in withdrawn: %v\n%s", err, out)
	}
	if len(pids()) != n {
		t.Fatal("refused startup spawned a process")
	}
	daemon = nil
}

func TestDaemonRefusesCommandRegistrationOnOpenListener(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "agentiplexd")
	if out, err := exec.Command("go", "build", "-o", bin, "github.com/tbrandenburg/agentiplex/cmd/agentiplexd").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	cfg := filepath.Join(dir, "config.yaml")
	raw := fmt.Sprintf("server:\n  listen: '0.0.0.0:0'\n  trusted_network: true\nbroker:\n  storage: %q\nobservability:\n  dashboard: false\nregistry:\n  allow_command_registration: true\n", filepath.Join(dir, "data"))
	if err := os.WriteFile(cfg, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--config", cfg).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "allow_command_registration") {
		t.Fatalf("open listener accepted: %v\n%s", err, out)
	}
}
