package core

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/tbrandenburg/agentiplex/internal/security"
)

// ErrNoObjectiveRoute means the registered team does not identify a single,
// unambiguous recipient for a text objective.
var ErrNoObjectiveRoute = errors.New("no unambiguous team entry point")

// isObjective identifies a native A2A team objective: an until-done request
// admitted through ingress. The delivery record is the task store.
func isObjective(d Delivery) bool { return d.Kind == "until-done" && d.IngressMessageID != "" }

// objectiveTarget applies the bootstrap convention: exactly one pool delivers
// to a member chosen by the same capacity-aware, rotating selection as pool
// dispatch; otherwise exactly one registered agent receives it. Anything else
// is rejected, never guessed. The picked member becomes the only agent allowed
// to resolve the objective; collaboration decides the rest. It runs outside the
// admission lock (probing may block); startFollow re-checks idleness under it.
func (b *Bus) objectiveTarget(ctx context.Context) (target, assigned string, err error) {
	pools, err := b.Collections("pool")
	if err != nil {
		return "", "", err
	}
	if len(pools) > 1 {
		return "", "", fmt.Errorf("%w: %d pools are configured", ErrNoObjectiveRoute, len(pools))
	}
	if len(pools) == 1 {
		pool := pools[0]
		b.mu.Lock()
		active, err := b.activeCapacity("")
		start := 0
		if len(pool.Members) > 0 {
			start = b.poolCursor[pool.ID] % len(pool.Members)
		}
		b.mu.Unlock()
		if err != nil {
			return "", "", err
		}
		picked, busy, err := b.pickMember(ctx, pool.Members, start, active, func(index int, member string, _ Agent) (bool, bool, error) {
			b.mu.Lock()
			defer b.mu.Unlock()
			target = member
			b.poolCursor[pool.ID] = (index + 1) % len(pool.Members)
			return true, false, nil
		})
		if err != nil {
			return "", "", err
		}
		if picked {
			return target, target, nil
		}
		if busy {
			return "", "", fmt.Errorf("%w: every reachable member of pool %s is busy", ErrConflict, pool.ID)
		}
		return "", "", fmt.Errorf("%w: no reachable member in pool %s", ErrNoObjectiveRoute, pool.ID)
	}
	agents, err := b.Agents("", "")
	if err != nil {
		return "", "", err
	}
	if len(agents) != 1 {
		return "", "", fmt.Errorf("%w: %d agents are registered and no pool is configured", ErrNoObjectiveRoute, len(agents))
	}
	return agents[0].ID, "", nil
}

// objectiveContext accepts only the context of an existing objective task of
// the same caller; a new objective there becomes a new task.
func (b *Bus) objectiveContext(ctx context.Context, id string) (string, error) {
	if id == "" {
		return "", nil
	}
	root := strings.TrimPrefix(id, "ctx-")
	if root == id || !strings.HasPrefix(root, ingressPrefix) || !validID.MatchString(root) {
		return "", ErrInvalid
	}
	d, err := b.rawDelivery(root)
	if errors.Is(err, ErrNotFound) || (err == nil && (!isObjective(d) || d.Caller != callerID(ctx))) {
		return "", ErrInvalid
	}
	return id, err
}

// sendObjective admits a plain text user message as one durable team task.
func (b *Bus) sendObjective(ctx context.Context, req *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
	msg := req.Message
	part := msg.Parts[0]
	if (part.MediaType != "" && part.MediaType != "text/plain") || part.Filename != "" || len(part.Metadata) != 0 {
		return nil, a2a.ErrUnsupportedContentType
	}
	if p, ok := security.PrincipalFrom(ctx); ok && p.Role != security.RoleOperator {
		return nil, a2a.NewError(a2a.ErrUnauthorized, "team objectives require the operator credential")
	}
	d, err := b.admitObjective(ctx, msg, part.Text())
	if err != nil {
		return nil, objectiveError(err)
	}
	return b.awaitIngress(ctx, req, d)
}

func (b *Bus) admitObjective(ctx context.Context, msg *a2a.Message, text string) (Delivery, error) {
	taskContext, err := b.objectiveContext(ctx, msg.ContextID)
	if err != nil {
		return Delivery{}, err
	}
	spec := followSpec{id: scopedID(ingressPrefix, callerID(ctx), msg.ID), ingress: msg.ID, taskContext: taskContext, route: true}
	d, err := b.startFollow(ctx, "", text, FollowOptions{}, spec)
	if err != nil {
		return Delivery{}, err
	}
	return b.Delivery(d.ID)
}

func objectiveError(err error) error {
	switch {
	case errors.Is(err, ErrNoObjectiveRoute):
		return a2a.NewError(a2a.ErrUnsupportedOperation, "text objectives need exactly one configured pool (the team entry candidates), or exactly one registered agent when no pool exists: "+err.Error())
	case err == ErrConflict:
		return a2a.NewError(a2a.ErrInvalidParams, "messageId already used for different work")
	case errors.Is(err, ErrConflict):
		return a2a.NewError(a2a.ErrUnsupportedOperation, "this team handles one objective at a time and other work is open or uncertain")
	case errors.Is(err, ErrInvalid):
		return a2a.NewError(a2a.ErrInvalidParams, "invalid objective text or contextId")
	}
	return a2a.ErrInternalError
}

// CancelTask cancels an objective only while nothing is executing: its follow
// loop is continuing and no delivery is pending or uncertain. Otherwise work
// may still run downstream, so cancellation is refused and work stays visible.
func (b *Bus) CancelTask(ctx context.Context, req *a2a.CancelTaskRequest) (*a2a.Task, error) {
	if req == nil || req.Tenant != "" || !strings.HasPrefix(string(req.ID), ingressPrefix) || !validID.MatchString(string(req.ID)) {
		return nil, a2a.ErrTaskNotFound
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	d, err := b.rawDelivery(string(req.ID))
	if errors.Is(err, ErrNotFound) || (err == nil && d.Caller != callerID(ctx)) {
		return nil, a2a.ErrTaskNotFound
	}
	if err != nil {
		return nil, a2a.ErrInternalError
	}
	if !isObjective(d) || (d.State != "continuing" && d.State != "canceled") {
		return nil, a2a.ErrTaskNotCancelable
	}
	if d.State == "continuing" {
		ks, err := keys(b.store.Deliveries)
		if err != nil {
			return nil, a2a.ErrInternalError
		}
		for _, id := range ks {
			v, e := b.rawDelivery(id)
			if e != nil {
				return nil, a2a.ErrInternalError
			}
			if id != d.ID && (pendingState(v.State) || v.State == "uncertain") {
				return nil, a2a.NewError(a2a.ErrTaskNotCancelable, "delivery "+id+" is still open; work may be executing")
			}
		}
		if err = b.save(&d, "canceled", "canceled by caller; no admitted work was running"); err != nil {
			return nil, a2a.ErrInternalError
		}
		b.followID = ""
	}
	v, err := b.followView(d)
	if err != nil {
		return nil, a2a.ErrInternalError
	}
	return ingressTask(v, nil), nil
}
