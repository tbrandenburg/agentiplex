package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/tbrandenburg/agentiplex/internal/adapters/acp"
	"github.com/tbrandenburg/agentiplex/internal/adapters/execution"
)

var envName = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]*$")

func validEnvName(s string) bool { return envName.MatchString(s) }
func reservedRuntimeEnv(s string) bool {
	u := strings.ToUpper(s)
	return strings.HasPrefix(u, "AGENTIPLEX_") || strings.HasPrefix(u, "NATS_") || strings.HasPrefix(u, "XDG_") || u == "HOME" || u == "PATH" || u == "TMPDIR" || u == "USER" || u == "LANG" || u == "LC_ALL" || strings.HasPrefix(u, "GIT_CONFIG_") || u == "GIT_TERMINAL_PROMPT" || u == "LD_PRELOAD" || u == "LD_LIBRARY_PATH" || u == "BASH_ENV" || u == "ENV"
}

func runtimeEnvironment(home string, pass []string) ([]string, error) {
	env := []string{"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"), "XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"), "XDG_STATE_HOME=" + filepath.Join(home, ".local", "state"), "XDG_CACHE_HOME=" + filepath.Join(home, ".cache"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0"}
	for _, name := range []string{"PATH", "LANG", "LC_ALL", "USER", "TMPDIR"} {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	for _, name := range pass {
		v, ok := os.LookupEnv(name)
		if !ok {
			return nil, fmt.Errorf("missing explicitly forwarded environment variable %s", name)
		}
		env = append(env, name+"="+v)
	}
	return env, nil
}

// runtimeCommand resolves the executable to an absolute path and gives the
// child a private persistent HOME and the minimal environment. Nothing else is inherited.
func runtimeCommand(root, id string, spec RuntimeSpec) (*exec.Cmd, error) {
	path, err := exec.LookPath(spec.Command[0])
	if err != nil {
		return nil, err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	home := filepath.Join(root, id)
	env, err := runtimeEnvironment(home, spec.PassEnv)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(path, spec.Command[1:]...)
	cmd.Env = env
	cmd.Dir = home
	return cmd, nil
}

func configHash(s RuntimeSpec, cwd string) string {
	// Hash only configuration, never secret values. Sort the environment names
	// so reordering a list does not invalidate a binding.
	s.PassEnv = append([]string(nil), s.PassEnv...)
	sort.Strings(s.PassEnv)
	raw, _ := json.Marshal(struct {
		Runtime RuntimeSpec
		Cwd     string
	}{s, cwd})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func privateDir(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("ACP state directory must be private: %s", path)
	}
	return nil
}

// configureACP runs before worker recovery. A local runtime is operator-owned
// configuration, not a user/agent-provided executable. The existing registry
// is the sole source of truth for native session binding and intent.
func (b *Bus) configureACP(ctx context.Context, reg Registry) error {
	agents, err := b.Agents("", "")
	if err != nil {
		return err
	}
	for _, a := range agents {
		if a.dedicated() && !b.cfg.AllowCommandACP {
			return fmt.Errorf("persisted command-backed ACP agent %s requires command registration to be enabled; refusing to discard binding", a.ID)
		}
	}
	if len(reg.Runtimes) == 0 && !b.cfg.AllowCommandACP {
		for _, a := range agents {
			if a.ACP != nil {
				return fmt.Errorf("persisted ACP agent %s requires its runtime declaration; refusing to discard binding", a.ID)
			}
		}
		return nil
	}
	if runtime.GOOS != "linux" || b.cfg.BrokerMode != "embedded" || b.cfg.BrokerSync != 0 {
		return errors.New("managed ACP requires Linux and embedded broker.sync=always")
	}
	// Preflight every command, environment and canonical directory before
	// starting any child or creating an intent.
	root, err := filepath.Abs(filepath.Join(b.cfg.Storage, "acp", b.cfg.Namespace))
	if err != nil {
		return err
	}
	// Persisted dynamic ACP bindings are revalidated like declared ones, from
	// their stored runtime and cwd; a missing runtime declaration is fatal.
	// A command-backed binding persists its exact resolved command: it is
	// restored as its own dedicated runtime, never re-resolved from PATH. A blocked one
	// has no usable session, so no child is started for it.
	specs := map[string]AgentSpec{}
	runtimes := map[string]RuntimeSpec{}
	for id, spec := range reg.Runtimes {
		runtimes[id] = spec
	}
	dedicated := map[string]string{} // dedicated runtime ID -> owning agent
	for id, spec := range reg.Agents {
		if spec.Runtime != "" {
			specs[id] = spec
		}
	}
	for _, a := range agents {
		if a.dedicated() {
			if a.ACP.Blocked != "" {
				continue
			}
			if _, declared := reg.Agents[a.ID]; declared || a.ACP.Runtime != commandRuntimeID(a.ID) {
				return fmt.Errorf("agent %s: refusing to retarget persisted ACP binding", a.ID)
			}
			runtimes[a.ACP.Runtime] = RuntimeSpec{Protocol: "acp", Command: a.ACP.Command}
			dedicated[a.ACP.Runtime] = a.ID
			specs[a.ID] = AgentSpec{Runtime: a.ACP.Runtime, Cwd: a.ACP.Cwd}
			continue
		}
		if _, ok := reg.Agents[a.ID]; !ok && a.ACP != nil {
			if _, ok := reg.Runtimes[a.ACP.Runtime]; !ok {
				return fmt.Errorf("persisted ACP agent %s requires runtime %s; refusing to discard binding", a.ID, a.ACP.Runtime)
			}
			specs[a.ID] = AgentSpec{Runtime: a.ACP.Runtime, Cwd: a.ACP.Cwd}
		}
	}
	sids := make([]string, 0, len(specs))
	for id := range specs {
		sids = append(sids, id)
	}
	sort.Strings(sids)
	cwds := map[string]string{}
	hashes := map[string]string{}
	commands := map[string]*exec.Cmd{}
	ids := make([]string, 0, len(runtimes))
	for id, spec := range runtimes {
		ids = append(ids, id)
		cmd, err := runtimeCommand(root, id, spec)
		if err != nil {
			return fmt.Errorf("runtime %s: %w", id, err)
		}
		commands[id] = cmd
	}
	sort.Strings(ids)
	for _, id := range sids {
		spec := specs[id]
		cwd, err := canonicalCwd(spec.Cwd)
		if err != nil {
			return fmt.Errorf("agent %s cwd: %w", id, err)
		}
		cwds[id] = cwd
		hashes[id] = configHash(runtimes[spec.Runtime], cwd)
	}
	existing := map[string]Agent{}
	for _, a := range agents {
		existing[a.ID] = a
		if a.Protocol == "ahp" {
			continue
		} // configureAHP has already checked persisted AHP bindings
		if a.dedicated() && a.ACP.Blocked != "" {
			continue
		} // inert intent; removable once the daemon is up
		if a.ACP == nil {
			if spec, ok := reg.Agents[a.ID]; ok && (spec.Runtime != "" || spec.AHPHost != "" || protocolOf(a.Protocol) != "a2a" || !sameCard(spec.URL, a.CardURL)) {
				return fmt.Errorf("agent %s: refusing to retarget persisted A2A registration", a.ID)
			}
			continue
		}
		spec, ok := specs[a.ID]
		if !ok || spec.Runtime != a.ACP.Runtime || cwds[a.ID] != a.ACP.Cwd || hashes[a.ID] != a.ACP.ConfigHash {
			return fmt.Errorf("agent %s: refusing to retarget persisted ACP binding", a.ID)
		}
	}
	// Accepted/attempting ACP v1 turns cannot be recovered from session/load.
	// Quarantine their session durably before any queued work can run.
	deliveryKeys, err := keys(b.store.Deliveries)
	if err != nil {
		return err
	}
	for _, key := range deliveryKeys {
		d, err := b.rawDelivery(key)
		if err != nil {
			return err
		}
		if d.Protocol != "acp" || (d.State != "attempting" && d.State != "accepted" && d.State != "uncertain") {
			continue
		}
		id := d.Target
		if d.AssignedAgent != "" {
			id = d.AssignedAgent
		}
		a, ok := existing[id]
		if !ok || a.ACP == nil || a.ACP.Blocked != "" || a.Endpoint != d.Endpoint {
			continue
		}
		a.ACP.Blocked = "previous ACP turn outcome unknown; operator reconciliation required"
		a.Reachability = "unreachable"
		if a, err = b.writeACPAgent(a, false); err != nil {
			return err
		}
		existing[id] = a
	}
	if err = privateDir(root); err != nil {
		return err
	}
	b.localRuntimes = acp.NewRuntimes()
	b.adapters["acp"] = b.localRuntimes
	for _, id := range ids {
		if owner, ok := dedicated[id]; ok && existing[owner].ACP.Blocked != "" {
			continue
		}
		cmd := commands[id]
		if err = privateDir(cmd.Dir); err != nil {
			return err
		}
		setup, cancel := context.WithTimeout(ctx, b.cfg.Timeout)
		rt, err := acp.StartManaged(setup, id, cmd)
		cancel()
		if err != nil {
			return fmt.Errorf("runtime %s: %w", id, err)
		}
		if err = b.localRuntimes.Add(id, rt); err != nil {
			rt.Close()
			return err
		}
	}
	b.acpSpecs = reg.Runtimes
	for _, id := range sids {
		a, found := existing[id]
		if found && a.ACP.Blocked != "" {
			continue
		}
		if err = b.provisionACP(ctx, id, specs[id].Runtime, cwds[id], hashes[id], a, found); err != nil {
			return err
		}
	}
	return nil
}

func canonicalCwd(cwd string) (string, error) {
	if !filepath.IsAbs(cwd) {
		return "", errors.New("must be absolute")
	}
	cwd, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(cwd)
	if err != nil || !info.IsDir() {
		return "", errors.New("must be an existing directory")
	}
	return cwd, nil
}

// provisionACP is the single provisioning step for startup and dynamic
// registration: it loads the exact persisted session, or records intent before
// session/new and commits the native ID. A found session that cannot be loaded
// is marked unreachable and never replaced.
func (b *Bus) provisionACP(ctx context.Context, id, runtime, cwd, hash string, a Agent, found bool) error {
	rt := b.localRuntimes.Get(runtime)
	if rt == nil {
		return fmt.Errorf("agent %s: runtime %s is not running", id, runtime)
	}
	meta := execution.Metadata{Name: id}
	setup, cancel := context.WithTimeout(ctx, b.cfg.Timeout)
	defer cancel()
	if found {
		_, sessionID, ok := strings.Cut(a.Endpoint, "/")
		if !ok || sessionID == "" {
			return fmt.Errorf("agent %s: invalid persisted ACP session", id)
		}
		target, err := rt.LoadSession(setup, cwd, sessionID, meta)
		a.Reachability = "reachable"
		if err != nil || target != a.Endpoint {
			a.Reachability = "unreachable"
		} // never replace an unavailable native session
		_, err = b.writeACPAgent(a, false)
		return err
	}
	// Record intent before session/new. A crash or error between the RPC
	// and committing its ID leaves a blocked registry entry, not a retry.
	a = Agent{ID: id, Protocol: "acp", Metadata: &meta, Reachability: "unreachable", ACP: &ACPBinding{Runtime: runtime, Cwd: cwd, ConfigHash: hash, Blocked: "session creation outcome unknown; operator reconciliation required"}}
	a, err := b.writeACPAgent(a, true)
	if err != nil {
		return err
	}
	_, err = b.commitACP(setup, rt, a, cwd, meta)
	return err
}

func (b *Bus) commitACP(ctx context.Context, rt *acp.Runtime, a Agent, cwd string, meta execution.Metadata) (Agent, error) {
	target, err := rt.NewSession(ctx, cwd, meta)
	if err != nil {
		return a, fmt.Errorf("agent %s provisioning: %w; intent retained", a.ID, err)
	}
	a.Endpoint, a.CardURL, a.Capacity = target, target, target
	a.ACP.Blocked = ""
	a.Reachability = "reachable"
	if a, err = b.writeACPAgent(a, false); err != nil {
		return a, err
	}
	b.emit("agent.registered", a.ID, "", "")
	return a, nil
}

// registerACP adds a session to an already-running approved runtime. Intent is
// created atomically under b.mu (duplicates conflict there; removal of the ID
// is refused while provisioning); the RPC runs outside the lock.
func (b *Bus) registerACP(ctx context.Context, id, runtime, cwd string) (Agent, error) {
	if !validID.MatchString(id) {
		return Agent{}, fmt.Errorf("%w: invalid agent ID", ErrInvalid)
	}
	spec, ok := b.acpSpecs[runtime]
	rt := b.localRuntimes.Get(runtime)
	if !ok || rt == nil {
		return Agent{}, fmt.Errorf("%w: unknown runtime %q", ErrInvalid, runtime)
	}
	cwd, err := canonicalCwd(cwd)
	if err != nil {
		return Agent{}, fmt.Errorf("%w: cwd: %v", ErrInvalid, err)
	}
	meta := execution.Metadata{Name: id}
	a := Agent{ID: id, Protocol: "acp", Metadata: &meta, Reachability: "unreachable", ACP: &ACPBinding{Runtime: runtime, Cwd: cwd, ConfigHash: configHash(spec, cwd), Blocked: "session creation outcome unknown; operator reconciliation required"}}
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
	setup, cancel := context.WithTimeout(b.ctx, b.cfg.Timeout)
	defer cancel()
	a, err = b.commitACP(setup, rt, a, cwd, meta)
	b.mu.Lock()
	delete(b.provisioning, id)
	b.mu.Unlock()
	return a, err
}

// writeACPAgent persists a stamped copy and returns it, so callers report the stored record.
func (b *Bus) writeACPAgent(a Agent, create bool) (Agent, error) {
	now := time.Now().UTC()
	a.ObservedAt = &now
	a.UpdatedAt = now
	a.Metadata = &execution.Metadata{Name: a.ID} // never persist the read-time declared overlay as the base
	raw, err := json.Marshal(a)
	if err != nil {
		return a, err
	}
	if create {
		_, err = b.store.Registry.Create(a.ID, raw)
	} else {
		_, err = b.store.Registry.Put(a.ID, raw)
	}
	return a, err
}

// Quarantine before settling an ambiguous managed ACP delivery, so retention
// of old delivery records cannot accidentally make the session usable again.
// Keep the original reservation until the registry write succeeds.
func (b *Bus) quarantineACP(d *Delivery) error {
	if d.Protocol != "acp" || b.localRuntimes == nil {
		return nil
	}
	b.localRuntimes.Block(d.Endpoint)
	b.mu.Lock()
	defer b.mu.Unlock()
	id := d.Target
	if d.AssignedAgent != "" {
		id = d.AssignedAgent
	}
	a, err := b.Agent(id)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if a.ACP == nil || a.Endpoint != d.Endpoint || a.ACP.Blocked != "" {
		return nil
	}
	a.ACP.Blocked = "previous ACP turn outcome unknown; operator reconciliation required"
	a.Reachability = "unreachable"
	_, err = b.writeACPAgent(a, false)
	return err
}
