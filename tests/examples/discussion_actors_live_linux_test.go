//go:build linux

package examples_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tbrandenburg/agentiplex/core"
)

// Same running gateways as the ordinary and until-done quickstarts. The
// observer never delegates, writes progress or supplies an actor's evidence.
func runDiscussionActors(l *liveTeam, dir string, authenticatedProtocol string) {
	authenticated := authenticatedProtocol != ""
	t := l.t
	t.Helper()
	lines := discussionActorCommands(t)
	run := func(command string, deadline time.Duration) string {
		t.Helper()
		out, err := commandOutput(dir, deadline, l.env, "bash", "-ec", command)
		t.Logf("Actor-owned README command: %.4000q", out)
		if err != nil {
			t.Fatalf("native actor command: %v", err)
		}
		return string(out)
	}
	var before []core.DeliverySummary
	if err := l.get(l.api+"/api/v1/deliveries?limit=100", &before); err != nil || len(before) >= 80 {
		t.Fatal("cannot inspect prior deliveries", err)
	}
	prior := map[string]bool{}
	for _, s := range before {
		if s.State != "completed" {
			t.Fatal("prior work not settled", s.ID)
		}
		prior[s.ID] = true
	}
	run(lines[0], 30*time.Second)
	run(lines[1], 30*time.Second)
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	var objective, initial core.StateEntry
	if err := l.get(l.api+"/api/v1/state/discussion-actors/objective", &objective); err != nil || objective.Value == nil || *objective.Value != read("objective-actors.md") || objective.Revision == 0 {
		t.Fatal("wrong approved objective", err)
	}
	if err := l.get(l.api+"/api/v1/state/discussion-actors/contract", &initial); err != nil || initial.Value == nil || *initial.Value != read("contract-actors.md") {
		t.Fatal("wrong approved contract", err)
	}
	current, err := parseDiscussionActorMarkdown(*initial.Value)
	if err != nil || !initialDiscussionActors(current) {
		t.Fatal("invalid initial Markdown contract", err)
	}
	revision := initial.Revision
	t.Logf("Initial living Markdown contract (revision %d):\n%s", revision, *initial.Value)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	ready := make(chan struct{}, 1)
	updates := make(chan core.StateEntry, 32)
	watchErr := make(chan error, 1)
	go func() {
		client := &http.Client{Transport: l.client.Transport}
		for ctx.Err() == nil {
			req, err := http.NewRequestWithContext(ctx, "GET", l.api+"/api/v1/state-watch/discussion-actors", nil)
			if err != nil {
				watchErr <- err
				return
			}
			resp, err := client.Do(req)
			if err != nil {
				if ctx.Err() == nil {
					watchErr <- err
				}
				return
			}
			if resp.StatusCode != 200 {
				resp.Body.Close()
				watchErr <- fmt.Errorf("actor state watch HTTP %d", resp.StatusCode)
				return
			}
			sc := bufio.NewScanner(resp.Body)
			sc.Buffer(make([]byte, 4096), 1<<20)
			for sc.Scan() {
				if !strings.HasPrefix(sc.Text(), "data: ") {
					continue
				}
				var ev core.StateChange
				if err = json.Unmarshal([]byte(strings.TrimPrefix(sc.Text(), "data: ")), &ev); err != nil {
					resp.Body.Close()
					watchErr <- err
					return
				}
				if ev.Operation == "ready" {
					select {
					case ready <- struct{}{}:
					default:
					}
					continue
				}
				if ev.Entry == nil {
					continue
				}
				if ev.Entry.Key == "objective" {
					if err = guardedDrift(ev.Entry.Value, ev.Entry.Revision, *objective.Value, objective.Revision); err != nil {
						resp.Body.Close()
						watchErr <- err
						return
					}
					continue
				}
				if ev.Entry.Key != "contract" {
					continue
				}
				select {
				case updates <- *ev.Entry:
				case <-ctx.Done():
					resp.Body.Close()
					return
				}
			}
			resp.Body.Close()
			if sc.Err() != nil && ctx.Err() == nil {
				watchErr <- sc.Err()
				return
			}
			// A reconnect yields a snapshot; never infer missed transitions.
		}
	}()
	select {
	case <-ready:
	case e := <-watchErr:
		t.Fatal(e)
	case <-time.After(15 * time.Second):
		t.Fatal("state watch not ready")
	}
	// Keep the initial command failure available for an exact, durable quota
	// check. All other commands still fail immediately on any error.
	out, commandErr := l.observeCommand(dir, 4*time.Minute, l.env, "bash", "-ec", "exec "+lines[2])
	output := string(out)
	t.Logf("Actor-owned README command: %.4000q", output)
	// The initial README submission uses a CLI-generated key. Capture the
	// actual key from stderr (combined output) for exact receipt checks.
	rootKey := ""
	for _, line := range strings.Split(output, "\n") {
		if key, ok := strings.CutPrefix(line, "Idempotency key: "); ok {
			if rootKey != "" || !strings.HasPrefix(key, "cli-") || len(key) != 36 {
				t.Fatal("invalid generated key", key)
			}
			rootKey = key
		}
	}
	if rootKey == "" {
		t.Fatal("missing generated key")
	}
	// Only the generated hex key is interpolated into the retry command.
	for _, ch := range strings.TrimPrefix(rootKey, "cli-") {
		if !strings.ContainsRune("0123456789abcdef", ch) {
			t.Fatal("invalid generated key")
		}
	}
	if commandErr != nil {
		if authenticatedProtocol == "acp" && os.Getenv("AGENTIPLEX_LIVE_ACP_MODEL_CONFIG") == "" && initialACPQuotaBlocked(l, rootKey, objective, initial, prior, output) {
			select {
			case e := <-watchErr:
				t.Fatal(e)
			default:
			}
			t.Skip("provider.free-limit: initial native ACP contract blocked by free-model quota; autonomous acceptance NOT verified; uncertain delivery not replayed")
		}
		t.Fatalf("native actor command: %v", commandErr)
	}
	health := time.NewTicker(250 * time.Millisecond)
	defer health.Stop()
	for current.Status != "done" {
		select {
		case <-health.C:
			if err := l.requiredProcessError(); err != nil {
				t.Fatal(err)
			}
		case e := <-watchErr:
			l.finish(e)
		case <-ctx.Done():
			// Compare the last observed revision with the durable record. A
			// missed watch update must not be mistaken for an actor stall.
			var actual core.StateEntry
			if err := l.get(l.api+"/api/v1/state/discussion-actors/contract", &actual); err != nil {
				t.Logf("Cannot inspect stalled durable contract: %v", err)
			} else if actual.Value != nil {
				t.Logf("Stalled durable contract (revision %d, last observed %d):\n%s", actual.Revision, revision, *actual.Value)
			}
			l.miss("actor-owned contract stalled; ordinary wait observes only first turn")
		case entry := <-updates:
			if entry.Value == nil {
				t.Fatal("contract deleted")
			}
			if entry.Revision == revision {
				continue
			}
			// Log the raw observed value before validation, including a rejected
			// update. Otherwise a failed ownership check hides its evidence.
			t.Logf("Observed living Markdown contract (revision %d):\n%s", entry.Revision, *entry.Value)
			next, err := parseDiscussionActorMarkdown(*entry.Value)
			if entry.Revision < revision {
				t.Fatal("actor Markdown revision regressed")
			}
			if err != nil {
				l.miss("invalid actor Markdown revision: %v", err)
			}
			if err := verifyDiscussionActorTransition(current, next); err != nil {
				l.finish(agentMiss("%w", err))
			}
			t.Logf("Actor contract revision %d: %s -> %s (%s, draft %d, review %s, checked %v)", entry.Revision, current.Owner, next.Owner, next.Status, next.Draft.Version, next.Review.Decision, next.Checked)
			current, revision = next, entry.Revision
		}
	}
	var deliveries []core.Delivery
	for {
		if ctx.Err() != nil {
			t.Fatal("outstanding work at contract closure")
		}
		if err := l.requiredProcessError(); err != nil {
			t.Fatal(err)
		}
		select {
		case e := <-watchErr:
			l.finish(e)
		default:
		}
		var summaries []core.DeliverySummary
		if err := l.get(l.api+"/api/v1/deliveries?limit=100", &summaries); err != nil || len(summaries) >= 100 {
			t.Fatal("cannot inspect complete delivery set", err)
		}
		if len(summaries) > len(prior)+len(current.Handoffs)+1 {
			t.Fatal("unexpected extra activation")
		}
		all := len(summaries) == len(prior)+len(current.Handoffs)+1
		deliveries = nil
		for _, s := range summaries {
			if s.State != "completed" {
				if terminalTeamState(s.State) {
					t.Fatal("unsuccessful actor delivery", s.ID, s.State)
				}
				all = false
			}
			if prior[s.ID] {
				continue
			}
			var d core.Delivery
			if err := l.get(l.api+"/api/v1/deliveries/"+s.ID, &d); err != nil {
				t.Fatal(err)
			}
			if d.State != "completed" {
				all = false
			}
			deliveries = append(deliveries, d)
		}
		if all {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if err := verifyDiscussionActorReceipts(current, deliveries, *objective.Value, rootKey, authenticatedProtocol); err != nil {
		t.Fatal(err)
	}
	var final core.StateEntry
	if err := l.get(l.api+"/api/v1/state/discussion-actors/contract", &final); err != nil || final.Value == nil || final.Revision != revision {
		t.Fatal("closed contract rewritten", err)
	}
	closed, err := parseDiscussionActorMarkdown(*final.Value)
	if err != nil || !reflect.DeepEqual(closed, current) {
		t.Fatal("closed Markdown contract rewritten", err)
	}
	t.Logf("Final living Markdown contract:\n%s", *final.Value)
	var unchanged core.StateEntry
	if err := l.get(l.api+"/api/v1/state/discussion-actors/objective", &unchanged); err != nil || unchanged.Value == nil || *unchanged.Value != *objective.Value || unchanged.Revision != objective.Revision {
		if err != nil {
			t.Fatal(err)
		}
		l.finish(guardedDrift(unchanged.Value, unchanged.Revision, *objective.Value, objective.Revision))
	}
	run(lines[2]+" --idempotency-key "+rootKey, 30*time.Second)
	var after []core.DeliverySummary
	if err := l.get(l.api+"/api/v1/deliveries?limit=100", &after); err != nil || len(after) != len(prior)+len(deliveries) {
		t.Fatal("reattachment created additional work", err)
	}
	if err := l.get(l.api+"/api/v1/state/discussion-actors/contract", &unchanged); err != nil || unchanged.Revision != revision || unchanged.Value == nil || *unchanged.Value != *final.Value {
		t.Fatal("closed contract changed after reattachment", err)
	}
	if authenticated {
		t.Logf("PASS: all %s handover receipts carry the authenticated sending actor", authenticatedProtocol)
	}
	t.Log("PASS: observed evidence-backed Markdown checkboxes, direct ownership handovers, missing recovery rejection, revised draft and independent acceptance; no orchestration or middleware continuation.")
}

// Only the observed initial-turn quota failure is eligible. Verify the
// authoritative receipt and unchanged initial state, not model text or a
// generic substring in CLI output. Never hide a later contract violation.
func initialACPQuotaBlocked(l *liveTeam, key string, objective, initial core.StateEntry, prior map[string]bool, output string) bool {
	if len(prior) != 0 || objective.Value == nil || initial.Value == nil {
		return false
	}
	id := discussionActorID(key)
	// Require the CLI to have observed this exact terminal receipt rather
	// than a transport timeout, detachment or unrelated command failure.
	terminal := "lead: uncertain (" + id + ")"
	failure := "Error: delivery " + id + " ended in uncertain; inspect its record, do not blindly resubmit"
	lines := strings.Split(strings.TrimSpace(output), "\n")
	seenTerminal := false
	for _, line := range lines {
		if line == terminal {
			seenTerminal = true
		}
	}
	if !seenTerminal || lines[len(lines)-1] != failure {
		return false
	}
	var summaries []core.DeliverySummary
	if l.get(l.api+"/api/v1/deliveries?limit=100", &summaries) != nil || len(summaries) != 1 || summaries[0].ID != id {
		return false
	}
	var d core.Delivery
	if l.get(l.api+"/api/v1/deliveries/"+id, &d) != nil || !initialACPQuotaReceipt(d, id, *objective.Value) {
		return false
	}
	for _, entry := range []core.StateEntry{objective, initial} {
		var actual core.StateEntry
		if l.get(l.api+"/api/v1/state/discussion-actors/"+entry.Key, &actual) != nil || actual.Revision != entry.Revision || actual.Value == nil || *actual.Value != *entry.Value {
			return false
		}
	}
	return true
}

func initialACPQuotaReceipt(d core.Delivery, id, objective string) bool {
	// rpcDiagnostic emits this fixed category only for structured ACP
	// errorName=provider.free-limit, never from arbitrary model output.
	const prefix = "ACP prompt outcome unknown; no automatic replay (ACP error code -32603, provider.free-limit"
	return d.ID == id && d.Target == "lead" && d.Text == objective && d.Caller == "" && d.Protocol == "acp" && d.State == "uncertain" && d.Kind == "" && d.ParentID == "" && d.Follow == nil &&
		(d.Detail == prefix+")" || d.Detail == prefix+", free usage limit)") && strings.TrimSpace(string(d.Result)) == "{}"
}

func TestInitialACPQuotaReceipt(t *testing.T) {
	const detail = "ACP prompt outcome unknown; no automatic replay (ACP error code -32603, provider.free-limit, free usage limit)"
	good := core.Delivery{ID: "receipt", Target: "lead", Text: "objective", Protocol: "acp", State: "uncertain", Detail: detail, Result: json.RawMessage("{}")}
	if !initialACPQuotaReceipt(good, "receipt", "objective") {
		t.Fatal("explicit structured free-limit not recognized")
	}
	for _, bad := range []struct {
		name   string
		change func(*core.Delivery)
	}{
		{"generic quota", func(d *core.Delivery) {
			d.Detail = "ACP prompt outcome unknown; no automatic replay (ACP error code -32603, provider.quota)"
		}},
		{"rate limit", func(d *core.Delivery) {
			d.Detail = "ACP prompt outcome unknown; no automatic replay (ACP error code -32603, provider.rate-limit)"
		}},
		{"unstructured free limit", func(d *core.Delivery) {
			d.Detail = "ACP prompt outcome unknown; no automatic replay (ACP error code -32603, free usage limit)"
		}},
		{"auth", func(d *core.Delivery) {
			d.Detail = "ACP prompt outcome unknown; no automatic replay (ACP error code -32603, provider.auth)"
		}},
		{"timeout", func(d *core.Delivery) {
			d.Detail = "ACP prompt outcome unknown; no automatic replay (ACP error code -32603, timeout)"
		}},
		{"wrong code", func(d *core.Delivery) { d.Detail = strings.Replace(detail, "-32603", "-32000", 1) }},
		{"unknown error", func(d *core.Delivery) { d.Detail = "ACP prompt outcome unknown; no automatic replay" }},
		{"wrong protocol", func(d *core.Delivery) { d.Protocol = "a2a" }},
		{"wrong state", func(d *core.Delivery) { d.State = "failed" }},
		{"wrong receipt", func(d *core.Delivery) { d.ID = "other" }},
		{"wrong caller", func(d *core.Delivery) { d.Caller = "critic" }},
		{"wrong target", func(d *core.Delivery) { d.Target = "expert" }},
		{"wrong prompt", func(d *core.Delivery) { d.Text = "other" }},
		{"partial output", func(d *core.Delivery) { d.Result = json.RawMessage(`{"text":"provider.free-limit"}`) }},
	} {
		t.Run(bad.name, func(t *testing.T) {
			d := good
			bad.change(&d)
			if initialACPQuotaReceipt(d, "receipt", "objective") {
				t.Fatal("unrelated failure eligible for quota skip")
			}
		})
	}
}
