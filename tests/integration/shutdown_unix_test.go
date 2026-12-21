//go:build unix

package integration_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestDaemonSignalShutdownPreservesState(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "agentiplexd")
	if out, err := exec.Command("go", "build", "-o", bin, "github.com/tbrandenburg/agentiplex/cmd/agentiplexd").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	for _, sig := range []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			dir := t.TempDir()
			start := func(name string) (string, func(os.Signal)) {
				t.Helper()
				ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
				t.Cleanup(cancel)
				logPath := filepath.Join(dir, name+".log")
				log, err := os.Create(logPath)
				if err != nil {
					t.Fatal(err)
				}
				cmd := exec.CommandContext(ctx, bin, "--listen", "127.0.0.1:0", "--broker-mode", "embedded", "--storage", filepath.Join(dir, "data"), "--dashboard=false")
				cmd.Stderr, cmd.Stdout = log, log
				err = cmd.Start()
				_ = log.Close()
				if err != nil {
					t.Fatal(err)
				}
				done := make(chan error, 1)
				go func() { done <- cmd.Wait(); close(done) }()
				t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
				readLog := func() string {
					raw, _ := os.ReadFile(logPath)
					return string(raw)
				}
				stop := func(s os.Signal) {
					t.Helper()
					if err := cmd.Process.Signal(s); err != nil {
						t.Fatal(err)
					}
					select {
					case err := <-done:
						if err != nil {
							t.Fatalf("shutdown: %v\n%s", err, readLog())
						}
					case <-time.After(20 * time.Second):
						t.Fatalf("shutdown timed out\n%s", readLog())
					}
					if text := readLog(); !strings.Contains(text, "agentiplexd shutting down") || !strings.Contains(text, "signal="+s.String()) && !strings.Contains(text, "signal=\""+s.String()+"\"") {
						t.Fatalf("missing shutdown reason: %s", text)
					}
				}
				for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
					text := readLog()
					for _, line := range strings.Split(text, "\n") {
						if m := listenRe.FindStringSubmatch(line); m != nil && strings.Contains(line, "agentiplexd ready") {
							return "http://" + m[1], stop
						}
					}
					select {
					case err := <-done:
						t.Fatalf("daemon exited before ready: %v\n%s", err, text)
					default:
					}
				}
				t.Fatalf("daemon did not become ready\n%s", readLog())
				return "", nil
			}
			api, stop := start("first")
			const path = "/api/v1/state/shutdown/evidence"
			if code := call(t, "PUT", api+path, map[string]any{"value": "retain me", "revision": 0}, nil); code/100 != 2 {
				t.Fatalf("put state: %d", code)
			}
			stop(sig)
			api, stop = start("restart")
			var got struct {
				Value    string `json:"value"`
				Revision uint64 `json:"revision"`
			}
			if code := call(t, "GET", api+path, nil, &got); code != 200 || got.Value != "retain me" || got.Revision == 0 {
				t.Fatalf("state after restart: %d %+v", code, got)
			}
			stop(syscall.SIGTERM)
		})
	}
}
