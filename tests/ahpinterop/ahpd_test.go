package ahpinterop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
const handoverKey = "native-pi-foundation-handover"
const handoverText = "native Pi review approved"
const mcpTool = "mcp"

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
				Stream   bool   `json:"stream"`
				Tools    []struct{ Function struct{ Name string } }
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
			lastUser := -1
			for i := len(body.Messages) - 1; i >= 0; i-- {
				if body.Messages[i].Role != "user" {
					continue
				}
				lastUser = i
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
			if marker == daemonMarker {
				results := 0
				for _, message := range body.Messages[lastUser+1:] {
					if message.Role == "tool" {
						results++
					}
				}
				if results < 2 {
					name := "put_state"
					args := map[string]any{"namespace": "pi-foundation", "key": "verdict", "value": "approved", "revision": 0}
					if results == 1 {
						name = "send_message"
						args = map[string]any{"target": "architect", "text": handoverText, "idempotencyKey": handoverKey}
					}
					available := false
					for _, tool := range body.Tools {
						if tool.Function.Name == mcpTool {
							available = true
						}
					}
					if !available {
						t.Error("native Pi model did not receive installed MCP extension tool")
						http.Error(w, "required tool not exposed", http.StatusBadRequest)
						return
					}
					raw, _ := json.Marshal(map[string]any{"server": "agentiplex", "tool": name, "args": args})
					write(map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{
						"index": 0, "id": fmt.Sprintf("foundation-call-%d", results), "type": "function",
						"function": map[string]string{"name": mcpTool, "arguments": string(raw)},
					}}}, nil)
					write(map[string]any{}, "tool_calls")
					fmt.Fprint(w, "data: [DONE]\n\n")
					return
				}
				if results != 2 {
					t.Error("unexpected number of native MCP tool results")
				}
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

// The pattern accepts only test-authored categories, numbers and booleans.
// No model outputs, provider bodies, arguments, credentials or URLs.
var architectDiagnostic = regexp.MustCompile(`^(invalid Kilo architect completion: json=(true|false) choices=[0-9]{1,6} provider_error=(true|false)|invalid assistant message: json=(true|false) assistant_role=(true|false)|invalid model arguments for (discover_agents|put_state|send_message|get_state): json=(true|false) object=(true|false) fields=[0-9]{1,6}|Kilo architect HTTP [0-9]{3} after activation|required MCP schema missing: (discover_agents|put_state|send_message|get_state)|architect MCP (discover_agents|put_state|send_message|get_state) failed|unexpected live architect phase|cannot encode inference request|cannot construct inference request|Kilo architect transport failed|architect stopped before verified collaboration or wrong final marker|incomplete architect tool call|unexpected architect tool identity or order|mixed actors not discovered|requirement write failed|wrong architect receipt|invalid actual verdict|architect inference budget exhausted)$`)

func startFoundationProcess(t *testing.T, ctx context.Context, logPath string, env []string, name string, args ...string) *exec.Cmd {
	t.Helper()
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	check(t, err)
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	cmd.Dir = filepath.Dir(logPath)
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
			// The test-only architect emits fixed errors and bounded shape diagnostics.
			// Match only the exact allowlisted forms, never arbitrary log contents.
			if filepath.Base(logPath) == "receiver.log" {
				for _, line := range strings.Split(string(raw), "\n") {
					_, detail, ok := strings.Cut(line, "live architect: ")
					if ok && architectDiagnostic.MatchString(detail) {
						t.Logf("architect diagnostic: %s", detail)
					}
				}
			}
			// Log categories only, not arbitrary runtime text, prompts or tokens.
			lower := strings.ToLower(string(raw))
			for _, category := range []string{"mcp", "certificate", "unauthorized", "401", "403", "429", "permission", "connection refused", "invalid", "error"} {
				if strings.Contains(lower, category) {
					t.Logf("process diagnostic (%s): %s", filepath.Base(logPath), category)
				}
			}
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
	assertNativeTurnOutput(t, ctx, client, chat, id, marker, count, false)
}

// Pi exposes text before and between tool calls as separate native markdown
// parts. The live mixed contract requires the exact final acknowledgement
// after the last tool call, not the absence of earlier narration. All
// deterministic and standalone foundation checks retain exact whole output.
func assertNativeTurnOutput(t *testing.T, ctx context.Context, client *ahp.Client, chat, id, marker string, count int, finalOnly bool) {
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
			var output, final strings.Builder
			markdownParts, toolParts := 0, 0
			for _, part := range turn.ResponseParts {
				switch p := part.Value.(type) {
				case *ahptypes.MarkdownResponsePart:
					markdownParts++
					output.WriteString(p.Content)
					final.WriteString(p.Content)
				case *ahptypes.ToolCallResponsePart:
					toolParts++
					final.Reset()
				}
			}
			allExact := strings.TrimSpace(output.String()) == marker
			finalExact := strings.TrimSpace(final.String()) == marker
			outputOK := allExact
			if finalOnly {
				outputOK = toolParts > 0 && finalExact
			}
			if !outputOK || len(state.Turns) != count || state.ActiveTurn != nil || len(state.QueuedMessages) != 0 {
				t.Fatalf("incorrect native output or cardinality: final_only=%t all_exact=%t final_exact=%t marker_occurrences=%d markdown_parts=%d tool_parts=%d output_bytes=%d final_bytes=%d turns=%d expected_turns=%d active=%t queued=%d",
					finalOnly, allExact, finalExact, strings.Count(output.String(), marker), markdownParts, toolParts, output.Len(), final.Len(),
					len(state.Turns), count, state.ActiveTurn != nil, len(state.QueuedMessages))
			}
			if finalOnly {
				t.Logf("native reviewer exact final acknowledgement after %d tool parts; whole transcript exact=%t", toolParts, allExact)
			}
			return true
		}
		return false
	})
}

func TestAhpdPiNativeInference(t *testing.T) {
	mode := os.Getenv("AHPD_TEST_MODE")
	if mode == "" || mode == "mixed" || mode == "mixed-live" {
		t.Skip("requires dedicated ahpd/Pi gate")
	}
	if mode != "contract" && mode != "live" {
		t.Fatal("unknown AHPD_TEST_MODE")
	}
	runFoundation(t, mode, "")
}

func runFoundation(t *testing.T, mode, developerProvider string) {
	t.Helper()
	mixed := mode == "mixed" || mode == "mixed-live"
	liveMixed := mode == "mixed-live"
	bin := os.Getenv("AHPD_TEST_BIN")
	configHome := os.Getenv("AHPD_TEST_CONFIG_HOME")
	daemon := os.Getenv("AHPD_TEST_DAEMON")
	cli := os.Getenv("AHPD_TEST_CLI")
	receiver := os.Getenv("AHPD_TEST_RECEIVER")
	for _, path := range []string{bin, configHome, daemon, cli, receiver} {
		if !filepath.IsAbs(path) {
			t.Fatal("absolute installed runtime and Agentiplex paths are required")
		}
	}
	root := t.TempDir()
	workspace, home := filepath.Join(root, "workspace"), filepath.Join(root, "home")
	check(t, os.Mkdir(workspace, 0700))
	check(t, os.Mkdir(home, 0700))
	apiAddr, receiverAddr := freePort(t), freePort(t)
	api := "https://" + apiAddr
	secrets := filepath.Join(root, "secrets")
	check(t, os.Mkdir(secrets, 0700))
	token := func(name string) (string, string) {
		t.Helper()
		var random [32]byte
		_, err := rand.Read(random[:])
		check(t, err)
		value := hex.EncodeToString(random[:])
		path := filepath.Join(secrets, name)
		check(t, os.WriteFile(path, []byte(value+"\n"), 0600))
		return path, value
	}
	operatorFile, operatorToken := token("operator")
	reviewerFile, reviewerToken := token("reviewer")
	architectFile, _ := token("architect")
	var developerFile string
	if mixed {
		developerFile, _ = token("developer")
	}
	cert, key := filepath.Join(secrets, "ca.crt"), filepath.Join(secrets, "server.key")
	certCmd := exec.Command("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-sha256", "-days", "1",
		"-subj", "/CN=localhost", "-addext", "subjectAltName=DNS:localhost,IP:127.0.0.1",
		"-addext", "basicConstraints=critical,CA:TRUE", "-keyout", key, "-out", cert)
	check(t, certCmd.Run())
	check(t, os.Chmod(key, 0600))
	pem, err := os.ReadFile(cert)
	check(t, err)
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		t.Fatal("invalid ephemeral CA")
	}
	piDir := filepath.Join(root, "pi")
	check(t, os.Mkdir(piDir, 0700))
	// Embedded Pi does not load its CLI-only built-in MCP extension.
	// Load the pinned, unmodified upstream Pi MCP extension from the
	// private user configuration; no project extensions or custom code.
	extension := filepath.Join(configHome, "ahpd", "node_modules", "pi-mcp-adapter", "index.ts")
	if _, err := os.Stat(extension); err != nil {
		t.Fatal("pinned MCP extension missing")
	}
	jsonFile(t, filepath.Join(piDir, "settings.json"), map[string]any{
		"extensions": []string{extension}, "defaultTools": []string{},
	})
	piTools := []string{"put_state", "send_message"}
	if mixed {
		piTools = append(piTools, "get_state")
	}
	if liveMixed {
		check(t, os.WriteFile(filepath.Join(piDir, "APPEND_SYSTEM.md"), []byte(mixedReviewerRole), 0600))
	}
	jsonFile(t, filepath.Join(piDir, "mcp-adapter.json"), map[string]any{
		"settings": map[string]any{"allowInstall": false, "allowScriptToolSave": false},
		"mcpServers": map[string]any{"agentiplex": map[string]any{
			"url": api + "/mcp", "caFile": cert, "toolPrefix": "none",
			"includeTools": piTools, "directTools": false,
			"headers": map[string]string{"Authorization": "Bearer " + reviewerToken},
		}},
	})
	model, endpoint := defaultKiloModel, kiloBase
	var calls *atomic.Int32
	var mixedCalls *mixedInferenceCounts
	var mixedModelURL string
	if mode == "mixed" {
		fixture, counts := mixedFixture(t)
		mixedCalls, mixedModelURL = counts, fixture.URL
		model, endpoint = "fixture-model", fixture.URL+"/v1"
	} else if mode == "contract" {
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
		"model": "reviewer/" + model, "config": map[string]any{"baseUrl": endpoint, "hostTools": false, "projectTrust": "deny"},
	})
	// No provider or operator credentials, GitHub tokens or project extensions.
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "XDG_CONFIG_HOME=" + configHome,
		"PI_CODING_AGENT_DIR=" + piDir, "NODE_EXTRA_CA_CERTS=" + cert, "LANG=C.UTF-8"}
	lifetime := 5 * time.Minute
	if liveMixed {
		lifetime = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), lifetime)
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
	configPath := filepath.Join(root, "agentiplex.yaml")
	_, receiverPort, err := net.SplitHostPort(receiverAddr)
	check(t, err)
	if mixed {
		args := []string{"--port", receiverPort, "--mcp", api + "/mcp", "--token-file", architectFile, "--ca-file", cert}
		if liveMixed {
			args = append(args, "--live-model", model)
		}
		startFoundationProcess(t, ctx, filepath.Join(root, "receiver.log"), env, receiver, args...)
	} else {
		startFoundationProcess(t, ctx, filepath.Join(root, "receiver.log"), env, receiver, "--name", "architect", "--skill", "architecture", "--port", receiverPort)
	}
	receiverReady, stopReceiver := context.WithTimeout(ctx, 15*time.Second)
	wait(t, receiverReady, func() bool {
		req, err := http.NewRequestWithContext(receiverReady, http.MethodGet, "http://"+receiverAddr+"/.well-known/agent-card.json", nil)
		check(t, err)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return false
		}
		res.Body.Close()
		return res.StatusCode == http.StatusOK
	})
	stopReceiver()
	config := fmt.Sprintf("server:\n  listen: %q\n  public_url: %q\n  tls_cert_file: %q\n  tls_key_file: %q\nprotocols: {mcp: {enabled: true}}\nbroker: {storage: %q}\nsecurity: {operator_token_file: %q}\nobservability: {dashboard: false}\nregistry:\n  health_interval: 0s\n  agents:\n    reviewer: {ahp_host: %q, ahp_chat: %q, token_file: %q}\n    architect: {url: %q, token_file: %q}\ndelivery: {timeout: 30s, retry_delay: 1s, task_poll_interval: 1s}\n",
		apiAddr, api, cert, key, filepath.Join(root, "jetstream"), operatorFile, "ws://"+address, chat, reviewerFile, "http://"+receiverAddr, architectFile)
	if mixed {
		config = mixedRegistry(t, root, config, api, developerFile, mixedModelURL, developerProvider, liveMixed)
	}
	check(t, os.WriteFile(configPath, []byte(config), 0600))
	daemonProcess := startFoundationProcess(t, ctx, filepath.Join(root, "daemon.log"), env, daemon, "--config", configPath)
	httpClient := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}
	defer httpClient.CloseIdleConnections()
	waitDaemon := func() {
		t.Helper()
		daemonReady, stop := context.WithTimeout(ctx, 120*time.Second)
		wait(t, daemonReady, func() bool {
			req, err := http.NewRequestWithContext(daemonReady, http.MethodGet, api+"/readyz", nil)
			check(t, err)
			req.Header.Set("Authorization", "Bearer "+operatorToken)
			res, err := httpClient.Do(req)
			if err != nil {
				return false
			}
			res.Body.Close()
			return res.StatusCode == http.StatusOK
		})
		stop()
	}
	waitDaemon()
	runCLI := func(args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(ctx, cli, append([]string{"--server", api, "--token-file", operatorFile, "--ca-file", cert}, args...)...)
		cmd.Env = env
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("Agentiplex CLI %s failed: %v", args[0], err)
		}
		return out
	}
	if mixed {
		check(t, operator.Shutdown(ctx))
		observer := connect(t, ctx, "ws://"+address)
		initialize(t, ctx, observer, "mixed-observer")
		verifyMixedChain(t, ctx, runCLI, observer, chat, mixedCalls, func() {
			check(t, daemonProcess.Process.Signal(os.Interrupt))
			check(t, daemonProcess.Wait())
			startFoundationProcess(t, ctx, filepath.Join(root, "daemon-restarted.log"), env, daemon, "--config", configPath)
			waitDaemon()
		})
		return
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

	var receipt struct {
		ID string `json:"id"`
	}
	check(t, json.Unmarshal(runCLI("send", "reviewer", "Use the mcp tool with server agentiplex, tool put_state, args {\"namespace\":\"pi-foundation\",\"key\":\"verdict\",\"value\":\"approved\",\"revision\":0} exactly once. After success use mcp with server agentiplex, tool send_message, args {\"target\":\"architect\",\"text\":\""+handoverText+"\",\"idempotencyKey\":\""+handoverKey+"\"} exactly once. After both succeed reply with exactly "+daemonMarker+". Do not use any other tools.",
		"--idempotency-key", "foundation-daemon"), &receipt))
	if receipt.ID == "" {
		t.Fatal("missing durable delivery receipt")
	}
	var delivery struct {
		Protocol, State, TaskID, ContextID string
		Attempts                           int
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
	var state struct {
		Namespace, Key, Value string
		Revision              uint64
	}
	check(t, json.Unmarshal(runCLI("state", "get", "pi-foundation", "verdict"), &state))
	if state.Namespace != "pi-foundation" || state.Key != "verdict" || state.Value != "approved" || state.Revision == 0 {
		t.Fatal("missing actual MCP state write")
	}
	handoverID := fmt.Sprintf("%x", sha256.Sum256([]byte("reviewer\x00"+handoverKey)))
	var handover struct {
		ID, Caller, Target, Text, Protocol, State string
		Attempts                                  int
		Result                                    json.RawMessage
	}
	wait(t, ctx, func() bool {
		check(t, json.Unmarshal(runCLI("messages", "status", handoverID), &handover))
		switch handover.State {
		case "failed", "uncertain", "input-required", "auth-required":
			t.Fatalf("A2A handover ended in %s", handover.State)
		}
		return handover.State == "completed"
	})
	if handover.ID != handoverID || handover.Caller != "reviewer" || handover.Target != "architect" ||
		handover.Protocol != "a2a" || handover.Text != handoverText || handover.Attempts != 1 ||
		!strings.Contains(string(handover.Result), "SIMULATED architect") || !strings.Contains(string(handover.Result), handoverText) {
		t.Fatal("incorrect authenticated caller-scoped handover or A2A result")
	}
	var deliveries []struct{ ID string }
	check(t, json.Unmarshal(runCLI("messages", "list", "--limit", "100"), &deliveries))
	if len(deliveries) != 2 {
		t.Fatalf("expected two durable deliveries, got %d", len(deliveries))
	}
	if calls != nil && calls.Load() != 4 {
		t.Fatalf("expected exactly four actual Pi inference requests, got %d", calls.Load())
	}
	t.Log("verified native MCP state write and exactly one authenticated reviewer-to-architect A2A handover")
	t.Logf("real daemon/CLI completed exact native Pi turn, model=%s, mode=%s", model, mode)
}
