//go:build linux

package acp

import (
	"context"
	"os/exec"
	"runtime"
	"syscall"
)

// StartManaged ties the direct ACP child to a dedicated daemon OS thread.
// Linux parent-death signaling is thread-relative; the thread must remain
// alive for the lifetime of the subprocess. No automatic respawn.
func StartManaged(ctx context.Context, id string, cmd *exec.Cmd) (*Runtime, error) {
	type result struct {
		r   *Runtime
		err error
	}
	ready := make(chan result, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL, Setpgid: true}
		r, err := Start(ctx, id, cmd)
		ready <- result{r, err}
		if err == nil {
			<-r.done
		}
	}()
	v := <-ready
	return v.r, v.err
}
