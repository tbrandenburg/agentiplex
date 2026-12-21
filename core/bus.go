// Package core implements the Agentiplex collaboration service.
package core

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/tbrandenburg/agentiplex/internal/adapters/acp"
	"sync"

	"github.com/nats-io/nats.go"
	adapter "github.com/tbrandenburg/agentiplex/internal/adapters/a2a"
	"github.com/tbrandenburg/agentiplex/internal/adapters/execution"
	store "github.com/tbrandenburg/agentiplex/internal/nats"
)

type Bus struct {
	cfg                Config
	registrationLimits map[string]int // immutable; also reserves operator-declared IDs
	store              *store.Store
	adapters           map[string]execution.Adapter // immutable after startup
	localRuntimes      *acp.Runtimes                // synchronized; command-backed registration adds and removes children
	acpSpecs           map[string]RuntimeSpec       // approved runtimes; immutable after startup
	provisioning       map[string]bool              // dynamic ACP IDs awaiting session/new; guarded by mu
	mu                 sync.Mutex                   // Single-daemon admission and delivery state transitions.
	ctx                context.Context
	cancel             context.CancelFunc
	mailboxConsumers   map[string]*nats.Subscription
	poolConsumers      map[string]*nats.Subscription
	poolCursor         map[string]int
	inflight           map[string]bool // guarded by mu; includes status polls and probes
	wg                 sync.WaitGroup
	closeOnce          sync.Once
	followWake         chan struct{}
	followID           string // guarded by mu; restored from the authoritative delivery records
}

// Open starts the worker. One active daemon per namespace is supported in v0.1.
func Open(ctx context.Context, cfg Config) (*Bus, error) {
	return openBus(ctx, cfg, nil, &Registry{})
}

// OpenConfigured restores and provisions all static agents before delivery workers start.
func OpenConfigured(ctx context.Context, cfg Config, reg Registry) (*Bus, error) {
	if err := reg.Validate(); err != nil {
		return nil, err
	}
	return openBus(ctx, cfg, nil, &reg)
}

func openWithAdapters(ctx context.Context, cfg Config, adapters map[string]execution.Adapter) (*Bus, error) {
	return openBus(ctx, cfg, adapters, nil)
}

func openBus(ctx context.Context, cfg Config, adapters map[string]execution.Adapter, reg *Registry) (*Bus, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if cfg.Workers == 0 {
		cfg.Workers = DefaultConfig().Workers
	}
	if cfg.Retention == 0 {
		cfg.Retention = defaultRetention
	}
	if adapters == nil {
		a, err := adapter.NewWithCredentials(cfg.AllowedOrigins, cfg.Timeout, cfg.OutboundTokenFiles, cfg.OutboundMCPKeyFiles, cfg.OutboundCAFile)
		if err != nil {
			return nil, err
		}
		adapters = map[string]execution.Adapter{"a2a": a}
	}
	s, err := store.Open(cfg.BrokerMode, cfg.BrokerURL, cfg.Storage, cfg.Namespace, cfg.Replicas, cfg.Timeout, cfg.BrokerSync, store.AuthConfig{TokenFile: cfg.BrokerTokenFile, CredentialsFile: cfg.BrokerCredentialsFile, CAFile: cfg.BrokerCAFile})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	b := &Bus{cfg: cfg, store: s, adapters: adapters, ctx: ctx, cancel: cancel, mailboxConsumers: map[string]*nats.Subscription{}, poolConsumers: map[string]*nats.Subscription{}, poolCursor: map[string]int{}, inflight: map[string]bool{}, followWake: make(chan struct{}, 1)}
	if err = b.restorePools(); err != nil {
		b.Close()
		return nil, err
	}
	if reg != nil {
		b.registrationLimits = make(map[string]int, len(reg.Agents))
		for id, spec := range reg.Agents {
			b.registrationLimits[id] = spec.Registration.MaxAgents
		}
		if err = b.configureAHP(*reg); err != nil {
			b.Close()
			return nil, err
		}
		if err = b.configureACP(ctx, *reg); err != nil {
			b.Close()
			return nil, err
		}
		if err = b.ApplyRegistry(ctx, *reg); err != nil {
			b.Close()
			return nil, err
		}
	}
	if err = b.recoverPreparing(ctx); err != nil {
		b.Close()
		return nil, err
	}
	if err = b.restoreFollow(); err != nil {
		b.Close()
		return nil, err
	}
	b.wg.Add(3)
	go func() { defer b.wg.Done(); b.work(ctx) }()
	go func() { defer b.wg.Done(); b.recoverFanouts(ctx) }()
	go func() { defer b.wg.Done(); b.followLoop(ctx) }()
	if cfg.HealthInterval > 0 {
		b.wg.Add(1)
		go func() { defer b.wg.Done(); b.observeAgents(ctx) }()
	}
	return b, nil
}

func (b *Bus) Close() {
	b.closeOnce.Do(func() { b.cancel(); b.wg.Wait(); b.localRuntimes.Close(); b.store.Close() })
}

func (b *Bus) Ready() bool {
	if !b.store.Conn.IsConnected() {
		return false
	}
	_, err := b.store.JS.AccountInfo()
	return err == nil
}

func read[T any](kv nats.KeyValue, id string) (T, uint64, error) {
	var v T
	e, err := kv.Get(id)
	if errors.Is(err, nats.ErrKeyNotFound) {
		return v, 0, ErrNotFound
	}
	if err != nil {
		return v, 0, err
	}
	err = json.Unmarshal(e.Value(), &v)
	return v, e.Revision(), err
}

func keys(kv nats.KeyValue) ([]string, error) {
	k, err := kv.Keys()
	if errors.Is(err, nats.ErrNoKeysFound) {
		return nil, nil
	}
	return k, err
}
