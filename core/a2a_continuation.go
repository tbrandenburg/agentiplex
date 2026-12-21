package core

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/nats-io/nats.go"
	"github.com/tbrandenburg/agentiplex/internal/adapters/execution"
)

// Only direct native A2A-to-A2A work is resumable. Existing intervention
// semantics for CLI/MCP, collections, ACP/AHP and until-done are unchanged.
func resumableA2A(d Delivery) bool {
	return d.IngressMessageID != "" && d.Kind == "" && d.ParentID == "" && protocolOf(d.Protocol) == "a2a"
}

type taskReply struct {
	ID           string `json:"id"`
	Text         string `json:"text"`
	Interruption string `json:"interruption"`
}

// The downstream status message is an opaque correlation hint, not proof of
// authorization. The downstream agent still validates the action and reply.
func interruptionKey(raw json.RawMessage) string {
	var task a2a.Task
	if json.Unmarshal(raw, &task) != nil || task.Status.Message == nil {
		return ""
	}
	message, err := json.Marshal(task.Status.Message)
	if err != nil {
		return ""
	}
	return sendID("", string(message))
}

func (b *Bus) suspendedPollDelay() time.Duration {
	if b.cfg.TaskPollInterval != 0 {
		return b.cfg.TaskPollInterval
	}
	return time.Minute
}

// Admission is serialized with the existing worker lease and abandonment.
// The original unacknowledged work item is the durable wakeup: no second
// queue, publish/commit gap, or separate continuation scheduler.
func (b *Bus) admitTaskReply(ctx context.Context, msg *a2a.Message) (Delivery, error) {
	id := string(msg.TaskID)
	if !strings.HasPrefix(id, ingressPrefix) || !validID.MatchString(id) {
		return Delivery{}, a2a.ErrTaskNotFound
	}
	if len(msg.Parts) != 1 || msg.Parts[0] == nil {
		return Delivery{}, a2a.ErrInvalidParams
	}
	part := msg.Parts[0]
	text := part.Text()
	if strings.TrimSpace(text) == "" || len(text) > 64<<10 || part.Data() != nil ||
		(part.MediaType != "" && part.MediaType != "text/plain") || part.Filename != "" || len(part.Metadata) != 0 {
		return Delivery{}, a2a.ErrUnsupportedContentType
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if ctx.Err() != nil {
		return Delivery{}, ctx.Err()
	}
	d, err := b.rawDelivery(id)
	if errors.Is(err, ErrNotFound) || (err == nil && d.Caller != callerID(ctx)) {
		return Delivery{}, a2a.ErrTaskNotFound
	}
	if err != nil {
		return Delivery{}, a2a.ErrInternalError
	}
	if !resumableA2A(d) {
		return Delivery{}, a2a.ErrUnsupportedOperation
	}
	if msg.ContextID != "" && msg.ContextID != "ctx-"+d.ID {
		return Delivery{}, a2a.ErrInvalidParams
	}
	if msg.ID == d.IngressMessageID {
		return Delivery{}, a2a.ErrInvalidParams
	}
	// Scope continuation identities to the owning task, and persist the
	// digest after completion so old replies cannot restart later turns.
	replyID := scopedID("reply-", d.ID, msg.ID)
	digest := sendID("", text)
	if old, ok := d.ReplyIDs[replyID]; ok {
		if old != digest {
			return Delivery{}, a2a.ErrInvalidParams
		}
		return d, nil
	}
	if d.State != "suspended" || d.PendingReply != nil {
		return Delivery{}, a2a.NewError(a2a.ErrInvalidParams, "task is not awaiting a new reply")
	}
	if b.inflight[id] {
		return Delivery{}, a2a.NewError(a2a.ErrServerError, "task is being observed; retry the same messageId")
	}
	if len(d.ReplyIDs) >= 256 {
		return Delivery{}, a2a.NewError(a2a.ErrInvalidParams, "task continuation limit reached")
	}
	if d.ReplyIDs == nil {
		d.ReplyIDs = map[string]string{}
	}
	d.ReplyIDs[replyID] = digest
	d.PendingReply = &taskReply{ID: replyID, Text: text, Interruption: interruptionKey(d.Result)}
	if err = b.save(&d, "suspended", "reply admitted; awaiting delivery"); err != nil {
		return Delivery{}, a2a.ErrInternalError
	}
	return d, nil
}

// Read-only preflight in poll verified the same remote task and interruption.
// Persist the existing attempting state before the only side-effecting call.
// On restart the existing attempting recovery path exposes uncertainty.
func (b *Bus) resumeTask(ctx context.Context, m *nats.Msg, d *Delivery) {
	if ctx.Err() != nil {
		_ = m.Nak()
		return
	}
	reply := d.PendingReply
	if err := b.save(d, "attempting", "continuation attempt intent persisted"); err != nil {
		_ = m.NakWithDelay(b.cfg.RetryDelay)
		return
	}
	call, cancel := context.WithTimeout(ctx, b.cfg.Timeout)
	defer cancel()
	a := b.adapters[protocolOf(d.Protocol)]
	if a == nil {
		b.settle(m, d, "uncertain", "continuation adapter unavailable")
		return
	}
	r, err := a.Submit(call, execution.Request{Target: d.Endpoint, ID: reply.ID, Text: reply.Text, TaskID: d.TaskID, ContextID: d.ContextID})
	if err != nil || r == nil || r.ID != d.TaskID || r.ContextID != d.ContextID {
		b.settle(m, d, "uncertain", "continuation outcome unknown; no automatic replay")
		return
	}
	d.PendingReply = nil
	b.recordExecution(m, d, r)
}
