package core

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Opt-in model-backed acceptance: one real opencode acp subprocess at a time,
// three independently registered sessions and two turns in each across restart. The ordinary
// test suite remains provider-free; the wire fixture tests exact concurrency
// and crash semantics without relying on model behavior.
func TestOpenCodeACPLive(t *testing.T) {
	if os.Getenv("AGENTIPLEX_LIVE_ACP") != "1" {
		t.Skip("set AGENTIPLEX_LIVE_ACP=1 to run six synthetic OpenCode model turns")
	}
	binary, err := exec.LookPath("opencode")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()

	// Separate disposable directories with native configuration; no private data or credentials.
	root := t.TempDir()
	workspace := filepath.Join(root, "workspace")
	for _, dir := range []string{workspace} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	config := []byte(`{"$schema":"https://opencode.ai/config.json","model":{"providerID":"opencode","model":"big-pickle"}}`)
	// CI selects a free provider in a separate disposable probe before this
	// test admits work. All sessions and the restarted runtime use the same config.
	if path := os.Getenv("AGENTIPLEX_LIVE_ACP_MODEL_CONFIG"); path != "" {
		config, err = os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var selected struct{ Model json.RawMessage }
		if err := json.Unmarshal(config, &selected); err != nil || len(selected.Model) == 0 || string(selected.Model) == "null" {
			t.Fatal("invalid selected ACP model configuration", err)
		}
		t.Logf("Selected native ACP model: %s", selected.Model)
	}
	cfg := DefaultConfig()
	cfg.Storage = filepath.Join(root, "jetstream")
	cfg.Workers = 1
	cfg.HealthInterval = 0
	cfg.RetryDelay = time.Second
	cfg.TaskPollInterval = time.Second
	reg := Registry{Runtimes: map[string]RuntimeSpec{"local": {Protocol: "acp", Command: []string{binary, "acp"}}}, Agents: map[string]AgentSpec{}}
	type actor struct{ id, marker, session, target string }
	actors := []actor{{id: "lead"}, {id: "expert"}, {id: "critic"}}
	targets := map[string]bool{}
	// A random four-word phrase is easier for a model to copy than a long
	// hexadecimal string. The phrase is still unique, unpredictable and not
	// supplied in the recall prompt. Reject any other actor's marker.
	words := strings.Fields("apple bridge candle dolphin eagle feather garden harbor island jasmine kettle lantern meadow nutmeg olive piano quartz river silver tulip umbrella velvet willow yellow zebra acorn bamboo cedar diamond ember forest glacier")
	used := map[string]bool{}
	for i := range actors {
		a := &actors[i]
		for {
			var token [4]byte
			if _, err := rand.Read(token[:]); err != nil {
				t.Fatal(err)
			}
			phrase := make([]string, len(token))
			for j, v := range token {
				phrase[j] = words[int(v)%len(words)]
			}
			a.marker = strings.Join(phrase, " ")
			if !used[a.marker] {
				used[a.marker] = true
				break
			}
		}
		cwd := filepath.Join(workspace, a.id)
		if err := os.Mkdir(cwd, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cwd, "opencode.json"), config, 0600); err != nil {
			t.Fatal(err)
		}
		reg.Agents[a.id] = AgentSpec{Runtime: "local", Cwd: cwd}
	}
	b, err := OpenConfigured(ctx, cfg, reg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if b != nil {
			b.Close()
		}
	}()
	for i := range actors {
		a := &actors[i]
		registered, err := b.Agent(a.id)
		if err != nil || registered.Protocol != "acp" || len(registered.Card) != 0 || registered.Endpoint == "" {
			t.Fatalf("register %s: %+v %v", a.id, registered, err)
		}
		if targets[registered.Endpoint] {
			t.Fatalf("reused session target %s", registered.Endpoint)
		}
		targets[registered.Endpoint] = true
		a.target = registered.Endpoint
	}
	if b.localRuntimes.Get("local") == nil {
		t.Fatal("expected the configured runtime")
	}
	if found, err := b.Agents("", ""); err != nil || len(found) != 3 {
		t.Fatalf("registry: %+v %v", found, err)
	}
	// Submit all three before waiting. The second round never repeats the
	// marker: recovering it requires the correct session's conversation.
	for round := 1; round <= 2; round++ {
		if round == 2 {
			b.Close()
			b, err = OpenConfigured(ctx, cfg, reg)
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range actors {
				reloaded, err := b.Agent(a.id)
				if err != nil || reloaded.Endpoint != a.target || reloaded.Reachability != "reachable" {
					t.Fatalf("reload %s: %+v %v", a.id, reloaded, err)
				}
			}
		}
		deliveries := make([]Delivery, len(actors))
		for i, a := range actors {
			prompt := "Without tools, repeat the exact marker I asked you to remember earlier in this conversation. Reply only with that marker."
			key := "recall-" + a.id
			if round == 1 {
				prompt = "Remember this exact marker for the next turn: " + a.marker + ". Without tools, reply only with the marker."
				key = "remember-" + a.id
			}
			d, err := b.Send(ctx, a.id, prompt, key)
			if err != nil {
				t.Fatalf("send %s: %v", a.id, err)
			}
			deliveries[i] = d
		}
		for i, d := range deliveries {
			a := &actors[i]
			got, err := b.WaitDelivery(ctx, d.ID)
			if err != nil || got.State != "completed" {
				t.Fatalf("round %d %s: state=%s detail=%q result=%.1000s err=%v", round, a.id, got.State, got.Detail, got.Result, err)
			}
			if got.Protocol != "acp" || got.Endpoint != a.target || got.ContextID == "" || got.TaskID != d.ID {
				t.Fatalf("wrong execution binding for %s: %+v", a.id, got)
			}
			if round == 1 {
				a.session = got.ContextID
			} else if got.ContextID != a.session {
				t.Fatalf("session changed for %s", a.id)
			}
			var result struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(got.Result, &result); err != nil {
				t.Fatal(err)
			}
			normalized := strings.Join(strings.Fields(strings.ToLower(result.Text)), " ")
			if !strings.Contains(normalized, a.marker) {
				t.Fatalf("round %d %s forgot its marker: %.1000q", round, a.id, result.Text)
			}
			for j, other := range actors {
				if i != j && strings.Contains(normalized, other.marker) {
					t.Fatalf("round %d %s leaked another session's marker", round, a.id)
				}
			}
			t.Logf("round %d %s completed in session %s", round, a.id, a.session)
		}
	}
	t.Log("PASS: three isolated conversations in one OpenCode ACP process at a time; six native turns across restart, no A2A gateways")
}
