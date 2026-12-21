// Command runsummary aggregates per-run result JSON files of the A/B
// repository-team comparison into a Markdown table. It reads recorded results
// only; it never starts agents and is not part of the Agentiplex CLI.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type run struct {
	Condition      string `json:"condition"`
	Attempt        int    `json:"attempt"`
	State          string `json:"state"`
	Engineering    string `json:"engineering"`
	Compliance     string `json:"compliance"`
	ElapsedSeconds *int   `json:"elapsed_seconds"`
	Deliveries     *int   `json:"deliveries"`
	Evidence       string `json:"evidence"`
	Note           string `json:"note"`
}

const notVerified = "not-verified"

var states = []string{"successful", "failed", "blocked", "timed-out", "unavailable"}

// status never reports success without an independently verified engineering
// outcome and a retained evidence reference.
func (r run) status() string {
	if !slices.Contains(states, r.State) {
		return notVerified
	}
	if r.State == "successful" && (r.Engineering != "passed" || strings.TrimSpace(r.Evidence) == "") {
		return notVerified
	}
	return r.State
}

func load(dir string) ([]run, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(files) == 0 {
		return nil, fmt.Errorf("no run result files in %s", dir)
	}
	slices.Sort(files)
	var runs []run
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var r run
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		if r.Condition != "A" && r.Condition != "B" {
			return nil, fmt.Errorf("%s: condition must be A or B", f)
		}
		runs = append(runs, r)
	}
	return runs, nil
}

func opt(n *int) string {
	if n == nil {
		return "n/a"
	}
	return fmt.Sprint(*n)
}

func table(runs []run) string {
	var b strings.Builder
	b.WriteString("| Condition | Runs | Successful | Failed | Blocked | Timed out | Unavailable | NOT VERIFIED | Contract compliance passed |\n|---|---|---|---|---|---|---|---|---|\n")
	for _, c := range []string{"A", "B"} {
		count := map[string]int{}
		n, comp := 0, 0
		for _, r := range runs {
			if r.Condition != c {
				continue
			}
			n++
			count[r.status()]++
			if r.Compliance == "passed" && r.status() == "successful" {
				comp++
			}
		}
		cell := "n/a"
		if c == "B" {
			cell = fmt.Sprintf("%d/%d", comp, n)
		}
		fmt.Fprintf(&b, "| %s | %d | %d | %d | %d | %d | %d | %d | %s |\n", c, n, count["successful"], count["failed"], count["blocked"], count["timed-out"], count["unavailable"], count[notVerified], cell)
	}
	b.WriteString("\n| Run | Status | Engineering | Compliance | Elapsed s | Deliveries |\n|---|---|---|---|---|---|\n")
	for _, r := range runs {
		fmt.Fprintf(&b, "| %s%d | %s | %s | %s | %s | %s |\n", r.Condition, r.Attempt, r.status(), r.Engineering, r.Compliance, opt(r.ElapsedSeconds), opt(r.Deliveries))
	}
	return b.String()
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: runsummary RESULTS_DIR")
		os.Exit(2)
	}
	runs, err := load(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Print(table(runs))
}
