//go:build linux

package examples_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func TestLauncherShutdownIdentity(t *testing.T) {
	for _, tool := range []string{"bash", "ps", "awk", "sleep"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("missing %s: %v", tool, err)
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "pids")
	// The disposable fixture has the same session/group relationship as a
	// setsid command in a non-job-control launcher.
	cmd := exec.Command("sleep", "60")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	pid := strconv.Itoa(cmd.Process.Pid)
	record := exec.Command("ps", "-o", "pid=,lstart=", "-p", pid)
	record.Env = append(os.Environ(), "LC_ALL=C", "TZ=UTC")
	identity, err := record.Output()
	if err != nil {
		t.Fatal(err)
	}
	stop := func() (string, error) {
		out, err := exec.Command("bash", filepath.Join("..", "..", "examples", "down.sh"), dir).CombinedOutput()
		return string(out), err
	}
	write := func(value []byte) {
		t.Helper()
		if err := os.WriteFile(path, value, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, record, want string
	}{
		{"stale", pid + " incorrect\n", "Process identity changed"},
		{"legacy", pid + "\n", "Invalid or legacy PID record"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write([]byte(tc.record))
			if out, err := stop(); err == nil || !strings.Contains(out, tc.want) {
				t.Fatalf("unsafe record accepted: %v\n%s", err, out)
			}
			stat, err := exec.Command("ps", "-o", "stat=", "-p", pid).Output()
			if err != nil || strings.HasPrefix(strings.TrimSpace(string(stat)), "Z") {
				t.Fatalf("fixture was stopped: %q %v", stat, err)
			}
		})
	}
	write(identity)
	if out, err := stop(); err != nil || !strings.Contains(out, "Records retained") {
		t.Fatalf("shutdown: %v\n%s", err, out)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("active record not consumed: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "stopped-pids")); err != nil || string(got) != string(identity) {
		t.Fatalf("record not retained: %q %v", got, err)
	}
	if out, err := stop(); err == nil {
		t.Fatalf("repeat stop accepted: %s", out)
	}
}
