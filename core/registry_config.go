package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/tbrandenburg/agentiplex/internal/adapters/ahp"
	"github.com/tbrandenburg/agentiplex/internal/security"
	"go.yaml.in/yaml/v3"
)

// AgentSpec declares one static agent: where its native A2A card lives and the
// credential files bound to its ID. A2A descriptions and skills come from the card;
// ACP/AHP agents may declare them (Description, Skills) for discovery.
type AgentSpec struct {
	URL               string           `yaml:"url"`
	AHPHost           string           `yaml:"ahp_host"`
	AHPChat           string           `yaml:"ahp_chat"`
	Runtime           string           `yaml:"runtime"`
	Cwd               string           `yaml:"cwd"`
	TokenFile         string           `yaml:"token_file"`
	OutboundTokenFile string           `yaml:"outbound_token_file"`
	Registration      RegistrationSpec `yaml:"registration"`
	Description       string           `yaml:"description"`
	Skills            []AgentSkill     `yaml:"skills"`
}

// RegistrationSpec limits the number of live registrations owned by a named agent.
type RegistrationSpec struct {
	MaxAgents int `yaml:"max_agents"`
}

// Registry is the optional declarative startup provisioning (additive, never a deletion list).
type RuntimeSpec struct {
	Protocol string   `yaml:"protocol"`
	Command  []string `yaml:"command"`
	PassEnv  []string `yaml:"pass_env"`
}

type Registry struct {
	Runtimes                 map[string]RuntimeSpec `yaml:"-"`
	Namespace                any                    `yaml:"namespace"`
	HealthInterval           any                    `yaml:"health_interval"`
	AllowCommandRegistration any                    `yaml:"allow_command_registration"` // read by the daemon; see Config.AllowCommandACP
	Agents                   map[string]AgentSpec   `yaml:"agents"`
	Groups                   map[string][]string    `yaml:"groups"`
	Pools                    map[string][]string    `yaml:"pools"`
}

// ParseRegistry strictly decodes the registry block of a config file: unknown fields
// and duplicate keys are errors. An absent block yields an empty Registry.
func ParseRegistry(raw []byte) (Registry, error) {
	var top struct {
		Registry yaml.Node `yaml:"registry"`
		Runtimes yaml.Node `yaml:"runtimes"`
	}
	if err := yaml.Unmarshal(raw, &top); err != nil {
		return Registry{}, fmt.Errorf("registry: %w", err)
	}
	decode := func(node yaml.Node, out any) error {
		if node.Kind == 0 {
			return nil
		}
		block, err := yaml.Marshal(&node)
		if err != nil {
			return err
		}
		dec := yaml.NewDecoder(bytes.NewReader(block))
		dec.KnownFields(true)
		return dec.Decode(out)
	}
	var r Registry
	if err := decode(top.Registry, &r); err != nil {
		return Registry{}, fmt.Errorf("registry: %w", err)
	}
	if err := decode(top.Runtimes, &r.Runtimes); err != nil {
		return Registry{}, fmt.Errorf("runtimes: %w", err)
	}
	return r, r.Validate()
}

func (r Registry) ids() []string {
	ids := make([]string, 0, len(r.Agents))
	for id := range r.Agents {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Validate checks the declaration itself, without touching files or stored state.
func (r Registry) Validate() error {
	used := map[string]bool{}
	for id, s := range r.Runtimes {
		if !validID.MatchString(id) || s.Protocol != "acp" || len(s.Command) == 0 || strings.TrimSpace(s.Command[0]) == "" {
			return fmt.Errorf("runtimes.%s: expected acp protocol and nonempty command", id)
		}
		for _, arg := range s.Command {
			if strings.ContainsRune(arg, 0) {
				return fmt.Errorf("runtimes.%s: invalid command argument", id)
			}
		}
		seen := map[string]bool{}
		for _, name := range s.PassEnv {
			if !validEnvName(name) || seen[name] || reservedRuntimeEnv(name) {
				return fmt.Errorf("runtimes.%s: invalid or reserved pass_env name %q", id, name)
			}
			seen[name] = true
		}
	}
	for _, id := range r.ids() {
		s := r.Agents[id]
		if !validID.MatchString(id) {
			return fmt.Errorf("registry.agents.%q: invalid agent ID", id)
		}
		if err := s.validateDeclared(); err != nil {
			return fmt.Errorf("registry.agents.%s: %w", id, err)
		}
		if s.Registration.MaxAgents < 0 {
			return fmt.Errorf("registry.agents.%s.registration.max_agents: must be nonnegative", id)
		}
		if s.AHPHost != "" || s.AHPChat != "" {
			if s.URL != "" || s.Runtime != "" || s.Cwd != "" {
				return fmt.Errorf("registry.agents.%s: ahp_host/ahp_chat exclude url/runtime/cwd", id)
			}
			if _, err := ahp.Address(s.AHPHost, s.AHPChat); err != nil {
				return fmt.Errorf("registry.agents.%s: %w", id, err)
			}
			if s.OutboundTokenFile != "" && !strings.HasPrefix(s.AHPHost, "wss://") {
				return fmt.Errorf("registry.agents.%s: AHP outbound_token_file requires wss", id)
			}
		} else if s.Runtime != "" {
			if s.URL != "" || s.OutboundTokenFile != "" || !filepath.IsAbs(s.Cwd) {
				return fmt.Errorf("registry.agents.%s: runtime requires absolute cwd and excludes url/outbound_token_file", id)
			}
			if _, ok := r.Runtimes[s.Runtime]; !ok {
				return fmt.Errorf("registry.agents.%s: unknown runtime %s", id, s.Runtime)
			}
			used[s.Runtime] = true
		} else {
			if s.URL == "" || s.Cwd != "" {
				return fmt.Errorf("registry.agents.%s: url or runtime/cwd is required", id)
			}
			if _, err := security.ParseHTTPURL(s.URL); err != nil {
				return fmt.Errorf("registry.agents.%s.url: %v", id, err)
			}
		}
	}
	for id := range r.Runtimes {
		if !used[id] {
			return fmt.Errorf("runtimes.%s: no declared agents", id)
		}
	}
	for kind, m := range map[string]map[string][]string{"groups": r.Groups, "pools": r.Pools} {
		if len(m) > maxCollections {
			return fmt.Errorf("registry.%s: more than %d collections", kind, maxCollections)
		}
		for id, members := range m {
			if !validID.MatchString(id) {
				return fmt.Errorf("registry.%s.%q: invalid ID", kind, id)
			}
			if len(members) == 0 || len(members) > maxMembers {
				return fmt.Errorf("registry.%s.%s: 1–%d members required", kind, id, maxMembers)
			}
			seen := map[string]bool{}
			for _, mem := range members {
				if !validID.MatchString(mem) {
					return fmt.Errorf("registry.%s.%s: invalid member %q", kind, id, mem)
				}
				if seen[mem] {
					return fmt.Errorf("registry.%s.%s: repeated member %q", kind, id, mem)
				}
				seen[mem] = true
			}
		}
	}
	return nil
}

const maxDeclared = 32

// Declared strings are bounded in characters (runes), not bytes.
const maxDeclaredText = 128

// validateDeclared rejects A2A overrides and ambiguous skill declarations.
func (s AgentSpec) validateDeclared() error {
	if s.Description == "" && len(s.Skills) == 0 {
		return nil
	}
	if s.AHPHost == "" && s.Runtime == "" {
		return errors.New("description/skills are only for ACP/AHP agents; A2A cards are authoritative")
	}
	if s.Description != "" && strings.TrimSpace(s.Description) == "" {
		return errors.New("description must not be blank")
	}
	if utf8.RuneCountInString(s.Description) > 1024 || len(s.Skills) > maxDeclared {
		return errors.New("description or skills too large")
	}
	ids := map[string]bool{}
	for _, k := range s.Skills {
		if strings.TrimSpace(k.ID) == "" || k.ID != strings.TrimSpace(k.ID) || ids[strings.ToLower(k.ID)] {
			return fmt.Errorf("skills: id %q is empty, padded or duplicate", k.ID)
		}
		ids[strings.ToLower(k.ID)] = true
		if utf8.RuneCountInString(k.ID) > maxDeclaredText || utf8.RuneCountInString(k.Name) > maxDeclaredText {
			return fmt.Errorf("skills.%s: id or name longer than %d characters", k.ID, maxDeclaredText)
		}
		if len(k.Tags) > maxDeclared {
			return fmt.Errorf("skills.%s: too many tags", k.ID)
		}
		tags := map[string]bool{}
		for _, t := range k.Tags {
			if strings.TrimSpace(t) == "" || t != strings.TrimSpace(t) || tags[strings.ToLower(t)] {
				return fmt.Errorf("skills.%s: tag %q is empty, padded or duplicate", k.ID, t)
			}
			tags[strings.ToLower(t)] = true
			if utf8.RuneCountInString(t) > maxDeclaredText {
				return fmt.Errorf("skills.%s: tag longer than %d characters", k.ID, maxDeclaredText)
			}
		}
	}
	return nil
}

func (s AgentSpec) declared() *Declared {
	if s.Description == "" && len(s.Skills) == 0 {
		return nil
	}
	return &Declared{Description: s.Description, Skills: s.Skills}
}

// setDeclared stores operator-declared discovery metadata on an existing ACP/AHP
// agent. It only rewrites the declaration (and only on change): binding, capacity,
// native session/chat and queued work are untouched. Removal clears it.
func (b *Bus) setDeclared(id string, d *Declared) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	a, rev, err := read[Agent](b.store.Registry, id)
	if err != nil {
		return err
	}
	if reflect.DeepEqual(a.Declared, d) {
		return nil
	}
	a.Declared = d
	raw, err := json.Marshal(a)
	if err != nil {
		return err
	}
	_, err = b.store.Registry.Update(id, raw, rev)
	return err
}

// AgentTokenFiles merges declared inbound credentials into the existing ID->file map.
// An ID may be credentialed once; in secure mode every declared agent needs a credential.
func (r Registry) AgentTokenFiles(existing map[string]string, secure bool) (map[string]string, error) {
	out := map[string]string{}
	for id, f := range existing {
		out[id] = f
	}
	for _, id := range r.ids() {
		f := r.Agents[id].TokenFile
		if f == "" {
			if secure && out[id] == "" {
				return nil, fmt.Errorf("registry.agents.%s: token_file is required in secure mode", id)
			}
			continue
		}
		if _, dup := out[id]; dup {
			return nil, fmt.Errorf("registry.agents.%s: credential also set in security.agent_token_files", id)
		}
		out[id] = f
	}
	return out, nil
}

// OutboundTokenFiles merges declared outbound credentials by approved HTTPS origin.
// Two different secrets for one origin are a conflict; the same secret is shared.
func (r Registry) OutboundTokenFiles(existing map[string]string) (map[string]string, error) {
	out, err := security.NormalizeOutboundTokenFiles(existing)
	if err != nil {
		return nil, fmt.Errorf("delivery.token_files: %w", err)
	}
	for _, id := range r.ids() {
		f := r.Agents[id].OutboundTokenFile
		if f == "" {
			continue
		}
		raw := r.Agents[id].URL
		if r.Agents[id].AHPHost != "" {
			raw = "https://" + strings.TrimPrefix(r.Agents[id].AHPHost, "wss://")
			if !strings.HasPrefix(r.Agents[id].AHPHost, "wss://") {
				return nil, fmt.Errorf("registry.agents.%s: AHP outbound_token_file requires wss", id)
			}
		}
		u, err := security.ParseHTTPURL(raw)
		if err != nil || u.Scheme != "https" {
			return nil, fmt.Errorf("registry.agents.%s: outbound_token_file requires a valid HTTPS url", id)
		}
		if err = security.MergeOutboundTokenFile(out, security.HTTPOrigin(u), f); err != nil {
			return nil, fmt.Errorf("registry.agents.%s: %w", id, err)
		}
	}
	return out, nil
}

func sameCard(configured, stored string) bool {
	u, err := url.Parse(configured)
	if err != nil {
		return false
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = "/.well-known/agent-card.json"
	}
	return u.String() == stored
}

// ApplyRegistry provisions declared agents, groups and pools additively. Everything
// checkable is validated before the first write; identical state is a no-op, a
// different URL for a persisted ID fails, and an unresolvable new card fails. Card
// resolution happens during Register, so apply is idempotent per agent, not atomic:
// agents before a failure stay persisted and a restart reapplies the rest.
// Collection edits affect new admissions only. Call before accepting requests.
func (b *Bus) ApplyRegistry(ctx context.Context, r Registry) error {
	if err := r.Validate(); err != nil {
		return err
	}
	existing := map[string]bool{}
	for _, id := range r.ids() {
		a, err := b.Agent(id)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if r.Agents[id].AHPHost != "" {
			address, err := ahp.Address(r.Agents[id].AHPHost, r.Agents[id].AHPChat)
			if err != nil || a.Protocol != "ahp" || a.CardURL != address || a.Endpoint != address {
				return fmt.Errorf("registry.agents.%s: refusing to retarget existing agent", id)
			}
			existing[id] = true
			continue
		}
		if r.Agents[id].Runtime != "" {
			spec := r.Agents[id]
			cwd, err := filepath.EvalSymlinks(spec.Cwd)
			if err != nil || a.Protocol != "acp" || a.ACP == nil || a.ACP.Runtime != spec.Runtime || a.ACP.Cwd != cwd || a.ACP.ConfigHash != configHash(r.Runtimes[spec.Runtime], cwd) {
				return fmt.Errorf("registry.agents.%s: refusing to retarget existing agent", id)
			}
			existing[id] = true
			continue
		}
		if protocolOf(a.Protocol) != "a2a" || !sameCard(r.Agents[id].URL, a.CardURL) {
			return fmt.Errorf("registry.agents.%s: configured url %s differs from persisted registration %s; refusing to retarget", id, r.Agents[id].URL, a.CardURL)
		}
		existing[id] = true
	}
	for _, kind := range []string{"group", "pool"} {
		m := r.Groups
		if kind == "pool" {
			m = r.Pools
		}
		for cid, members := range m {
			for _, mem := range members {
				if _, declared := r.Agents[mem]; declared {
					continue
				}
				if _, err := b.Agent(mem); err != nil {
					return fmt.Errorf("registry.%ss.%s: unknown member %q", kind, cid, mem)
				}
			}
		}
	}
	for _, id := range r.ids() {
		if existing[id] {
			continue
		}
		if r.Agents[id].Runtime != "" {
			return fmt.Errorf("registry.agents.%s: ACP binding must be provisioned during configured startup", id)
		}
		c, cancel := context.WithTimeout(ctx, b.cfg.Timeout)
		var err error
		if r.Agents[id].AHPHost != "" {
			address, _ := ahp.Address(r.Agents[id].AHPHost, r.Agents[id].AHPChat)
			_, err = b.register(c, id, "ahp", address)
		} else {
			_, err = b.Register(c, id, r.Agents[id].URL)
		}
		cancel()
		if err != nil {
			return fmt.Errorf("registry.agents.%s: cannot register (start the endpoint first, then restart): %w", id, err)
		}
	}
	for _, id := range r.ids() {
		if s := r.Agents[id]; s.Runtime != "" || s.AHPHost != "" {
			if err := b.setDeclared(id, s.declared()); err != nil {
				return fmt.Errorf("registry.agents.%s: %w", id, err)
			}
		}
	}
	// A persisted ACP/AHP agent no longer declared in YAML drops its stale declaration;
	// dynamic registration carries no declaration, so this never loses live metadata.
	agents, err := b.Agents("", "")
	if err != nil {
		return err
	}
	for _, a := range agents {
		if _, declared := r.Agents[a.ID]; declared || a.Declared == nil {
			continue
		}
		if err := b.setDeclared(a.ID, nil); err != nil {
			return fmt.Errorf("agent %s: %w", a.ID, err)
		}
	}
	for _, kind := range []string{"group", "pool"} {
		m := r.Groups
		if kind == "pool" {
			m = r.Pools
		}
		cids := make([]string, 0, len(m))
		for cid := range m {
			cids = append(cids, cid)
		}
		sort.Strings(cids)
		for _, cid := range cids {
			want := append([]string(nil), m[cid]...)
			sort.Strings(want)
			if cur, err := b.Collection(kind, cid); err == nil && reflect.DeepEqual(cur.Members, want) {
				continue
			} else if err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
			if _, err := b.SetCollection(ctx, kind, cid, want); err != nil {
				return fmt.Errorf("registry.%ss.%s: %w", kind, cid, err)
			}
		}
	}
	return nil
}
