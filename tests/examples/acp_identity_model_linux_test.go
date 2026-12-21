//go:build linux

package examples_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tbrandenburg/agentiplex/core"
)

// The model fixture only returns OpenAI-compatible text/tool calls. It has
// no Agentiplex credentials, does not call MCP and cannot write the ledger.
// Real OpenCode must execute the tools with the directory's own credential.
const acpIdentityKey = "native-identity-handoff"

type identityStep struct{ actor, prompt, next, nextPrompt string }

var identitySteps = []identityStep{
	{"lead", "native identity start", "expert", "native identity expert"},
	{"expert", "native identity expert", "critic", "native identity critic"},
	{"critic", "native identity critic", "lead", "native identity finish"},
	{"lead", "native identity finish", "", ""},
}

func startACPIdentityModel(t *testing.T, l *liveTeam) string {
	t.Helper()
	roles := map[string]string{}
	for _, id := range []string{"lead", "expert", "critic"} {
		// Encode the known system prompt as a JSON string fragment; the
		// provider's message content may be text or text-part arrays.
		raw, _ := json.Marshal(strings.TrimSpace(string(l.read("roles", id+".md"))))
		roles[id] = string(raw[1 : len(raw)-1])
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"data":[{"id":"m","object":"model"}]}`)
			return
		}
		if r.URL.Path != "/v1/chat/completions" || r.Method != "POST" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
			Tools []struct{ Function struct{ Name string } }
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&body); err != nil {
			http.Error(w, "invalid fixture request", 400)
			return
		}
		last := -1
		for i, m := range body.Messages {
			if m.Role == "user" {
				last = i
			}
		}
		chunk := func(delta map[string]any, finish any) {
			data, _ := json.Marshal(map[string]any{"id": "identity", "object": "chat.completion.chunk", "created": 1, "model": "m", "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
			fmt.Fprintf(w, "data: %s\n\n", data)
		}
		// OpenCode 2.4.1 also sends tool-free auxiliary title requests
		// (packages/core/src/session/title.ts). Do not mistake them for
		// the actor's task. Only recognize the pinned title framing.
		if last >= 0 && len(body.Tools) == 0 && isACPTitlePrompt(body.Messages[last].Content) {
			w.Header().Set("Content-Type", "text/event-stream")
			chunk(map[string]any{"role": "assistant", "content": "Native identity test"}, nil)
			chunk(map[string]any{}, "stop")
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		var step *identityStep
		if last >= 0 {
			for i := range identitySteps {
				if strings.Contains(string(body.Messages[last].Content), identitySteps[i].prompt) {
					step = &identitySteps[i]
					break
				}
			}
		}
		if step == nil {
			t.Error("fixture did not receive expected user prompt")
			http.Error(w, "unexpected prompt", 400)
			return
		}
		// Verify actual outbound role, not the model's self-description.
		var systems strings.Builder
		for _, m := range body.Messages {
			if m.Role == "system" {
				systems.Write(m.Content)
			}
		}
		if !strings.Contains(systems.String(), roles[step.actor]) {
			t.Errorf("native system role mismatch for %s", step.actor)
			http.Error(w, "wrong system role", 400)
			return
		}
		for id, role := range roles {
			if id != step.actor && strings.Contains(systems.String(), role) {
				t.Errorf("foreign system role in %s", step.actor)
				http.Error(w, "foreign role", 400)
				return
			}
		}
		toolResult := false
		for _, m := range body.Messages[last+1:] {
			if m.Role == "tool" {
				toolResult = true
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if step.next != "" && !toolResult {
			available := false
			for _, tool := range body.Tools {
				if tool.Function.Name == "agentiplex_send_message" {
					available = true
				}
			}
			if !available {
				t.Errorf("native MCP send_message missing for %s", step.actor)
				return
			}
			args, _ := json.Marshal(map[string]string{"target": step.next, "text": step.nextPrompt, "idempotencyKey": acpIdentityKey})
			chunk(map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": "call-" + step.actor, "type": "function", "function": map[string]string{"name": "agentiplex_send_message", "arguments": string(args)}}}}, nil)
			chunk(map[string]any{}, "tool_calls")
		} else {
			chunk(map[string]any{"role": "assistant", "content": "finished " + step.actor}, nil)
			chunk(map[string]any{}, "stop")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func verifyACPIdentityChain(l *liveTeam) {
	t := l.t
	t.Helper()
	const rootKey = "native-identity-root"
	out, err := commandOutput(l.run, 60*time.Second, l.env, filepath.Join(l.run, "agentiplex"), "send", "lead", identitySteps[0].prompt, "--idempotency-key", rootKey, "--wait")
	if err != nil {
		t.Fatalf("native identity initial activation: %v (%.1000s)", err, out)
	}
	expected := map[string]identityStep{}
	root := fmt.Sprintf("%x", sha256.Sum256([]byte("\x00"+rootKey)))
	expected[root] = identityStep{"", identitySteps[0].prompt, "lead", ""}
	for _, step := range identitySteps {
		if step.next != "" {
			id := fmt.Sprintf("%x", sha256.Sum256([]byte(step.actor+"\x00"+acpIdentityKey)))
			expected[id] = step
		}
	}
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		var summaries []core.DeliverySummary
		if err = l.get(l.api+"/api/v1/deliveries?limit=100", &summaries); err != nil {
			t.Fatal(err)
		}
		if len(summaries) > len(expected) {
			t.Fatal("unexpected extra activation")
		}
		all := len(summaries) == len(expected)
		for _, s := range summaries {
			want, ok := expected[s.ID]
			if !ok {
				t.Fatalf("wrong caller-scoped receipt: %s", s.ID)
			}
			var d core.Delivery
			if err = l.get(l.api+"/api/v1/deliveries/"+s.ID, &d); err != nil {
				t.Fatal(err)
			}
			prompt := want.nextPrompt
			if s.ID == root {
				prompt = want.prompt
			}
			if d.Caller != want.actor || d.Target != want.next || d.Text != prompt || d.Protocol != "acp" || d.Kind != "" || d.ParentID != "" {
				t.Fatalf("incorrect native handover binding: %s caller=%s target=%s", d.ID, d.Caller, d.Target)
			}
			if d.State != "completed" {
				if terminalTeamState(d.State) {
					t.Fatalf("native identity delivery %s: %s (%s)", d.Target, d.State, d.Detail)
				}
				all = false
			} else {
				var result struct{ Text string }
				if err = json.Unmarshal(d.Result, &result); err != nil || !strings.Contains(result.Text, "finished "+d.Target) {
					t.Fatalf("missing scripted native result for %s", d.Target)
				}
			}
		}
		if all {
			if !t.Failed() {
				t.Log("PASS: real OpenCode, three authenticated MCP callers, three direct handovers using the same caller-scoped key, four completed ACP turns")
			}
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatal("native identity handover chain did not complete")
}

// A title is an auxiliary request, not an actor activation. Match only
// the pinned OpenCode wrapper, not arbitrary prompts mentioning a title.
func isACPTitlePrompt(raw json.RawMessage) bool {
	var value string
	if json.Unmarshal(raw, &value) != nil {
		var parts []struct{ Type, Text string }
		if json.Unmarshal(raw, &parts) != nil {
			return false
		}
		for _, p := range parts {
			if p.Type != "text" {
				return false
			}
			value += p.Text
		}
	}
	const suffix = "\n\nReply with only the title."
	return (strings.HasPrefix(value, "Here is the first message of the conversation:\n\n<message>\n") && strings.HasSuffix(value, "\n</message>"+suffix)) ||
		(strings.HasPrefix(value, "Here is the conversation so far:\n\n<conversation>\n") && strings.HasSuffix(value, "\n</conversation>"+suffix))
}

func TestACPTitlePromptFraming(t *testing.T) {
	first := "Here is the first message of the conversation:\n\n<message>\nnative identity start\n</message>\n\nReply with only the title."
	recent := "Here is the conversation so far:\n\n<conversation>\nOriginal request: native identity start\n</conversation>\n\nReply with only the title."
	for _, prompt := range []string{first, recent} {
		raw, _ := json.Marshal(prompt)
		if !isACPTitlePrompt(raw) {
			t.Fatal("missed pinned auxiliary title request")
		}
		raw, _ = json.Marshal([]map[string]string{{"type": "text", "text": prompt}})
		if !isACPTitlePrompt(raw) {
			t.Fatal("missed text-part auxiliary request")
		}
	}
	for _, prompt := range []string{"native identity start", "native identity finish", "Reply with only the title.", first + " extra"} {
		raw, _ := json.Marshal(prompt)
		if isACPTitlePrompt(raw) {
			t.Fatal("misclassified actor request as title")
		}
	}
}
