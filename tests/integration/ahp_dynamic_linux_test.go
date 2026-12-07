//go:build linux

package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/microsoft/agent-host-protocol/clients/go/ahp"
	"github.com/microsoft/agent-host-protocol/clients/go/ahptypes"
	"github.com/microsoft/agent-host-protocol/clients/go/ahpws"
	"github.com/tbrandenburg/agentiplex/core"
)

// Same independent upstream host as TestDaemonNativeAHP; the daemon starts
// with no static AHP agents and binds an existing chat through the CLI.
func TestDaemonDynamicAHPRegistration(t *testing.T) {
	if os.Getenv("AGENTIPLEX_LIVE_AHP") != "1" {
		t.Skip("requires dedicated native AHP workflow")
	}
	host, workspace := os.Getenv("AHP_TEST_URL"), os.Getenv("AHP_TEST_WORKSPACE")
	if host == "" || !filepath.IsAbs(workspace) {
		t.Fatal("live AHP host and workspace required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	wire, err := ahpws.Connect(ctx, host)
	check(err)
	op, err := ahp.Connect(ctx, wire, ahp.DefaultConfig())
	check(err)
	defer func() {
		stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = op.Shutdown(stop)
	}()
	_, err = op.Initialize(ctx, "agentiplex-dynamic-test-operator", []string{"1.0.0"}, nil)
	check(err)
	id := fmt.Sprint(time.Now().UnixNano())
	session, chat := "ahp-session:/agentiplex-dynamic-"+id, "ahp-chat:/agentiplex-dynamic-"+id
	check(op.Request(ctx, "createSession", ahptypes.CreateSessionParams{
		Channel: session, WorkingDirectories: []string{(&url.URL{Scheme: "file", Path: workspace}).String()},
	}, nil))
	check(op.Request(ctx, "createChat", ahptypes.CreateChatParams{Channel: session, Chat: chat}, nil))
	turns := func() int {
		t.Helper()
		s, _, err := op.Subscribe(ctx, chat)
		check(err)
		if s.Snapshot == nil || s.Snapshot.State.Chat == nil {
			t.Fatal("native chat missing")
		}
		check(op.Unsubscribe(ctx, chat))
		return len(s.Snapshot.State.Chat.Turns)
	}
	dir := t.TempDir()
	bin, cli := filepath.Join(dir, "agentiplexd"), filepath.Join(dir, "agentiplex")
	for _, build := range []struct{ path, pkg string }{{bin, "agentiplexd"}, {cli, "agentiplex"}} {
		if out, err := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-o", build.path, "github.com/tbrandenburg/agentiplex/cmd/"+build.pkg).CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", build.pkg, err, out)
		}
	}
	configPath := filepath.Join(dir, "config.yaml")
	check(os.WriteFile(configPath, []byte(fmt.Sprintf("server:\n  listen: '127.0.0.1:0'\nbroker:\n  storage: %q\nobservability:\n  dashboard: false\nregistry:\n  health_interval: 0s\ndelivery:\n  timeout: 8s\n  retry_delay: 1s\n  task_poll_interval: 1s\n", filepath.Join(dir, "data"))), 0600))
	api, cmd := startDaemon(t, bin, configPath)
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	run := func(args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, cli, append([]string{"--server", api}, args...)...).CombinedOutput()
	}
	if out, err := run("register", "reviewer", "ahp", host, "--chat", "ahp-chat:/missing-chat"); err == nil {
		t.Fatalf("missing chat accepted: %s", out)
	}
	if out, err := run("register", "reviewer", "ahp", host, "--chat", chat); err != nil {
		t.Fatalf("register: %v %s", err, out)
	}
	if out, err := run("register", "reviewer", "ahp", host, "--chat", chat); err == nil {
		t.Fatalf("duplicate accepted: %s", out)
	}
	send := func(key string) core.Delivery {
		t.Helper()
		out, err := run("send", "reviewer", "[AHP-TEST v1]\nRespond exactly with JSON: \"dynamic ok\"\n[/AHP-TEST]", "--idempotency-key", key)
		if err != nil {
			t.Fatalf("send: %v %s", err, out)
		}
		var receipt core.Delivery
		check(json.Unmarshal(out, &receipt))
		if out, err = run("messages", "wait", receipt.ID, "--json"); err != nil {
			t.Fatalf("wait: %v %s", err, out)
		}
		var d core.Delivery
		check(json.Unmarshal(out, &d))
		return d
	}
	d := send("dyn-1")
	if d.State != "completed" || d.TaskID == "" || d.ContextID != chat || turns() != 1 {
		t.Fatalf("native delivery: %+v turns=%d", d, turns())
	}
	agents := func() []core.Agent {
		t.Helper()
		var out []core.Agent
		if code := call(t, "GET", api+"/api/v1/agents", nil, &out); code != 200 {
			t.Fatal(code)
		}
		return out
	}
	before := agents()
	check(cmd.Process.Kill())
	_ = cmd.Wait()
	api, cmd = startDaemon(t, bin, configPath)
	after := agents()
	if len(after) != 1 || len(before) != 1 || after[0].Endpoint != before[0].Endpoint || after[0].Capacity != before[0].Capacity || turns() != 1 {
		t.Fatalf("dynamic binding changed on restart: %+v %+v", before, after)
	}
	if again := send("dyn-1"); again.ID != d.ID || again.TaskID != d.TaskID || turns() != 1 {
		t.Fatalf("restart replayed work: %+v", again)
	}
	if out, err := run("agents", "remove", "reviewer"); err != nil {
		t.Fatalf("remove: %v %s", err, out)
	}
	check(cmd.Process.Kill())
	_ = cmd.Wait()
	api, cmd = startDaemon(t, bin, configPath)
	if got := agents(); len(got) != 0 || turns() != 1 {
		t.Fatalf("removed binding recreated or chat changed: %+v", got)
	}
}
