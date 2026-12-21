package core

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/tbrandenburg/agentiplex/internal/adapters/execution"
)

func (b *Bus) workSubscriptions() []*nats.Subscription {
	b.mu.Lock()
	defer b.mu.Unlock()
	// Visit independently bounded consumers rather than fetching a backlog
	// for one busy recipient into the shared worker pool.
	byName := make(map[string]*nats.Subscription, len(b.mailboxConsumers)+len(b.poolConsumers))
	for id, sub := range b.mailboxConsumers {
		byName["mailbox:"+id] = sub
	}
	for id, sub := range b.poolConsumers {
		byName["pool:"+id] = sub
	}
	ids := make([]string, 0, len(byName))
	for id := range byName {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]*nats.Subscription, 0, len(ids))
	for _, id := range ids {
		out = append(out, byName[id])
	}
	return out
}

func (b *Bus) work(ctx context.Context) {
	// One fair-ish fetch loop, bounded concurrent adapter operations. Reserve a
	// slot before fetching so no unleased work waits in a local queue.
	slots := make(chan struct{}, b.cfg.Workers)
	var running sync.WaitGroup
	defer running.Wait()
	for ctx.Err() == nil {
		subs := b.workSubscriptions()
		if len(subs) == 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
			continue
		}
		wait := time.Second
		if len(subs) > 1 {
			wait = 100 * time.Millisecond
		}
		for _, sub := range subs {
			select {
			case <-ctx.Done():
				return
			case slots <- struct{}{}:
			}
			if ctx.Err() != nil {
				<-slots
				return
			}
			msgs, err := sub.Fetch(1, nats.MaxWait(wait))
			if err != nil || len(msgs) == 0 {
				<-slots
				if err != nil && !errors.Is(err, nats.ErrTimeout) {
					slog.Warn("delivery fetch failed")
					select {
					case <-ctx.Done():
						return
					case <-time.After(time.Second):
					}
				}
				continue
			}
			m := msgs[0]
			id := string(m.Data)
			b.mu.Lock()
			if b.inflight[id] {
				// A redelivery can arrive during a long call or broker reconnect.
				// Leave settlement to its current local owner.
				b.mu.Unlock()
				<-slots
				continue
			}
			b.inflight[id] = true
			b.mu.Unlock()
			running.Add(1)
			go func() {
				defer running.Done()
				defer func() { b.mu.Lock(); delete(b.inflight, id); b.mu.Unlock(); <-slots }()
				b.processWithLease(ctx, m)
			}()
		}
	}
}

// processWithLease renews the broker lease during long adapter calls. The
// persisted delivery state remains authoritative if the process dies.
func (b *Bus) processWithLease(ctx context.Context, m *nats.Msg) {
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				if err := m.InProgress(); err != nil && !errors.Is(err, nats.ErrMsgAlreadyAckd) {
					slog.Warn("delivery lease renewal failed")
				}
			}
		}
	}()
	defer func() { close(done); <-stopped }()
	b.process(ctx, m)
}

func (b *Bus) settle(m *nats.Msg, d *Delivery, state, detail string) {
	if state == "uncertain" {
		if err := b.quarantineACP(d); err != nil {
			_ = m.NakWithDelay(b.cfg.RetryDelay)
			return
		}
		// ACP already has durable session quarantine. For other adapters,
		// preserve the capacity reservation independently of terminal outcome.
		if protocolOf(d.Protocol) != "acp" && d.binding().key() != "" &&
			(d.State == "attempting" || d.State == "accepted" || d.State == "suspended") {
			d.CapacityHeld = true
		}
	}
	if err := b.save(d, state, detail); err != nil {
		_ = m.NakWithDelay(b.cfg.RetryDelay)
		return
	}
	if err := m.AckSync(); err != nil {
		slog.Warn("delivery acknowledgment failed", "id", d.ID)
	}
}

func (b *Bus) later(m *nats.Msg, d *Delivery, state, detail string) {
	b.laterAfter(m, d, state, detail, b.cfg.RetryDelay)
}

func (b *Bus) laterAfter(m *nats.Msg, d *Delivery, state, detail string, delay time.Duration) {
	if err := b.save(d, state, detail); err != nil {
		slog.Warn("delivery state persistence failed", "id", d.ID)
	}
	_ = m.NakWithDelay(delay)
}

// Polling is a read-only observation, not a new execution attempt.
// Back off consecutive failures up to a minute without imposing a task lifetime.
func (c Config) pollDelay(failures int) time.Duration {
	delay := c.TaskPollInterval
	if delay == 0 {
		delay = c.RetryDelay
	}
	return boundedBackoff(delay, failures)
}

func boundedBackoff(delay time.Duration, failures int) time.Duration {
	for i := 0; i < failures && delay < time.Minute; i++ {
		delay *= 2
		if delay > time.Minute {
			delay = time.Minute
		}
	}
	return delay
}

func (b *Bus) process(ctx context.Context, m *nats.Msg) {
	b.mu.Lock()
	d, err := b.rawDelivery(string(m.Data))
	b.mu.Unlock()
	if errors.Is(err, ErrNotFound) {
		_ = m.Term()
		return
	}
	if err != nil {
		_ = m.NakWithDelay(b.cfg.RetryDelay)
		return
	}
	if terminalState(d.State) {
		_ = m.AckSync()
		return
	}
	switch d.State {
	case "attempting":
		// A previous process might have sent a prompt before crashing.
		b.settle(m, &d, "uncertain", "previous send outcome unknown; no automatic replay")
		return
	case "accepted", "suspended":
		b.poll(ctx, m, &d)
		return
	case "preparing", "queued":
	default:
		b.settle(m, &d, "uncertain", "unrecognized delivery state")
		return
	}
	if ctx.Err() != nil {
		_ = m.Nak()
		return
	}
	// Probe only before submission. A dispatch may choose another member
	// until attempt intent is persisted; never reassign an accepted or
	// ambiguous request.
	ready, busy, err := b.prepareRecipient(ctx, &d)
	if ctx.Err() != nil {
		_ = m.Nak()
		return
	}
	if err != nil {
		_ = m.NakWithDelay(b.cfg.RetryDelay)
		return
	}
	if !ready {
		if busy {
			_ = m.NakWithDelay(b.cfg.RetryDelay)
			return
		}
		d.Attempts++
		// No external attempt was made: wait durably for availability.
		b.laterAfter(m, &d, "queued", "no reachable eligible target before send; pending", boundedBackoff(b.cfg.RetryDelay, d.Attempts-1))
		return
	}
	// prepareRecipient has already atomically checked capacity and persisted
	// attempting under mu. Never send before durable attempt intent.
	call, cancel := context.WithTimeout(ctx, b.cfg.Timeout)
	a := b.adapters[protocolOf(d.Protocol)]
	if a == nil {
		cancel()
		b.settle(m, &d, "uncertain", "execution adapter unavailable after attempt intent")
		return
	}
	result, err := a.Submit(call, execution.Request{Target: d.Endpoint, ID: d.ID, Text: d.Text})
	cancel()
	if err != nil {
		b.settle(m, &d, "uncertain", "send outcome unknown; no automatic replay")
		return
	}
	if result == nil {
		b.settle(m, &d, "uncertain", "empty execution response")
		return
	}
	b.recordExecution(m, &d, result)
}

func (b *Bus) recordExecution(m *nats.Msg, d *Delivery, r *execution.Result) {
	if r.State == "accepted" && r.ID == "" {
		b.settle(m, d, "uncertain", "missing execution ID")
		return
	}
	d.applyExecution(r)
	switch {
	case r.State == "accepted":
		b.laterAfter(m, d, "accepted", r.Detail, b.cfg.pollDelay(0))
	case r.State == "input-required" && resumableA2A(*d) && d.TaskID != "" && d.ContextID != "":
		b.laterAfter(m, d, "suspended", r.Detail, b.suspendedPollDelay())
	case terminalState(r.State):
		b.settle(m, d, r.State, r.Detail)
	default:
		b.settle(m, d, "uncertain", "invalid execution state or missing execution ID")
	}
}

func (b *Bus) poll(ctx context.Context, m *nats.Msg, d *Delivery) {
	if ctx.Err() != nil {
		_ = m.Nak()
		return
	}
	// Each lookup has a transport deadline; accepted execution does not.
	call, cancel := context.WithTimeout(ctx, b.cfg.Timeout)
	var r *execution.Result
	var err error
	if a := b.adapters[protocolOf(d.Protocol)]; a != nil {
		r, err = a.Observe(call, execution.Ref{Target: d.Endpoint, ID: d.TaskID})
	} else {
		err = errors.New("execution adapter unavailable")
	}
	cancel()
	if ctx.Err() != nil {
		_ = m.Nak()
		return
	}
	d.Polls++
	if errors.Is(err, execution.ErrLost) || (err == nil && r != nil && r.ID != d.TaskID) {
		b.settle(m, d, "uncertain", "remote task lost; outcome unknown; no automatic replay")
		return
	}
	if err != nil || r == nil {
		// Never discard the known task handle or release its endpoint merely
		// because observation failed. Retain the last valid snapshot, and
		// retry only observation (never submit or reassign a pool recipient).
		if d.PollFailures < 63 {
			d.PollFailures++
		}
		detail := "task status unavailable; monitoring continues"
		if err == nil {
			detail = "task status invalid; monitoring continues"
		}
		delay := b.cfg.pollDelay(d.PollFailures)
		if d.State == "suspended" {
			delay = b.suspendedPollDelay()
		}
		b.laterAfter(m, d, d.State, detail, delay)
		return
	}
	if d.State == "suspended" || len(d.ReplyIDs) > 0 {
		if r.ContextID != d.ContextID {
			b.settle(m, d, "uncertain", "downstream context changed; no automatic replay")
			return
		}
	}
	if d.PendingReply != nil {
		if r.State == "input-required" && interruptionKey(r.Native) == d.PendingReply.Interruption {
			b.resumeTask(ctx, m, d)
			return
		}
		// The task progressed or asked a different question out of band.
		// Do not apply a queued reply to an interruption we did not observe.
		d.PendingReply = nil
		r.Detail = "queued reply not sent: downstream interruption changed; " + r.Detail
	}
	b.recordExecution(m, d, r)
}
