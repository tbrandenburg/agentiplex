package ahpinterop

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/microsoft/agent-host-protocol/clients/go/ahp"
	"github.com/microsoft/agent-host-protocol/clients/go/ahptypes"
	"github.com/microsoft/agent-host-protocol/clients/go/ahpws"
)

const directMarker = "native-pi-foundation-direct"
const daemonMarker = "native-pi-foundation-daemon"

// Only inference is scripted. All native runtime and delivery boundaries
// remain real and unchanged.
func piFixture(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("keyless inference received an authorization header")
			http.Error(w, "unexpected authorization", http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"object":"list","data":[{"id":"fixture-model","object":"model","owned_by":"fixture"}]}`)
		case "/v1/chat/completions":
			var body struct {
				Model    string `json:"model"`
				Stream   bool `json:"stream"`
				Messages []struct {
					Role    string          `json:"role"`
					Content json.RawMessage `json:"content"`
				} `json:"messages"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Model != "fixture-model" || !body.Stream {
				t.Error("unexpected Pi model request")
				http.Error(w, "unexpected request", http.StatusBadRequest)
				return
			}
			marker := ""
			for i := len(body.Messages) - 1; i >= 0; i-- {
				if body.Messages[i].Role != "user" {
					continue
				}
				text := string(body.Messages[i].Content)
				if strings.Contains(text, daemonMarker) {
					marker = daemonMarker
				} else if strings.Contains(text, directMarker) {
					marker = directMarker
				}
				break
			}
			if marker == "" {
				t.Error("unexpected inference prompt")
				http.Error(w, "unexpected prompt", http.StatusBadRequest)
				return
			}
			calls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			write := func(delta map[string]any, reason any) {
				raw, _ := json.Marshal(map[string]any{
					"id": "pi-foundation", "object": "chat.completion.chunk", "created": time.Now().Unix(),
					"model": "fixture-model", "choices": []any{map[string]any{
						"index": 0, "delta": delta, "finish_reason": reason,
					}},
				})
				fmt.Fprintf(w, "data: %s\n\n", raw)
			}
			write(map[string]any{"role": "assistant", "content": marker}, nil)
			write(map[string]any{}, "stop")
			fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func jsonFile(t *testing.T, path string, value any) {
	t.Helper()
	raw, err := json.MarshalIndent(value, "", "  ")
	check(t, err)
	check(t, os.WriteFile(path, raw, 0600))
}

func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	addr := l.Addr().String()
	check(t, l.Close())
	return addr
}

func startFoundationProcess(t *testing.T, ctx context.Context, logPath string, env []string, name string, args ...string) *exec.Cmd {
	t.Helper()
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	check(t, err)
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = log, log
	check(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = log.Close()
		if t.Failed() {
			raw, _ := os.ReadFile(logPath)
			if len(raw) > 4000 {
				raw = raw[len(raw)-4000:]
			}
			// Only synthetic data and no credential files in this gate.
			t.Logf("process diagnostic (%s): %s", filepath.Base(logPath), raw)
		}
	})
	return cmd
}

func waitNativeHost(t *testing.T, ctx context.Context, endpoint string) *ahp.Client {
	t.Helper()
	for {
		attempt, cancel := context.WithTimeout(ctx, 2*time.Second)
		transport, err := ahpws.Connect(attempt, endpoint)
		cancel()
		if err == nil {
			client, err := ahp.Connect(ctx, transport, ahp.DefaultConfig())
			check(t, err)
			t.Cleanup(func() {
				stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = client.Shutdown(stop)
			})
			return client
		}
		select {
		case <-ctx.Done():
			t.Fatal("ahpd WebSocket did not become ready")
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func assertNativeTurn(t *testing.T, ctx context.Context, client *ahp.Client, chat, id, marker string, count int) {
	t.Helper()
	wait(t, ctx, func() bool {
		state := snapshotChat(t, ctx, client, chat)
		for _, turn := range state.Turns {
			if turn.Id != id {
				continue
			}
			if turn.State != ahptypes.TurnStateComplete {
				t.Fatalf("native turn ended in %s", turn.State)
			}
			var output strings.Builder
			for _, part := range turn.ResponseParts {
				if text, ok := part.Value.(*ahptypes.MarkdownResponsePart); ok {
					output.WriteString(text.Content)
				}
			}
			if strings.TrimSpace(output.String()) != marker || len(state.Turns) != count ||
				state.ActiveTurn != nil || len(state.QueuedMessages) != 0 {
				t.Fatal("incorrect native output, turn cardinality or pending state")
			}
			return true
		}
		return false
	})
}

func TestAhpdPiNativeInference(t *testing.T) {
	mode := os.Getenv("AHPD_TEST_MODE")
	if mode == "" {
		t.Skip("requires dedicated ahpd/Pi gate")
	}
	if mode != "contract" && mode != "live" {
		t.Fatal("unknown AHPD_TEST_MODE")
	}
	bin := os.Getenv("AHPD_TEST_BIN")
	configHome := os.Getenv("AHPD_TEST_CONFIG_HOME")
	daemon := os.Getenv("AHPD_TEST_DAEMON")
	cli := os.Getenv("AHPD_TEST_CLI")
	for _, path := range []string{bin, configHome, daemon, cli} {
		if !filepath.IsAbs(path) {
			t.Fatal("absolute installed runtime and Agentiplex paths are required")
		}
	}
	root := t.TempDir()
	workspace, home := filepath.Join(root, "workspace"), filepath.Join(root, "home")
	check(t, os.Mkdir(workspace, 0700))
	check(t, os.Mkdir(home, 0700))
	model, endpoint := defaultKiloModel, kiloBase
	var calls *atomic.Int32
	if mode == "contract" {
		fixture, count := piFixture(t)
		calls = count
		model, endpoint = "fixture-model", fixture.URL+"/v1"
	} else {
		model = kiloModel(t)
	}
	address := freePort(t)
	_, port, err := net.SplitHostPort(address)
	check(t, err)
	var portNumber int
	_, err = fmt.Sscan(port, &portNumber)
	check(t, err)
	configDir := filepath.Join(configHome, "ahpd")
	check(t, os.MkdirAll(filepath.Join(configDir, "agents"), 0700))
	jsonFile(t, filepath.Join(configDir, "config.json"), map[string]any{
		"host": "127.0.0.1", "port": portNumber, "paths": []string{workspace},
		"plugins": []any{map[string]any{"name": "@ahpd/agent-pi", "options": map[string]any{
			"hostTools": false, "projectTrust": "deny", "sessionDir": filepath.Join(root, "pi-sessions"),
		}}},
	})
	jsonFile(t, filepath.Join(configDir, "agents", "reviewer.json"), map[string]any{
		"id": "reviewer", "engine": "pi", "owner": "host", "name": "Foundation reviewer",
		"model": "reviewer/"+model, "config": map[string]any{"baseUrl": endpoint, "hostTools": false, "projectTrust": "deny"},
	})
	// No provider credentials, GitHub tokens, user configuration or project extensions.
	env := []string{"PATH="+os.Getenv("PATH"), "HOME="+home, "XDG_CONFIG_HOME="+configHome,
		"PI_CODING_AGENT_DIR="+filepath.Join(root, "pi"), "LANG=C.UTF-8"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	startFoundationProcess(t, ctx, filepath.Join(root, "ahpd.log"), env, bin, "--config-file", filepath.Join(configDir, "config.json"))
	ready, stop := context.WithTimeout(ctx, 90*time.Second)
	operator := waitNativeHost(t, ready, "ws://"+address)
	stop()
	const operatorID = "foundation-operator"
	init, err := operator.Initialize(ctx, operatorID, []string{"1.0.0"}, nil)
	check(t, err)
	if init == nil || init.ProtocolVersion != "1.0.0" {
		t.Fatal("ahpd did not negotiate AHP 1.0.0")
	}
	t.Log("independent ahpd negotiated AHP 1.0.0")
	provider := "reviewer"
	session := "ahp-session:/foundation-reviewer"
	workspaceURI := (&url.URL{Scheme: "file", Path: workspace}).String()
	check(t, operator.Request(ctx, "createSession", ahptypes.CreateSessionParams{
		Channel: session, Provider: &provider, WorkingDirectories: []string{workspaceURI},
	}, nil))
	snap, _, err := operator.Subscribe(ctx, session)
	check(t, err)
	if snap.Snapshot == nil || snap.Snapshot.State.Session == nil || snap.Snapshot.State.Session.DefaultChat == nil {
		t.Fatal("external session did not expose a default chat")
	}
	chat := *snap.Snapshot.State.Session.DefaultChat
	check(t, operator.Unsubscribe(ctx, session))
	if !strings.HasPrefix(chat, "ahp-chat:") {
		t.Fatal("invalid default native chat URI")
	}
	_, sub := subscribeChat(t, ctx, operator, chat)
	start(t, ctx, operator, sub, operatorID, chat, "foundation-direct",
		"Without tools, reply with exactly "+directMarker, false)
	check(t, operator.Unsubscribe(ctx, chat))
	check(t, operator.Shutdown(ctx))
	observer := connect(t, ctx, "ws://"+address)
	initialize(t, ctx, observer, "foundation-observer")
	assertNativeTurn(t, ctx, observer, chat, "foundation-direct", directMarker, 1)
	t.Log("native Pi direct turn completed and was observed after disconnect without redispatch")

	apiAddr := freePort(t)
	configPath := filepath.Join(root, "agentiplex.yaml")
	config := fmt.Sprintf("server:\n  listen: %q\nbroker:\n  storage: %q\nobservability:\n  dashboard: false\nregistry:\n  health_interval: 0s\n  agents:\n    reviewer: {ahp_host: %q, ahp_chat: %q}\ndelivery:\n  timeout: 30s\n  retry_delay: 1s\n  task_poll_interval: 1s\n",
		apiAddr, filepath.Join(root, "jetstream"), "ws://"+address, chat)
	check(t, os.WriteFile(configPath, []byte(config), 0600))
	startFoundationProcess(t, ctx, filepath.Join(root, "daemon.log"), env, daemon, "--config", configPath)
	httpClient := &http.Client{Timeout: 2*time.Second}
	api := "http://"+apiAddr
	daemonReady, stop := context.WithTimeout(ctx, 45*time.Second)
	wait(t, daemonReady, func() bool {
		req, err := http.NewRequestWithContext(daemonReady, http.MethodGet, api+"/readyz", nil)
		check(t, err)
		res, err := httpClient.Do(req)
		if err != nil {
			return false
		}
		res.Body.Close()
		return res.StatusCode == http.StatusOK
	})
	stop()
	runCLI := func(args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(ctx, cli, append([]string{"--server", api}, args...)...)
		cmd.Env = env
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("Agentiplex CLI %s failed: %v", args[0], err)
		}
		return out
	}
	var receipt struct {
		ID string `json:"id"`
	}
	check(t, json.Unmarshal(runCLI("send", "reviewer", "Without tools, reply with exactly "+daemonMarker,
		"--idempotency-key", "foundation-daemon"), &receipt))
	if receipt.ID == "" {
		t.Fatal("missing durable delivery receipt")
	}
	var delivery struct {
		Protocol, State, TaskID, ContextID string
		Attempts int
	}
	wait(t, ctx, func() bool {
		check(t, json.Unmarshal(runCLI("messages", "status", receipt.ID), &delivery))
		switch delivery.State {
		case "failed", "uncertain", "input-required", "auth-required":
			t.Fatalf("daemon delivery ended in %s", delivery.State)
		}
		return delivery.State == "completed"
	})
	if delivery.Protocol != "ahp" || delivery.ContextID != chat || delivery.TaskID == "" || delivery.Attempts != 1 {
		t.Fatal("incorrect durable native execution reference")
	}
	assertNativeTurn(t, ctx, observer, chat, delivery.TaskID, daemonMarker, 2)
	if calls != nil && calls.Load() != 2 {
		t.Fatalf("expected exactly two actual Pi inference requests, got %d", calls.Load())
	}
	t.Logf("real daemon/CLI completed exact native Pi turn, model=%s, mode=%s", model, mode)
}
