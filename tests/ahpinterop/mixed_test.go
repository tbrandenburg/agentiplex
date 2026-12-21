package ahpinterop

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/microsoft/agent-host-protocol/clients/go/ahp"
)

// The mixed contract uses actual A2A, ACP, AHP and MCP boundaries. Only
// inference and the architect's decisions are deterministic fixtures.
const mixedKey = "mixed-handover"
const mixedRootKey = "mixed-root"
const mixedStart = "mixed: start architecture"
const mixedDevelop = "mixed: implement requirement"
const mixedReview = "mixed: review proposal"
const mixedFinish = "mixed: conclude architecture"
const mixedRequirement = "explicit-reset-required"
const mixedProposal = "latch-until-explicit-reset"
const mixedVerdict = "approved-latched-reset"

type mixedInferenceCounts struct{ developer, reviewer atomic.Int32 }

type mixedMessage struct {
	Role    string
	Content json.RawMessage
}

func mixedText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct{ Type, Text string }
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	for _, part := range parts {
		if part.Type != "text" {
			return ""
		}
		s += part.Text
	}
	return s
}

// Only the pinned OpenCode auxiliary title framing is exempt from actor
// counts. It cannot issue collaboration tools.
func mixedTitle(raw json.RawMessage) bool {
	s := mixedText(raw)
	const suffix = "\n\nReply with only the title."
	return (strings.HasPrefix(s, "Here is the first message of the conversation:\n\n<message>\n") && strings.HasSuffix(s, "\n</message>"+suffix)) ||
		(strings.HasPrefix(s, "Here is the conversation so far:\n\n<conversation>\n") && strings.HasSuffix(s, "\n</conversation>"+suffix))
}

func mixedID(caller, key string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(caller+"\x00"+key)))
}

func mixedFixture(t *testing.T) (*httptest.Server, *mixedInferenceCounts) {
	t.Helper()
	counts := &mixedInferenceCounts{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"object":"list","data":[{"id":"fixture-model","object":"model","owned_by":"fixture"},{"id":"m","object":"model","owned_by":"fixture"}]}`)
			return
		}
		if r.URL.Path != "/v1/chat/completions" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Model    string
			Messages []mixedMessage
			Tools    []struct{ Function struct{ Name string } }
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&body); err != nil {
			t.Error("invalid mixed model request")
			http.Error(w, "invalid request", 400)
			return
		}
		last := -1
		for i, message := range body.Messages {
			if message.Role == "user" {
				last = i
			}
		}
		if last < 0 {
			t.Error("missing model prompt")
			http.Error(w, "no prompt", 400)
			return
		}
		chunk := func(delta map[string]any, reason any) {
			raw, _ := json.Marshal(map[string]any{
				"id": "mixed-fixture", "object": "chat.completion.chunk", "created": time.Now().Unix(),
				"model": body.Model, "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": reason}},
			})
			fmt.Fprintf(w, "data: %s\n\n", raw)
		}
		finish := func(answer string) {
			w.Header().Set("Content-Type", "text/event-stream")
			chunk(map[string]any{"role": "assistant", "content": answer}, nil)
			chunk(map[string]any{}, "stop")
			fmt.Fprint(w, "data: [DONE]\n\n")
		}
		if body.Model == "m" && len(body.Tools) == 0 && mixedTitle(body.Messages[last].Content) {
			finish("Mixed protocol task")
			return
		}
		prompt := mixedText(body.Messages[last].Content)
		var actor, readKey, readValue, writeKey, writeValue, next, nextPrompt string
		var counter *atomic.Int32
		switch {
		case body.Model == "m" && strings.Contains(prompt, mixedDevelop):
			actor, readKey, readValue, writeKey, writeValue, next, nextPrompt = "developer", "requirement", mixedRequirement, "proposal", mixedProposal, "reviewer", mixedReview
			counter = &counts.developer
			if r.Header.Get("Authorization") != "Bearer synthetic" {
				t.Error("unexpected ACP inference credential")
				http.Error(w, "unexpected header", 400)
				return
			}
		case body.Model == "fixture-model" && strings.Contains(prompt, mixedReview):
			actor, readKey, readValue, writeKey, writeValue, next, nextPrompt = "reviewer", "proposal", mixedProposal, "verdict", mixedVerdict, "architect", mixedFinish
			counter = &counts.reviewer
			if r.Header.Get("Authorization") != "" {
				t.Error("keyless Pi model received authorization")
				http.Error(w, "unexpected header", 400)
				return
			}
		default:
			t.Error("unexpected mixed model or actor prompt")
			http.Error(w, "unexpected prompt", 400)
			return
		}
		var results []string
		for _, message := range body.Messages[last+1:] {
			if message.Role == "tool" {
				results = append(results, string(message.Content))
			}
		}
		n := len(results)
		// Check actual tool results before progressing. Never synthesize a read
		// or tell the next actor to proceed when the preceding write failed.
		if n > 3 || (n > 0 && !strings.Contains(results[0], readValue)) ||
			(n > 1 && !strings.Contains(results[1], writeValue)) ||
			(n > 2 && !strings.Contains(results[2], mixedID(actor, mixedKey))) {
			t.Errorf("%s received incorrect collaboration tool result at step %d", actor, n)
			http.Error(w, "invalid tool result", 400)
			return
		}
		if got := counter.Add(1); got != int32(n+1) {
			t.Errorf("%s inference repeated or skipped a step: %d != %d", actor, got, n+1)
			http.Error(w, "wrong inference sequence", 400)
			return
		}
		if n == 3 {
			finish("mixed finished " + actor)
			return
		}
		name := "get_state"
		args := map[string]any{"namespace": "mixed", "key": readKey}
		if n == 1 {
			name = "put_state"
			args = map[string]any{"namespace": "mixed", "key": writeKey, "value": writeValue, "revision": 0}
		}
		if n == 2 {
			name = "send_message"
			args = map[string]any{"target": next, "text": nextPrompt, "idempotencyKey": mixedKey}
		}
		tool := "agentiplex_" + name
		if actor == "reviewer" {
			tool = "mcp"
			args = map[string]any{"server": "agentiplex", "tool": name, "args": args}
		}
		found := false
		for _, available := range body.Tools {
			if available.Function.Name == tool {
				found = true
			}
		}
		if !found {
			t.Errorf("%s native model missing tool %s", actor, tool)
			http.Error(w, "tool missing", 400)
			return
		}
		raw, _ := json.Marshal(args)
		w.Header().Set("Content-Type", "text/event-stream")
		chunk(map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{
			"index": 0, "id": fmt.Sprintf("mixed-%s-%d", actor, n), "type": "function",
			"function": map[string]string{"name": tool, "arguments": string(raw)},
		}}}, nil)
		chunk(map[string]any{}, "tool_calls")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv, counts
}

func mixedRegistry(t *testing.T, root, config, api, developerFile, modelURL, provider string, live bool) string {
	t.Helper()
	binary, err := exec.LookPath("opencode")
	check(t, err)
	binary, err = filepath.Abs(binary)
	check(t, err)
	dir := filepath.Join(root, "developer")
	check(t, os.Mkdir(dir, 0700))
	permissions := []map[string]string{{"action": "*", "resource": "*", "effect": "deny"}}
	for _, tool := range []string{"get_state", "put_state", "send_message"} {
		permissions = append(permissions, map[string]string{"action": "agentiplex_" + tool, "resource": "*", "effect": "allow"})
	}
	native := map[string]any{
		"$schema": "https://opencode.ai/config.json",
		"model":   "mock/m", "default_agent": "developer",
		"agents":  map[string]any{"developer": map[string]any{"mode": "primary", "description": "developer", "system": "Mixed contract developer.", "permissions": permissions}},
		"plugins": []any{}, "skills": []any{}, "instructions": []any{}, "snapshots": false, "warming": false,
		"mcp": map[string]any{"timeout": map[string]int{"execution": 600000}, "servers": map[string]any{"agentiplex": map[string]any{
			"type": "remote", "url": api + "/mcp", "oauth": false, "codemode": false, "protocol": "auto",
			"headers": map[string]string{"Authorization": "Bearer {file:" + developerFile + "}"},
		}}},
		"providers": map[string]any{"mock": map[string]any{"package": "@opencode/ai/providers/openai-compatible", "settings": map[string]string{"baseURL": modelURL + "/v1", "apiKey": "synthetic"}, "models": map[string]any{"m": map[string]any{}}}},
	}
	if live {
		switch provider {
		case "opencode":
			native["model"] = map[string]string{"providerID": "opencode", "model": "big-pickle"}
			delete(native, "providers")
		case "kilo":
			native["model"] = "kilo/nemotron"
			native["providers"] = map[string]any{"kilo": map[string]any{
				"package":  "@opencode/ai/providers/openai-compatible",
				"settings": map[string]string{"baseURL": kiloBase},
				"models":   map[string]any{"nemotron": map[string]string{"modelID": kiloModel(t)}},
			}}
		default:
			t.Fatal("missing preselected ACP inference provider")
		}
		native["agents"].(map[string]any)["developer"].(map[string]any)["system"] = mixedDeveloperRole
	}
	jsonFile(t, filepath.Join(dir, "opencode.json"), native)
	config = strings.Replace(config, "registry:\n", fmt.Sprintf("runtimes:\n  local:\n    protocol: acp\n    command: [%q, acp, --print-logs]\n    pass_env: [NODE_EXTRA_CA_CERTS]\nregistry:\n", binary), 1)
	config = strings.Replace(config, "delivery: {timeout: 30s", fmt.Sprintf("    developer: {runtime: local, cwd: %q, token_file: %q}\ndelivery: {timeout: 60s", dir, developerFile), 1)
	if live {
		config = strings.Replace(config, "delivery: {timeout: 60s", "delivery: {timeout: 180s", 1)
	}
	return config
}

type mixedBinding struct {
	ID, Protocol, Endpoint, CapacityKey string
	ACP                                 *struct{ Runtime, Cwd, Blocked string }
}

type mixedDelivery struct {
	ID, Caller, Target, Text, Protocol, State, TaskID, ContextID, Endpoint string
	Attempts                                                               int
	Result                                                                 json.RawMessage
}

func TestMixedProtocolCollaboration(t *testing.T) {
	if os.Getenv("AHPD_TEST_MODE") != "mixed" {
		t.Skip("requires dedicated mixed protocol gate")
	}
	runFoundation(t, "mixed", "")
}

func verifyMixedChain(t *testing.T, ctx context.Context, cli func(...string) []byte, observer *ahp.Client, chat string, counts *mixedInferenceCounts, restart func()) {
	t.Helper()
	bindings := func() map[string]mixedBinding {
		var agents []mixedBinding
		check(t, json.Unmarshal(cli("agents", "list"), &agents))
		if len(agents) != 3 {
			t.Fatalf("expected exactly three registered actors, got %d", len(agents))
		}
		got := map[string]mixedBinding{}
		for _, a := range agents {
			if a.Endpoint == "" || a.CapacityKey == "" {
				t.Fatal("missing actor binding or capacity")
			}
			got[a.ID] = a
		}
		if got["architect"].Protocol != "a2a" || got["developer"].Protocol != "acp" || got["reviewer"].Protocol != "ahp" {
			t.Fatal("wrong native actor protocols")
		}
		dev := got["developer"]
		if dev.ACP == nil || dev.ACP.Runtime != "local" || dev.ACP.Blocked != "" || dev.ACP.Cwd == "" {
			t.Fatal("missing managed ACP session binding")
		}
		return got
	}
	before := bindings()
	rootID := mixedID("", mixedRootKey)
	var receipt struct{ ID string }
	check(t, json.Unmarshal(cli("send", "architect", mixedStart, "--idempotency-key", mixedRootKey), &receipt))
	if receipt.ID != rootID {
		t.Fatal("incorrect initial receipt")
	}
	type want struct{ caller, target, protocol, prompt, output string }
	expected := map[string]want{
		rootID:                         {"", "architect", "a2a", mixedStart, "mixed started architect"},
		mixedID("architect", mixedKey): {"architect", "developer", "acp", mixedDevelop, "mixed finished developer"},
		mixedID("developer", mixedKey): {"developer", "reviewer", "ahp", mixedReview, "mixed finished reviewer"},
		mixedID("reviewer", mixedKey):  {"reviewer", "architect", "a2a", mixedFinish, "mixed finished architect"},
	}
	inspect := func() (map[string]mixedDelivery, bool) {
		var rows []struct{ ID string }
		check(t, json.Unmarshal(cli("messages", "list", "--limit", "100"), &rows))
		if len(rows) > len(expected) {
			t.Fatal("unexpected extra durable delivery")
		}
		all := len(rows) == len(expected)
		found := map[string]mixedDelivery{}
		for _, row := range rows {
			w, ok := expected[row.ID]
			if !ok {
				t.Fatal("unexpected caller-scoped delivery ID")
			}
			var d mixedDelivery
			check(t, json.Unmarshal(cli("messages", "status", row.ID), &d))
			if d.ID != row.ID || d.Caller != w.caller || d.Target != w.target || d.Protocol != w.protocol ||
				d.Text != w.prompt || d.Endpoint != before[w.target].Endpoint || d.Attempts > 1 {
				t.Fatalf("incorrect native handover binding for %s", w.target)
			}
			switch d.State {
			case "failed", "uncertain", "input-required", "auth-required":
				t.Fatalf("%s delivery ended in %s", w.target, d.State)
			case "completed":
				if d.Attempts != 1 || !strings.Contains(string(d.Result), w.output) {
					t.Fatalf("missing exact completed result for %s", w.target)
				}
				if d.Protocol != "a2a" && (d.TaskID == "" || d.ContextID == "") {
					t.Fatal("missing native session/turn reference")
				}
			default:
				all = false
			}
			found[d.ID] = d
		}
		return found, all
	}
	var deliveries map[string]mixedDelivery
	wait(t, ctx, func() bool {
		got, all := inspect()
		deliveries = got
		return all
	})
	review := deliveries[mixedID("developer", mixedKey)]
	if review.ContextID != chat {
		t.Fatal("reviewer was not executed in existing native chat")
	}
	t.Log("all four exact caller-scoped deliveries completed; checking independent state and native turn")
	verifyState := func() {
		for key, value := range map[string]string{"requirement": mixedRequirement, "proposal": mixedProposal, "verdict": mixedVerdict} {
			var entry struct {
				Namespace, Key, Value string
				Revision              uint64
			}
			check(t, json.Unmarshal(cli("state", "get", "mixed", key), &entry))
			if entry.Namespace != "mixed" || entry.Key != key || entry.Value != value || entry.Revision == 0 {
				t.Fatalf("missing causal shared state %s", key)
			}
		}
	}
	verifyState()
	assertNativeTurnOutput(t, ctx, observer, chat, review.TaskID, "mixed finished reviewer", 1, counts == nil)
	if counts != nil && (counts.developer.Load() != 4 || counts.reviewer.Load() != 4) {
		t.Fatal("incorrect native model request counts")
	}
	t.Log("verified one operator activation, three authenticated MCP callers, three same-key handovers, four completed native deliveries")
	restart()
	after := bindings()
	for id, a := range before {
		b := after[id]
		if a.Endpoint != b.Endpoint || a.Protocol != b.Protocol || a.CapacityKey != b.CapacityKey {
			t.Fatalf("binding changed across restart: %s", id)
		}
	}
	// The observer's only subsequent write is a retry of the original
	// operator idempotency key. No new turn or state write is permitted.
	check(t, json.Unmarshal(cli("send", "architect", mixedStart, "--idempotency-key", mixedRootKey), &receipt))
	if receipt.ID != rootID {
		t.Fatal("idempotent root retry changed receipt")
	}
	got, all := inspect()
	if !all || len(got) != 4 {
		t.Fatal("completed deliveries lost after restart")
	}
	for id, a := range deliveries {
		b := got[id]
		if a.TaskID != b.TaskID || a.ContextID != b.ContextID || string(a.Result) != string(b.Result) {
			t.Fatal("durable native reference/result changed across restart")
		}
	}
	verifyState()
	assertNativeTurnOutput(t, ctx, observer, chat, review.TaskID, "mixed finished reviewer", 1, counts == nil)
	if counts != nil && (counts.developer.Load() != 4 || counts.reviewer.Load() != 4) {
		t.Fatal("native inference replay after restart")
	}
	t.Log("mixed collaboration durable bindings, state and exact receipts survived daemon restart; no redispatch")
}
