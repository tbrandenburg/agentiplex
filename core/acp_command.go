package core

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/nats-io/nats.go"
	"github.com/tbrandenburg/agentiplex/internal/adapters/acp"
	"github.com/tbrandenburg/agentiplex/internal/adapters/execution"
)

const maxCommandArgs = 64

// commandRuntimeID is the dedicated runtime of one command-backed agent. Static
// runtime IDs cannot contain a dot (validID), so the namespaces never collide.
func commandRuntimeID(agent string) string { return "cmd." + agent }

// registerCommandACP owns exactly one child process and one session for id. The
// blocked intent, including the exact resolved command, is fsynced before any
// spawn or session/new. Process and RPC waits run outside b.mu.
func (b *Bus) registerCommandACP(ctx context.Context, id, cwd string, argv []string) (Agent, error) {
	if !b.cfg.AllowCommandACP || b.localRuntimes == nil {
		return Agent{}, ErrDisabled
	}
	if !validID.MatchString(id) {
		return Agent{}, fmt.Errorf("%w: invalid agent ID", ErrInvalid)
	}
	if len(argv) == 0 || len(argv) > maxCommandArgs || strings.TrimSpace(argv[0]) == "" {
		return Agent{}, fmt.Errorf("%w: invalid command", ErrInvalid)
	}
	for _, arg := range argv {
		if strings.ContainsRune(arg, 0) {
			return Agent{}, fmt.Errorf("%w: invalid command argument", ErrInvalid)
		}
	}
	if err := b.ctx.Err(); err != nil {
		return Agent{}, err
	}
	cwd, err := canonicalCwd(cwd)
	if err != nil {
		return Agent{}, fmt.Errorf("%w: cwd: %v", ErrInvalid, err)
	}
	exe, err := exec.LookPath(argv[0])
	if err == nil {
		exe, err = filepath.Abs(exe)
	}
	if err != nil {
		return Agent{}, fmt.Errorf("%w: command: %v", ErrInvalid, err)
	}
	spec := RuntimeSpec{Protocol: "acp", Command: append([]string{exe}, argv[1:]...)}
	root, err := filepath.Abs(filepath.Join(b.cfg.Storage, "acp", b.cfg.Namespace))
	if err != nil {
		return Agent{}, err
	}
	rid := commandRuntimeID(id)
	cmd, err := runtimeCommand(root, rid, spec)
	if err != nil {
		return Agent{}, fmt.Errorf("%w: command: %v", ErrInvalid, err)
	}
	meta := execution.Metadata{Name: id}
	a := Agent{ID: id, Protocol: "acp", Metadata: &meta, Reachability: "unreachable", ACP: &ACPBinding{Runtime: rid, Command: spec.Command, Cwd: cwd, ConfigHash: configHash(spec, cwd), Blocked: "session creation outcome unknown; operator reconciliation required"}}
	b.mu.Lock()
	if b.provisioning == nil {
		b.provisioning = map[string]bool{}
	}
	if _, declared := b.registrationLimits[id]; declared {
		b.mu.Unlock()
		return Agent{}, ErrConflict
	}
	if a, err = b.writeACPAgent(a, true); err != nil {
		b.mu.Unlock()
		if errors.Is(err, nats.ErrKeyExists) {
			return Agent{}, ErrConflict
		}
		return Agent{}, err
	}
	b.provisioning[id] = true
	b.mu.Unlock()
	defer func() { b.mu.Lock(); delete(b.provisioning, id); b.mu.Unlock() }()
	setup, cancel := context.WithTimeout(b.ctx, b.cfg.Timeout)
	defer cancel()
	if err = privateDir(root); err == nil {
		err = privateDir(cmd.Dir)
	}
	if err != nil {
		return Agent{}, err
	} // intent retained
	rt, err := acp.StartManaged(setup, rid, cmd)
	if err != nil {
		// Initialization failed and the child is reaped: session/new was never sent,
		// so nothing can exist natively and the ID is released for a retry.
		b.mu.Lock()
		if derr := b.store.Registry.Delete(id); derr != nil {
			err = fmt.Errorf("%w; blocked intent retained: %v", err, derr)
		}
		b.mu.Unlock()
		return Agent{}, fmt.Errorf("%w: cannot start ACP command: %v", ErrInvalid, err)
	}
	if err = b.localRuntimes.Add(rid, rt); err != nil {
		rt.Close()
		return Agent{}, err
	}
	a, err = b.commitACP(setup, rt, a, cwd, meta)
	if err != nil {
		// Ambiguous creation: stop and reap only this child; the blocked intent stays.
		if b.localRuntimes.Remove(rid) == rt {
			rt.Close()
		}
	}
	return a, err
}
