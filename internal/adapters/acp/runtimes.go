package acp

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/tbrandenburg/agentiplex/internal/adapters/execution"
)

// Runtimes routes opaque runtime/session targets to local managed processes.
// Insertion, removal and Close are synchronized because command-backed
// registrations add and reap processes while workers route requests. No lock
// is held while a child is waited for.
type Runtimes struct {
	mu     sync.RWMutex
	m      map[string]*Runtime
	closed bool
}

var _ execution.Adapter = (*Runtimes)(nil)

func NewRuntimes() *Runtimes { return &Runtimes{m: map[string]*Runtime{}} }

// Get returns nil for an unknown runtime, including on a nil receiver.
func (r *Runtimes) Get(id string) *Runtime {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.m[id]
}

// Add refuses duplicates and insertion after Close; the caller then owns and must close rt.
func (r *Runtimes) Add(id string, rt *Runtime) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return errors.New("ACP runtimes closed")
	}
	if r.m[id] != nil {
		return errors.New("duplicate ACP runtime")
	}
	r.m[id] = rt
	return nil
}

// Remove unregisters a runtime and returns it for the caller to close.
func (r *Runtimes) Remove(id string) *Runtime {
	r.mu.Lock()
	defer r.mu.Unlock()
	rt := r.m[id]
	delete(r.m, id)
	return rt
}

func (r *Runtimes) runtime(target string) *Runtime {
	id, _, ok := strings.Cut(target, "/")
	if !ok {
		return nil
	}
	return r.Get(id)
}
func (r *Runtimes) ResolveAgent(ctx context.Context, address string) (execution.AgentInfo, error) {
	if rt := r.runtime(address); rt != nil {
		return rt.ResolveAgent(ctx, address)
	}
	return execution.AgentInfo{}, errors.New("ACP runtime unavailable")
}
func (r *Runtimes) CapacityKey(target string) string { return target }
func (r *Runtimes) Submit(ctx context.Context, req execution.Request) (*execution.Result, error) {
	if rt := r.runtime(req.Target); rt != nil {
		return rt.Submit(ctx, req)
	}
	return nil, errors.New("ACP runtime unavailable")
}
func (r *Runtimes) Observe(ctx context.Context, ref execution.Ref) (*execution.Result, error) {
	if rt := r.runtime(ref.Target); rt != nil {
		return rt.Observe(ctx, ref)
	}
	return nil, execution.ErrLost
}
func (r *Runtimes) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.closed = true
	all := make([]*Runtime, 0, len(r.m))
	for _, rt := range r.m {
		all = append(all, rt)
	}
	r.m = map[string]*Runtime{}
	r.mu.Unlock()
	for _, rt := range all {
		rt.Close()
	}
}

func (r *Runtimes) Block(target string) {
	if rt := r.runtime(target); rt != nil {
		rt.mu.Lock()
		defer rt.mu.Unlock()
		if s := rt.sessions[target]; s != nil {
			s.blocked = true
		}
	}
}
