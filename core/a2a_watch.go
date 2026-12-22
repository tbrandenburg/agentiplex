package core

import (
	"context"
	"errors"
	"iter"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
)

// StreamMessage admits a message exactly like SendMessage but returns at once
// with the durable task, then observes it. Ending the stream (for instance a
// client disconnect) never cancels the task.
func (b *Bus) StreamMessage(ctx context.Context, req *a2a.SendMessageRequest) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		if req == nil {
			yield(nil, a2a.ErrInvalidParams)
			return
		}
		immediate := *req
		cfg := a2a.SendMessageConfig{}
		if req.Config != nil {
			cfg = *req.Config
		}
		cfg.ReturnImmediately = true
		immediate.Config = &cfg
		res, err := b.SendMessage(ctx, &immediate)
		task, ok := res.(*a2a.Task)
		if err != nil || !ok {
			if err == nil {
				err = a2a.ErrInternalError
			}
			yield(nil, err)
			return
		}
		b.watch(ctx, task.ID, task, yield)
	}
}

// SubscribeToTask re-attaches to a caller's task by ID, also after a daemon
// restart. Terminal tasks cannot be subscribed to, per the A2A specification.
func (b *Bus) SubscribeToTask(ctx context.Context, req *a2a.SubscribeToTaskRequest) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		if req == nil || req.Tenant != "" {
			yield(nil, a2a.ErrInvalidParams)
			return
		}
		task, err := b.GetTask(ctx, &a2a.GetTaskRequest{ID: req.ID})
		if err != nil {
			yield(nil, err)
			return
		}
		if task.Status.State.Terminal() {
			yield(nil, a2a.ErrUnsupportedOperation)
			return
		}
		b.watch(ctx, task.ID, task, yield)
	}
}

func stopState(s a2a.TaskState) bool {
	return s.Terminal() || s == a2a.TaskStateInputRequired || s == a2a.TaskStateAuthRequired
}

type watchMark struct {
	state a2a.TaskState
	text  string
}

func markOf(t *a2a.Task) watchMark {
	m := watchMark{state: t.Status.State}
	if t.Status.Message != nil && len(t.Status.Message.Parts) > 0 {
		m.text = t.Status.Message.Parts[0].Text()
	}
	return m
}

// watch yields the task, then a status update when the state or status text
// changes and the artifacts once the task has ended, until it stops. It polls
// the durable record, so it holds no state that a restart could lose.
func (b *Bus) watch(ctx context.Context, id a2a.TaskID, task *a2a.Task, yield func(a2a.Event, error) bool) {
	if !yield(task, nil) {
		return
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	last := markOf(task)
	zero := 0
	for !stopState(task.Status.State) {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		next, err := b.GetTask(ctx, &a2a.GetTaskRequest{ID: id, HistoryLength: &zero})
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				yield(nil, err)
			}
			return
		}
		task = next
		if stopState(task.Status.State) {
			for _, art := range task.Artifacts {
				if !yield(&a2a.TaskArtifactUpdateEvent{TaskID: task.ID, ContextID: task.ContextID, Artifact: art, LastChunk: true}, nil) {
					return
				}
			}
		}
		if m := markOf(task); m != last {
			last = m
			ev := &a2a.TaskStatusUpdateEvent{TaskID: task.ID, ContextID: task.ContextID, Status: task.Status}
			if !yield(ev, nil) {
				return
			}
		}
	}
}
