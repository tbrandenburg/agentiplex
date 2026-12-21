//go:build linux

package examples_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/tbrandenburg/agentiplex/core"
)

var infraDetailPattern = regexp.MustCompile(`(?i)acp|gateway`)

// slowInFlight is a delivery the runtime is still working on: the model is
// slow, not the product broken.
func slowInFlight(d diagnosticDelivery) bool {
	return d.State == "accepted" && strings.Contains(strings.ToLower(d.DownstreamState), "working")
}

// untilDoneExhausted is the exact non-terminal state the middleware records
// when an agent never resolved the contract before the continuation deadline.
func untilDoneExhausted(kind, state, detail string) bool {
	return kind == "until-done" && state == "input-required" && strings.Contains(detail, "continuation deadline exhausted")
}

// healthyProduct requires positive evidence: deliveries exist, every one is
// completed, except an exhausted until-done root that has a completed turn and
// at most one delivery still actively working. Anything else is unproven.
func healthyProduct(r teamFailureReport) bool {
	if len(r.CollectionErrors) > 0 || len(r.Deliveries) == 0 {
		return false
	}
	for _, p := range r.Processes {
		if p.Exited && p.Ready || p.GatewayFailure != "" {
			return false
		}
	}
	inflight := 0
	for _, d := range r.Deliveries {
		if infraDetailPattern.MatchString(d.Detail) || infraDetailPattern.MatchString(d.DownstreamMessage) {
			return false
		}
		switch {
		case d.State == "completed":
		case slowInFlight(d):
			if inflight++; inflight > 1 {
				return false
			}
		case untilDoneExhausted(d.Kind, d.State, d.Detail):
			progress := false
			for _, c := range r.Deliveries {
				progress = progress || c.ParentID == d.ID && c.State == "completed"
			}
			if !progress {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// outcomeVerdict returns the NOT VERIFIED reason only for an agent-behaviour
// miss while the product is demonstrably healthy.
func outcomeVerdict(err error, r teamFailureReport) (string, bool) {
	var miss *agentOutcomeError
	if !errors.As(err, &miss) || !healthyProduct(r) {
		return "", false
	}
	return miss.Error(), true
}

// untilDoneOutcome upgrades a failed until-done CLI run to an agent miss only
// when the CLI itself exited non-zero (no timeout, no lost process) and the
// durable record shows an exhausted continuation.
func (l *liveTeam) untilDoneOutcome(err error) error {
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() == 0 {
		return err
	}
	var summaries []core.DeliverySummary
	if l.get(l.api+"/api/v1/deliveries?limit=100", &summaries) != nil {
		return err
	}
	for _, s := range summaries {
		var d core.Delivery
		if s.Kind == "until-done" && l.get(l.api+"/api/v1/deliveries/"+s.ID, &d) == nil && untilDoneExhausted(d.Kind, d.State, d.Detail) {
			return &agentOutcomeError{err}
		}
	}
	return err
}

// testFailed reports a genuine failing `go test` (exit 1 with a FAIL line),
// as opposed to a timeout, missing toolchain or download failure.
func testFailed(err error, out []byte) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == 1 && strings.Contains(string(out), "--- FAIL")
}

// guardedDrift classifies a change of an operator-approved state entry: a
// different value is the agents' rewrite; a deleted value or bare revision
// change is not attributable to model content.
func guardedDrift(got *string, rev uint64, want string, wantRev uint64) error {
	if got != nil && *got != want {
		return agentMiss("approved objective changed")
	}
	if got == nil || rev != wantRev {
		return errors.New("approved objective changed")
	}
	return nil
}

// followUnresolved reports a model that never resolved or never took a
// second turn, after the product-level request shape was already verified.
func followUnresolved(d core.Delivery) bool {
	return d.Follow.Resolution == nil || d.Follow.Resolution.Outcome != "done" || len(d.Follow.Turns) < 2
}

func workflowEscape(s string) string {
	return strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(s)
}

// finish ends the test for a verifier error. A healthy-infrastructure agent
// miss is reported as NOT VERIFIED and skipped, never as acceptance.
func (l *liveTeam) finish(err error) {
	l.t.Helper()
	if err == nil {
		return
	}
	if l.diagNamespace == "" {
		l.t.Fatalf("%v (no diagnostics context; NOT VERIFIED classification unavailable)", err)
	}
	report := l.collectFailure(l.diagNamespace, l.diagScenario)
	l.report = &report
	reason, ok := outcomeVerdict(err, report)
	if !ok {
		l.t.Fatal(err)
	}
	l.notVerified = true
	line := "NOT VERIFIED (model-noncompliance): " + reason
	fmt.Println(line)
	fmt.Printf("::warning title=NOT VERIFIED::%s\n", workflowEscape(line))
	if path := os.Getenv("GITHUB_STEP_SUMMARY"); path != "" {
		if f, ferr := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0600); ferr == nil {
			fmt.Fprintf(f, "### NOT VERIFIED\n\n%s (%s)\n", line, l.diagScenario)
			f.Close()
		}
	}
	l.t.Skip(line)
}

// miss fails the test as an agent-behaviour outcome.
func (l *liveTeam) miss(format string, args ...any) {
	l.t.Helper()
	l.finish(agentMiss(format, args...))
}

func healthyReport() teamFailureReport {
	return teamFailureReport{
		Processes:  []diagnosticProcess{{Name: "pm.log", Ready: true}},
		Deliveries: []diagnosticDelivery{{ID: "d1", State: "completed"}},
	}
}

func TestOutcomeVerdict(t *testing.T) {
	miss := agentMiss("missing required repository notes: pm")
	exhausted := diagnosticDelivery{ID: "root", Kind: "until-done", State: "input-required", Detail: "continuation deadline exhausted; inspect existing work"}
	working := diagnosticDelivery{ID: "w", State: "accepted", DownstreamState: "TASK_STATE_WORKING"}
	with := func(d ...diagnosticDelivery) func(*teamFailureReport) {
		return func(r *teamFailureReport) { r.Deliveries = append(r.Deliveries, d...) }
	}
	for _, tc := range []struct {
		name   string
		err    error
		mutate func(*teamFailureReport)
		want   bool
	}{
		{"healthy sentinel", miss, func(*teamFailureReport) {}, true},
		{"wrapped sentinel", fmt.Errorf("verify: %w", miss), func(*teamFailureReport) {}, true},
		{"plain error", errors.New("missing required repository notes: pm"), func(*teamFailureReport) {}, false},
		{"nil error", nil, func(*teamFailureReport) {}, false},
		{"no deliveries at all", miss, func(r *teamFailureReport) { r.Deliveries = nil }, false},
		{"exited ready process", miss, func(r *teamFailureReport) { r.Processes[0].Exited = true }, false},
		{"exited preflight process only", miss, func(r *teamFailureReport) { r.Processes = append(r.Processes, diagnosticProcess{Exited: true}) }, true},
		{"gateway failure", miss, func(r *teamFailureReport) { r.Processes[0].GatewayFailure = "ACP process exited" }, false},
		{"failed delivery", miss, with(diagnosticDelivery{ID: "x", State: "failed"}), false},
		{"uncertain delivery", miss, with(diagnosticDelivery{ID: "x", State: "uncertain"}), false},
		{"canceled delivery", miss, with(diagnosticDelivery{ID: "x", State: "canceled"}), false},
		{"rejected delivery", miss, with(diagnosticDelivery{ID: "x", State: "rejected"}), false},
		{"queued delivery", miss, with(diagnosticDelivery{ID: "x", State: "queued"}), false},
		{"submitted accepted task", miss, with(diagnosticDelivery{ID: "x", State: "accepted", DownstreamState: "TASK_STATE_SUBMITTED"}), false},
		{"accepted without observed task", miss, with(diagnosticDelivery{ID: "x", State: "accepted"}), false},
		{"gateway error detail", miss, with(diagnosticDelivery{ID: "x", State: "completed", DownstreamMessage: "ACP execution failed"}), false},
		{"slow in-flight allowance", miss, with(working), true},
		{"two in-flight deliveries", miss, with(working, diagnosticDelivery{ID: "w2", State: "accepted", DownstreamState: "TASK_STATE_WORKING"}), false},
		{"exhausted without progress", miss, with(exhausted), false},
		{"exhausted with failed turn", miss, with(exhausted, diagnosticDelivery{ID: "c", ParentID: "root", State: "failed"}), false},
		{"exhausted with progress", miss, with(exhausted, diagnosticDelivery{ID: "c", ParentID: "root", State: "completed"}), true},
		{"exhausted with progress and slow turn", miss, with(exhausted, diagnosticDelivery{ID: "c", ParentID: "root", State: "completed"}, working), true},
		{"input-required other detail", miss, with(diagnosticDelivery{ID: "x", Kind: "until-done", State: "input-required", Detail: "coordinator registration changed"}), false},
		{"diagnostic collection error", miss, func(r *teamFailureReport) { r.CollectionErrors = []string{"/api/v1/deliveries: HTTP 500"} }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := healthyReport()
			tc.mutate(&r)
			reason, got := outcomeVerdict(tc.err, r)
			if got != tc.want {
				t.Fatalf("verdict %t, want %t", got, tc.want)
			}
			if got && !strings.Contains(reason, "missing required repository notes") {
				t.Fatalf("reason lost: %q", reason)
			}
		})
	}
}

func TestAgentMissKeepsMessage(t *testing.T) {
	err := agentMiss("missing %s", "x")
	if err.Error() != "missing x" {
		t.Fatalf("message changed: %q", err)
	}
	root := errors.New("root")
	if !errors.Is(agentMiss("wrap: %w", root), root) {
		t.Fatal("wrapped cause lost")
	}
}

func TestUntilDoneOutcome(t *testing.T) {
	root := core.Delivery{ID: "root", Kind: "until-done", State: "input-required", Detail: "continuation deadline exhausted; x"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/deliveries") {
			json.NewEncoder(w).Encode([]core.DeliverySummary{{ID: "root", Kind: "until-done"}})
			return
		}
		json.NewEncoder(w).Encode(root)
	}))
	defer srv.Close()
	l := &liveTeam{t: t, api: srv.URL, client: srv.Client()}
	exit1 := exec.Command("sh", "-c", "exit 1").Run()
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"exit 1 with exhausted state", exit1, true},
		{"wrapped exit 1", fmt.Errorf("cli: %w", exit1), true},
		{"timeout", fmt.Errorf("bash: %w", context.DeadlineExceeded), false},
		{"required process exited", errors.New("required process pm.log exited after readiness"), false},
	} {
		var miss *agentOutcomeError
		if got := errors.As(l.untilDoneOutcome(tc.err), &miss); got != tc.want {
			t.Fatalf("%s: upgraded=%t, want %t", tc.name, got, tc.want)
		}
	}
	root.Detail = "coordinator registration changed"
	if errors.As(l.untilDoneOutcome(exit1), new(*agentOutcomeError)) {
		t.Fatal("other input-required detail upgraded")
	}
	root.State = "failed"
	root.Detail = "continuation deadline exhausted"
	if errors.As(l.untilDoneOutcome(exit1), new(*agentOutcomeError)) {
		t.Fatal("failed state upgraded")
	}
}

func TestGuardedDrift(t *testing.T) {
	v, w := "a", "b"
	var miss *agentOutcomeError
	if !errors.As(guardedDrift(&w, 1, v, 1), &miss) {
		t.Fatal("rewritten value not an agent miss")
	}
	if err := guardedDrift(&v, 2, v, 1); err == nil || errors.As(err, &miss) {
		t.Fatal("bare revision change must stay a hard failure")
	}
	if err := guardedDrift(nil, 1, v, 1); err == nil || errors.As(err, &miss) {
		t.Fatal("deleted value must stay a hard failure")
	}
	if guardedDrift(&v, 1, v, 1) != nil {
		t.Fatal("unchanged entry flagged")
	}
}

func TestTestFailed(t *testing.T) {
	exit1 := exec.Command("sh", "-c", "exit 1").Run()
	exit2 := exec.Command("sh", "-c", "exit 2").Run()
	if !testFailed(exit1, []byte("--- FAIL: TestX")) {
		t.Fatal("genuine test failure missed")
	}
	for _, c := range []struct {
		err error
		out string
	}{{exit1, "cannot find module"}, {exit2, "--- FAIL"}, {context.DeadlineExceeded, "--- FAIL"}, {nil, ""}} {
		if testFailed(c.err, []byte(c.out)) {
			t.Fatalf("infrastructure failure accepted: %v %q", c.err, c.out)
		}
	}
}

func TestUntilDoneExhausted(t *testing.T) {
	if !untilDoneExhausted("until-done", "input-required", "continuation deadline exhausted; inspect") {
		t.Fatal("exhausted continuation not recognized")
	}
	for _, c := range [][3]string{{"until-done", "failed", "continuation deadline exhausted"}, {"until-done", "input-required", "waiting"}, {"direct", "input-required", "continuation deadline exhausted"}} {
		if untilDoneExhausted(c[0], c[1], c[2]) {
			t.Fatalf("unrelated delivery recognized: %v", c)
		}
	}
}

func TestWorkflowEscape(t *testing.T) {
	if got := workflowEscape("a%b\nc"); got != "a%25b%0Ac" {
		t.Fatalf("unescaped workflow command data: %q", got)
	}
}

// stateMiss treats only a never-written state entry (HTTP 404) as the agents'
// omission; any other lookup error is a transport or product failure.
func (l *liveTeam) stateMiss(what string, err error) {
	l.t.Helper()
	if err.Error() == "HTTP 404" {
		l.miss("%s: %v", what, err)
	}
	l.t.Fatalf("%s: %v", what, err)
}
