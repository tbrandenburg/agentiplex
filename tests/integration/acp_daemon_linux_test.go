//go:build linux

package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tbrandenburg/agentiplex/core"
)

// A wire-level subprocess with an append-only test transcript. It holds a
// prompt or session/new on demand so the test can kill the actual daemon.
func TestDaemonACPFixture(t *testing.T) {
	if len(os.Args) == 0 || os.Args[len(os.Args)-1] != "agentiplex-daemon-acp-fixture" {
		return
	}
	path := os.Getenv("ACP_TEST_TRANSCRIPT")
	for _, arg := range os.Args {
		if v, ok := strings.CutPrefix(arg, "transcript="); ok {
			path = v
		}
	} // command-backed agents receive no environment
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		os.Exit(2)
	}
	record := func(s string) {
		if _, err := fmt.Fprintln(f, s); err != nil {
			os.Exit(2)
		}
		if err := f.Sync(); err != nil {
			os.Exit(2)
		}
	}
	record(fmt.Sprintf("pid %d", os.Getpid()))
	if os.Getenv("AGENTIPLEX_OPERATOR_TOKEN") != "" || os.Getenv("ACP_TEST_PRIVATE") != "" {
		record("unexpected secret")
		os.Exit(2)
	}
	dec, enc := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	type request struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Cwd       string `json:"cwd"`
			SessionID string `json:"sessionId"`
			Prompt    []struct {
				Text string `json:"text"`
			} `json:"prompt"`
		} `json:"params"`
	}
	reply := func(id json.RawMessage, result any) {
		if err := enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result}); err != nil {
			os.Exit(2)
		}
	}
	sessions := map[string]bool{}
	for {
		var q request
		if err := dec.Decode(&q); err != nil {
			os.Exit(0)
		}
		switch q.Method {
		case "initialize":
			reply(q.ID, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"loadSession": true}, "authMethods": []any{}})
		case "session/new":
			id := fmt.Sprintf("%d-%s", os.Getpid(), filepath.Base(q.Params.Cwd))
			record("new " + id)
			if filepath.Base(q.Params.Cwd) == "interrupted" {
				continue
			}
			sessions[id] = true
			reply(q.ID, map[string]any{"sessionId": id})
		case "session/load":
			id := q.Params.SessionID
			record("load " + id)
			sessions[id] = true
			reply(q.ID, map[string]any{})
		case "session/prompt":
			id := q.Params.SessionID
			if !sessions[id] || len(q.Params.Prompt) == 0 {
				os.Exit(2)
			}
			text := q.Params.Prompt[0].Text
			record("prompt " + id + " " + text)
			if text == "hold" {
				continue
			}
			if err := enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": id, "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "fixture " + text}}}}); err != nil {
				os.Exit(2)
			}
			reply(q.ID, map[string]any{"stopReason": "end_turn"})
		default:
			if len(q.ID) > 0 {
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": q.ID, "error": map[string]any{"code": -32601, "message": "method not found"}})
			}
		}
	}
}

func acpEventually(t *testing.T, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func acpTranscript(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func acpStopped(pid int) bool {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if os.IsNotExist(err) {
		return true
	}
	// A zombie has exited and cannot execute another prompt.
	if err != nil {
		return false
	}
	i := strings.LastIndex(string(raw), ") ")
	return i >= 0 && len(raw) > i+2 && raw[i+2] == 'Z'
}

func TestDaemonACPConfiguredRestart(t *testing.T) {
	dir := t.TempDir()
	bin, cli := filepath.Join(dir, "agentiplexd"), filepath.Join(dir, "agentiplex")
	for _, build := range []struct{ path, pkg string }{{bin, "agentiplexd"}, {cli, "agentiplex"}} {
		if out, err := exec.Command("go", "build", "-o", build.path, "github.com/tbrandenburg/agentiplex/cmd/"+build.pkg).CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", build.pkg, err, out)
		}
	}
	// Go test may invoke the fixture through a relative executable path.
	fixture, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(dir, "transcript")
	t.Setenv("ACP_TEST_TRANSCRIPT", transcript)
	t.Setenv("ACP_TEST_PRIVATE", "must-not-inherit")
	t.Setenv("AGENTIPLEX_OPERATOR_TOKEN", "must-not-inherit")
	arch := &agentService{}
	arch.start(t, false)
	defer arch.stop()
	for _, id := range []string{"lead", "expert", "critic", "interrupted"} {
		if err := os.Mkdir(filepath.Join(dir, id), 0700); err != nil {
			t.Fatal(err)
		}
	}
	configPath := filepath.Join(dir, "config.yaml")
	config := func(interrupted bool) string {
		raw := fmt.Sprintf("server:\n  listen: '127.0.0.1:0'\nbroker:\n  storage: %q\nobservability:\n  dashboard: false\nruntimes:\n  local:\n    protocol: acp\n    command: [%q, '-test.run=^TestDaemonACPFixture$', '--', 'agentiplex-daemon-acp-fixture']\n    pass_env: [ACP_TEST_TRANSCRIPT]\nregistry:\n  health_interval: 0s\n  agents:\n    architect: {url: %q}\n", filepath.Join(dir, "data"), fixture, arch.URL())
		for _, id := range []string{"lead", "expert", "critic"} {
			raw += fmt.Sprintf("    %s: {runtime: local, cwd: %q}\n", id, filepath.Join(dir, id))
		}
		if interrupted {
			raw += fmt.Sprintf("    interrupted: {runtime: local, cwd: %q}\n", filepath.Join(dir, "interrupted"))
		}
		raw += "delivery:\n  timeout: 4s\n  retry_delay: 1s\n  task_poll_interval: 1s\n  max_attempts: 3\n"
		if err := os.WriteFile(configPath, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		return configPath
	}
	api, cmd := startDaemon(t, bin, config(false))
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	var roster []core.Agent
	if code := call(t, "GET", api+"/api/v1/agents", nil, &roster); code != 200 || len(roster) != 4 {
		t.Fatalf("roster: %d %+v", code, roster)
	}
	bindings := map[string]string{}
	for _, a := range roster {
		if a.ID != "architect" && (a.Protocol != "acp" || a.ACP == nil || a.ACP.Blocked != "" || a.Endpoint == "") {
			t.Fatalf("invalid binding: %+v", a)
		}
		bindings[a.ID] = a.Endpoint
	}
	for _, id := range []string{"lead", "expert", "critic", "architect"} {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		out, err := exec.CommandContext(ctx, cli, "--server", api, "send", id, "hello-"+id, "--wait").CombinedOutput()
		cancel()
		if err != nil || !strings.Contains(string(out), "hello-"+id) {
			t.Fatalf("CLI %s: %v\n%s", id, err, out)
		}
	}
	var held core.Delivery
	if code := call(t, "POST", api+"/api/v1/messages", map[string]string{"target": "lead", "text": "hold", "idempotencyKey": "held"}, &held); code != 202 {
		t.Fatalf("admission: %d", code)
	}
	acpEventually(t, "accepted prompt", func() bool {
		var d core.Delivery
		call(t, "GET", api+"/api/v1/deliveries/"+held.ID, nil, &d)
		return d.State == "accepted" && strings.Contains(acpTranscript(t, transcript), " hold\n")
	})
	raw := acpTranscript(t, transcript)
	if strings.Count(raw, "pid ") != 1 || strings.Count(raw, "new ") != 3 {
		t.Fatalf("expected one runtime and three sessions: %s", raw)
	}
	pid, err := strconv.Atoi(strings.TrimPrefix(strings.Split(raw, "\n")[0], "pid "))
	if err != nil {
		t.Fatal(err)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	acpEventually(t, "old runtime exit", func() bool { return acpStopped(pid) })

	api, cmd = startDaemon(t, bin, config(false))
	acpEventually(t, "uncertain old delivery", func() bool {
		var d core.Delivery
		call(t, "GET", api+"/api/v1/deliveries/"+held.ID, nil, &d)
		return d.State == "uncertain"
	})
	roster = nil
	call(t, "GET", api+"/api/v1/agents", nil, &roster)
	for _, a := range roster {
		if a.Endpoint != bindings[a.ID] {
			t.Fatalf("binding silently replaced: %+v", a)
		}
		if a.ID == "lead" && (a.ACP == nil || a.ACP.Blocked == "" || a.Reachability != "unreachable") {
			t.Fatalf("lead not quarantined: %+v", a)
		}
	}
	raw = acpTranscript(t, transcript)
	if strings.Count(raw, "new ") != 3 || strings.Count(raw, "load ") != 2 || strings.Count(raw, " hold\n") != 1 {
		t.Fatalf("replayed/recreated work: %s", raw)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	out, err := exec.CommandContext(ctx, cli, "--server", api, "send", "expert", "after-restart", "--wait").CombinedOutput()
	cancel()
	if err != nil || !strings.Contains(string(out), "fixture after-restart") {
		t.Fatalf("recovered CLI: %v\n%s", err, out)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	// A timed-out session/new must leave a durable intent. Reopening the
	// same declaration does not send session/new again.
	failed := exec.Command(bin, "--config", config(true))
	out, err = failed.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "intent retained") {
		t.Fatalf("ambiguous create: %v\n%s", err, out)
	}
	api, cmd = startDaemon(t, bin, config(true))
	var interrupted core.Agent
	if code := call(t, "GET", api+"/api/v1/agents/interrupted", nil, &interrupted); code != 200 || interrupted.ACP == nil || interrupted.ACP.Blocked == "" || interrupted.Endpoint != "" {
		t.Fatalf("lost provisioning intent: %d %+v", code, interrupted)
	}
	raw = acpTranscript(t, transcript)
	if strings.Count(raw, "new ") != 4 || strings.Count(raw, "-interrupted\n") != 1 || strings.Contains(raw, "unexpected secret") {
		t.Fatalf("unexpected runtime transcript: %s", raw)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	// A persisted binding may not be retargeted by editing cwd.
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(data), fmt.Sprintf("lead: {runtime: local, cwd: %q}", filepath.Join(dir, "lead")), fmt.Sprintf("lead: {runtime: local, cwd: %q}", filepath.Join(dir, "expert")), 1)
	if changed == string(data) {
		t.Fatal("retarget fixture did not change")
	}
	if err = os.WriteFile(configPath, []byte(changed), 0600); err != nil {
		t.Fatal(err)
	}
	out, err = exec.Command(bin, "--config", configPath).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "refusing to retarget") {
		t.Fatalf("retarget accepted: %v\n%s", err, out)
	}
	if acpTranscript(t, transcript) != raw {
		t.Fatal("retarget validation started a runtime")
	}
}

func TestDaemonACPDynamicRegistration(t *testing.T) {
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
	t.Setenv("ACP_TEST_TRANSCRIPT", transcript)
	for _, id := range []string{"lead", "writer", "gone", "held", "interrupted"} {
		if err := os.Mkdir(filepath.Join(dir, id), 0700); err != nil {
			t.Fatal(err)
		}
	}
	configPath := filepath.Join(dir, "config.yaml")
	raw := fmt.Sprintf("server:\n  listen: '127.0.0.1:0'\nbroker:\n  storage: %q\nobservability:\n  dashboard: false\nruntimes:\n  local:\n    protocol: acp\n    command: [%q, '-test.run=^TestDaemonACPFixture$', '--', 'agentiplex-daemon-acp-fixture']\n    pass_env: [ACP_TEST_TRANSCRIPT]\nregistry:\n  health_interval: 0s\n  agents:\n    lead: {runtime: local, cwd: %q}\ndelivery:\n  timeout: 4s\n  retry_delay: 1s\n  task_poll_interval: 1s\n  max_attempts: 3\n", filepath.Join(dir, "data"), fixture, filepath.Join(dir, "lead"))
	if err = os.WriteFile(configPath, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	api, cmd := startDaemon(t, bin, configPath)
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	run := func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, cli, append([]string{"--server", api}, args...)...).CombinedOutput()
		return string(out), err
	}
	sessions := func() int { return strings.Count(acpTranscript(t, transcript), "new ") }
	if sessions() != 1 {
		t.Fatalf("expected the static session only: %s", acpTranscript(t, transcript))
	}
	// Rejections create no native session.
	for name, args := range map[string][]string{
		"duplicate":       {"register", "lead", "acp", "local", "--cwd", filepath.Join(dir, "writer")},
		"unknown runtime": {"register", "x", "acp", "nope", "--cwd", filepath.Join(dir, "writer")},
		"bad cwd":         {"register", "x", "acp", "local", "--cwd", filepath.Join(dir, "missing")},
		"relative cwd":    {"register", "x", "acp", "local", "--cwd", "writer"},
		"mixed":           {"register", "x", "acp", "local", "--cwd", filepath.Join(dir, "writer"), "--chat", "ahp-chat:/c"},
	} {
		if out, err := run(args...); err == nil {
			t.Fatalf("%s accepted: %s", name, out)
		}
	}
	if sessions() != 1 {
		t.Fatalf("rejected registration created a session: %s", acpTranscript(t, transcript))
	}
	if out, err := run("register", "writer", "acp", "local", "--cwd", filepath.Join(dir, "writer")); err != nil {
		t.Fatalf("register: %v\n%s", err, out)
	}
	if out, err := run("register", "gone", "acp", "local", "--cwd", filepath.Join(dir, "gone")); err != nil {
		t.Fatalf("register: %v\n%s", err, out)
	}
	if out, err := run("send", "writer", "hello", "--wait"); err != nil || !strings.Contains(out, "fixture hello") {
		t.Fatalf("send: %v\n%s", err, out)
	}
	if out, err := run("send", "lead", "still-here", "--wait"); err != nil || !strings.Contains(out, "fixture still-here") {
		t.Fatalf("static agent: %v\n%s", err, out)
	}
	if out, err := run("agents", "remove", "gone"); err != nil {
		t.Fatalf("idle removal: %v\n%s", err, out)
	}
	if out, err := run("register", "held", "acp", "local", "--cwd", filepath.Join(dir, "held")); err != nil {
		t.Fatalf("register: %v\n%s", err, out)
	}
	var held core.Delivery
	if code := call(t, "POST", api+"/api/v1/messages", map[string]string{"target": "held", "text": "hold", "idempotencyKey": "held"}, &held); code != 202 {
		t.Fatalf("admission: %d", code)
	}
	acpEventually(t, "accepted prompt", func() bool {
		var d core.Delivery
		call(t, "GET", api+"/api/v1/deliveries/"+held.ID, nil, &d)
		return d.State == "accepted" && strings.Contains(acpTranscript(t, transcript), " hold\n")
	})
	if out, err := run("agents", "remove", "held"); err == nil {
		t.Fatalf("pending removal accepted: %s", out)
	}
	// An ambiguous session/new leaves a durable blocked intent.
	if out, err := run("register", "interrupted", "acp", "local", "--cwd", filepath.Join(dir, "interrupted")); err == nil {
		t.Fatalf("ambiguous create: %v\n%s", err, out)
	}
	before := sessions()
	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	api, cmd = startDaemon(t, bin, configPath)
	var roster []core.Agent
	call(t, "GET", api+"/api/v1/agents", nil, &roster)
	state := map[string]core.Agent{}
	for _, a := range roster {
		state[a.ID] = a
	}
	if _, ok := state["gone"]; ok || len(roster) != 4 {
		t.Fatalf("removed binding returned or roster wrong: %+v", roster)
	}
	if a := state["writer"]; a.ACP == nil || a.ACP.Blocked != "" || a.Reachability != "reachable" {
		t.Fatalf("writer not restored: %+v", a)
	}
	if a := state["interrupted"]; a.ACP == nil || a.ACP.Blocked == "" || a.Endpoint != "" {
		t.Fatalf("intent lost: %+v", a)
	}
	acpEventually(t, "quarantined held session", func() bool {
		var a core.Agent
		call(t, "GET", api+"/api/v1/agents/held", nil, &a)
		return a.ACP != nil && a.ACP.Blocked != ""
	})
	log := acpTranscript(t, transcript)
	if sessions() != before || strings.Count(log, " hold\n") != 1 || strings.Count(log, "load ") != 2 {
		t.Fatalf("recreated or replayed: %s", log)
	}
	if out, err := run("send", "writer", "after-restart", "--wait"); err != nil || !strings.Contains(out, "fixture after-restart") {
		t.Fatalf("restored send: %v\n%s", err, out)
	}
}
