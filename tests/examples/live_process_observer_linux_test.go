//go:build linux

package examples_test

import (
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLiveObserverDetachesOnRequiredProcessExit(t *testing.T) {
	l := &liveTeam{t: t, run: t.TempDir(), client: &http.Client{Timeout: time.Second}}
	// A failed preflight may be retried before activation; it must not
	// poison an otherwise healthy observation.
	preflight := l.spawn("quality-0", l.run, nil, "sh", "-c", "exit 1")
	<-preflight.done
	out, err := l.observeCommand(l.run, time.Second, nil, "sh", "-c", "printf ok")
	if err != nil || string(out) != "ok" {
		t.Fatalf("preflight poisoned observer: %q %v", out, err)
	}
	// Simulate a ready gateway that permanently retires mid-command.
	gateway := l.spawn("quality-1", l.run, nil, "sleep", "60")
	gateway.ready = true
	start := time.Now()
	trigger := make(chan struct{})
	go func() {
		defer close(trigger)
		time.Sleep(500 * time.Millisecond)
		_ = gateway.cmd.Process.Kill()
	}()
	_, err = l.observeCommand(l.run, 10*time.Second, nil, "sleep", "60")
	<-trigger
	if err == nil || !strings.Contains(err.Error(), "required process quality-1.log exited after readiness") || !strings.Contains(err.Error(), "no automatic replay") {
		t.Fatalf("missing required process diagnostic: %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("observer waited for objective deadline")
	}
	select {
	case <-gateway.done:
	default:
		t.Fatal("exit not observed")
	}
	if gateway.exitedAt.IsZero() {
		t.Fatal("missing process exit timestamp")
	}
	// No restart or second submission is performed by the observer.
	if len(l.processes) != 2 {
		t.Fatal("observer started unexpected processes")
	}
	if got := l.requiredProcessError(); got == nil {
		t.Fatal("later observation ignored dead required process")
	}
}

func TestLiveObserverPreservesCommandFailure(t *testing.T) {
	l := &liveTeam{t: t, run: t.TempDir()}
	out, err := l.observeCommand(l.run, time.Second, nil, "sh", "-c", "printf evidence; exit 7")
	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != 7 || string(out) != "evidence" {
		t.Fatalf("unexpected command result: %q %v", out, err)
	}
	_, err = l.observeCommand(filepath.Clean(l.run), 100*time.Millisecond, nil, "sleep", "60")
	if err == nil || !strings.Contains(err.Error(), "deadline exceeded") {
		t.Fatalf("missing deadline: %v", err)
	}
}
