package examples_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

var (
	summaryBin  string
	summaryOnce sync.Once
	summaryErr  error
)

// These tests use fixture result files only: no model provider and no live
// agent collaboration is exercised.

func summaryTool(t *testing.T) string {
	t.Helper()
	summaryOnce.Do(func() {
		dir, err := os.MkdirTemp("", "runsummary-")
		if err != nil {
			summaryErr = err
			return
		}
		summaryBin = filepath.Join(dir, "runsummary")
		if out, err := exec.Command("go", "build", "-o", summaryBin, "./runsummary").CombinedOutput(); err != nil {
			summaryErr = fmt.Errorf("%v\n%s", err, out)
		}
	})
	if summaryErr != nil {
		t.Fatalf("build runsummary: %v", summaryErr)
	}
	return summaryBin
}

func summarize(t *testing.T, files map[string]string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out, err := exec.Command(summaryTool(t), dir).CombinedOutput()
	return string(out), err
}

func result(cond, state, eng, evidence string) string {
	return `{"condition":"` + cond + `","attempt":1,"state":"` + state + `","engineering":"` + eng + `","compliance":"passed","elapsed_seconds":60,"evidence":"` + evidence + `"}`
}

func TestRunSummaryStates(t *testing.T) {
	for _, tc := range []struct{ state, eng, evidence, row, column string }{
		{"successful", "passed", "a.log", "| A1 | successful |", "| A | 1 | 1 | 0 | 0 | 0 | 0 | 0 |"},
		{"failed", "failed", "a.log", "| A1 | failed |", "| A | 1 | 0 | 1 | 0 | 0 | 0 | 0 |"},
		{"blocked", "not-demonstrated", "a.log", "| A1 | blocked |", "| A | 1 | 0 | 0 | 1 | 0 | 0 | 0 |"},
		{"timed-out", "not-demonstrated", "a.log", "| A1 | timed-out |", "| A | 1 | 0 | 0 | 0 | 1 | 0 | 0 |"},
		{"unavailable", "not-demonstrated", "a.log", "| A1 | unavailable |", "| A | 1 | 0 | 0 | 0 | 0 | 1 | 0 |"},
		{"successful", "passed", "", "| A1 | not-verified |", "| A | 1 | 0 | 0 | 0 | 0 | 0 | 1 |"},
		{"successful", "not-demonstrated", "a.log", "| A1 | not-verified |", "| A | 1 | 0 | 0 | 0 | 0 | 0 | 1 |"},
		{"done", "passed", "a.log", "| A1 | not-verified |", "| A | 1 | 0 | 0 | 0 | 0 | 0 | 1 |"},
	} {
		out, err := summarize(t, map[string]string{"A1.json": result("A", tc.state, tc.eng, tc.evidence)})
		if err != nil || !strings.Contains(out, tc.row) || !strings.Contains(out, tc.column) {
			t.Fatalf("state %q eng %q evidence %q: err=%v\n%s", tc.state, tc.eng, tc.evidence, err, out)
		}
	}
}

func TestRunSummaryMixedConditionsAndCompliance(t *testing.T) {
	out, err := summarize(t, map[string]string{
		"A1.json": result("A", "successful", "passed", "a1.log"),
		"A2.json": result("A", "failed", "failed", "a2.log"),
		"B1.json": result("B", "successful", "passed", "b1.log"),
		"B2.json": result("B", "timed-out", "not-demonstrated", "b2.log"),
		"B3.json": result("B", "successful", "passed", ""),
	})
	if err != nil {
		t.Fatal(err, out)
	}
	for _, want := range []string{"| A | 2 | 1 | 1 | 0 | 0 | 0 | 0 | n/a |", "| B | 3 | 1 | 0 | 0 | 1 | 0 | 1 | 1/3 |"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q\n%s", want, out)
		}
	}
}

func TestRunSummaryRejectsBadInput(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"malformed": {"x.json": "{"},
		"condition": {"x.json": result("C", "failed", "failed", "x")},
		"empty":     {},
	} {
		if out, err := summarize(t, files); err == nil {
			t.Fatalf("%s accepted:\n%s", name, out)
		}
	}
}
