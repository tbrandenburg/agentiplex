package integration_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/tbrandenburg/agentiplex/core"
	"github.com/tbrandenburg/agentiplex/internal/security"
)

func objectiveReq(id, text string, immediate bool) *a2a.SendMessageRequest {
	m := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart(text))
	m.ID = id
	return &a2a.SendMessageRequest{Message: m, Config: &a2a.SendMessageConfig{ReturnImmediately: immediate}}
}

func submitObjective(t *testing.T, b *core.Bus, id, text string) *a2a.Task {
	t.Helper()
	res, err := b.SendMessage(context.Background(), objectiveReq(id, text, true))
	task, ok := res.(*a2a.Task)
	if err != nil || !ok {
		t.Fatalf("submit: %v %T", err, res)
	}
	return task
}

func awaitTaskState(t *testing.T, b *core.Bus, id a2a.TaskID, state a2a.TaskState) *a2a.Task {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		task, err := b.GetTask(context.Background(), &a2a.GetTaskRequest{ID: id})
		if err == nil && task.Status.State == state {
			return task
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("task did not reach %s", state)
	return nil
}

func artifactText(task *a2a.Task) string {
	if len(task.Artifacts) != 1 || len(task.Artifacts[0].Parts) != 1 {
		return ""
	}
	return task.Artifacts[0].Parts[0].Text()
}

func TestObjectiveMultiTurnResolutionRestartAndIdempotency(t *testing.T) {
	cfg := config(t)
	cfg.HealthInterval = 0
	cfg.TaskPollInterval = time.Second
	b := open(t, cfg)
	ctx := context.Background()
	lead, release := followAgent(t, 2)
	if _, err := b.Register(ctx, "lead", lead.srv.URL); err != nil {
		t.Fatal(err)
	}
	const text = "Review the architecture and recommend."
	task := submitObjective(t, b, "obj-1", text)
	if task.ContextID != "ctx-"+string(task.ID) || len(task.History) != 1 || task.History[0].Parts[0].Text() != text {
		t.Fatalf("task shape %+v", task)
	}
	again := submitObjective(t, b, "obj-1", text)
	if again.ID != task.ID || again.ContextID != task.ContextID {
		t.Fatalf("retry created another task %s %s", again.ID, task.ID)
	}
	if _, err := b.SendMessage(ctx, objectiveReq("obj-1", "different", true)); !errors.Is(err, a2a.ErrInvalidParams) {
		t.Fatalf("conflicting text: %v", err)
	}
	if _, err := b.SendMessage(ctx, objectiveReq("obj-2", "second", true)); !errors.Is(err, a2a.ErrUnsupportedOperation) {
		t.Fatalf("second open objective: %v", err)
	}
	first := awaitFollowTurn(t, b, string(task.ID), 1)
	releaseFollow(release[0])
	wait(t, b, first.ID, "completed")
	second := awaitFollowTurn(t, b, string(task.ID), 2)
	if got, _ := b.GetTask(ctx, &a2a.GetTaskRequest{ID: task.ID}); got.Status.State != a2a.TaskStateWorking {
		t.Fatalf("a completed turn completed the task: %s", got.Status.State)
	}
	b.Close()
	b = open(t, cfg)
	if _, err := b.ResolveFollow(ctx, string(task.ID), second.ID, "done", "Adopt it with a review gate."); err != nil {
		t.Fatal(err)
	}
	releaseFollow(release[1])
	done := awaitTaskState(t, b, task.ID, a2a.TaskStateCompleted)
	if artifactText(done) != "Adopt it with a review gate." || lead.sends.Load() != 2 {
		t.Fatalf("verdict %+v sends=%d", done.Artifacts, lead.sends.Load())
	}
	blocking, err := b.SendMessage(ctx, objectiveReq("obj-1", text, false))
	if bt, ok := blocking.(*a2a.Task); err != nil || !ok || bt.Status.State != a2a.TaskStateCompleted || artifactText(bt) != artifactText(done) {
		t.Fatalf("blocking result %v %v", blocking, err)
	}
	// A new objective in the same context is a new task; the terminal task is untouched.
	m := objectiveReq("obj-3", "Follow up.", true)
	m.Message.ContextID = done.ContextID
	res, err := b.SendMessage(ctx, m)
	next, ok := res.(*a2a.Task)
	if err != nil || !ok || next.ID == task.ID || next.ContextID != done.ContextID {
		t.Fatalf("new task in context: %v %v", res, err)
	}
	m = objectiveReq("obj-4", "Bad context.", true)
	m.Message.ContextID = "ctx-a2a-unknown"
	if _, err = b.SendMessage(ctx, m); !errors.Is(err, a2a.ErrInvalidParams) {
		t.Fatalf("unknown context: %v", err)
	}
}

func TestObjectiveBlockedIsFailed(t *testing.T) {
	b := open(t, config(t))
	ctx := context.Background()
	lead, release := followAgent(t, 1)
	if _, err := b.Register(ctx, "lead", lead.srv.URL); err != nil {
		t.Fatal(err)
	}
	task := submitObjective(t, b, "blocked", "Do the impossible.")
	turn := awaitFollowTurn(t, b, string(task.ID), 1)
	if _, err := b.ResolveFollow(ctx, string(task.ID), turn.ID, "blocked", "Needs legal sign-off."); err != nil {
		t.Fatal(err)
	}
	releaseFollow(release[0])
	got := awaitTaskState(t, b, task.ID, a2a.TaskStateFailed)
	if got.Status.Message == nil || !strings.Contains(got.Status.Message.Parts[0].Text(), "Needs legal sign-off.") || len(got.Artifacts) != 0 {
		t.Fatalf("blocked task %+v", got)
	}
}

func TestObjectiveBootstrapConvention(t *testing.T) {
	ctx := context.Background()
	t.Run("ambiguous team is rejected without a delivery", func(t *testing.T) {
		b := open(t, config(t))
		for _, id := range []string{"alpha", "beta"} {
			a, _ := followAgent(t, 1)
			if _, err := b.Register(ctx, id, a.srv.URL); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := b.SendMessage(ctx, objectiveReq("amb", "who?", true)); !errors.Is(err, a2a.ErrUnsupportedOperation) {
			t.Fatalf("ambiguous: %v", err)
		}
		if l, err := b.ListTasks(ctx, &a2a.ListTasksRequest{}); err != nil || len(l.Tasks) != 0 {
			t.Fatalf("delivery created %v %v", l, err)
		}
	})
	t.Run("single pool delivers to its first member only", func(t *testing.T) {
		b := open(t, config(t))
		alpha, _ := followAgent(t, 1)
		beta, _ := followAgent(t, 1)
		for id, a := range map[string]*taskAgent{"beta": beta, "alpha": alpha} {
			if _, err := b.Register(ctx, id, a.srv.URL); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := b.SetCollection(ctx, "pool", "team", []string{"alpha", "beta"}); err != nil {
			t.Fatal(err)
		}
		task := submitObjective(t, b, "pool", "Team objective")
		turn := awaitFollowTurn(t, b, string(task.ID), 1)
		if turn.Target != "alpha" || alpha.sends.Load() != 1 || beta.sends.Load() != 0 {
			t.Fatalf("routing %s %d %d", turn.Target, alpha.sends.Load(), beta.sends.Load())
		}
		root, err := b.Delivery(string(task.ID))
		if err != nil || root.Target != "alpha" || root.AssignedAgent != "alpha" {
			t.Fatalf("assignment %q %q %v", root.Target, root.AssignedAgent, err)
		}
		if again := submitObjective(t, b, "pool", "Team objective"); again.ID != task.ID || beta.sends.Load() != 0 {
			t.Fatalf("replay re-selected: %s %d", again.ID, beta.sends.Load())
		}
		foreign := security.WithPrincipal(ctx, security.Principal{Role: security.RoleAgent, AgentID: "beta"})
		if _, err = b.ResolveFollow(foreign, string(task.ID), turn.ID, "done", "not mine"); !errors.Is(err, core.ErrNotFound) {
			t.Fatalf("foreign resolution: %v", err)
		}
		owner := security.WithPrincipal(ctx, security.Principal{Role: security.RoleAgent, AgentID: "alpha"})
		if _, err = b.ResolveFollow(owner, string(task.ID), turn.ID, "done", "mine"); err != nil {
			t.Fatalf("assigned resolution: %v", err)
		}
	})
}

func TestObjectiveStreamingSurvivesDisconnect(t *testing.T) {
	b := open(t, config(t))
	ctx := context.Background()
	lead, release := followAgent(t, 2)
	if _, err := b.Register(ctx, "lead", lead.srv.URL); err != nil {
		t.Fatal(err)
	}
	sctx, disconnect := context.WithCancel(ctx)
	var id a2a.TaskID
	n := 0
	for ev, err := range b.StreamMessage(sctx, objectiveReq("stream", "Stream it", false)) {
		task, ok := ev.(*a2a.Task)
		if err != nil || !ok || n > 0 {
			t.Fatalf("first event %T %v", ev, err)
		}
		id = task.ID
		n++
		break
	}
	disconnect()
	first := awaitFollowTurn(t, b, string(id), 1)
	releaseFollow(release[0])
	wait(t, b, first.ID, "completed")
	second := awaitFollowTurn(t, b, string(id), 2)
	rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	events := []a2a.Event{}
	go func() {
		time.Sleep(300 * time.Millisecond)
		_, _ = b.ResolveFollow(ctx, string(id), second.ID, "done", "Streamed verdict")
		releaseFollow(release[1])
	}()
	for ev, err := range b.SubscribeToTask(rctx, &a2a.SubscribeToTaskRequest{ID: id}) {
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, ev)
	}
	if _, ok := events[0].(*a2a.Task); !ok || len(events) < 3 {
		t.Fatalf("events %v", events)
	}
	art, ok := events[len(events)-2].(*a2a.TaskArtifactUpdateEvent)
	last, ok2 := events[len(events)-1].(*a2a.TaskStatusUpdateEvent)
	if !ok || !ok2 || art.Artifact.Parts[0].Text() != "Streamed verdict" || last.Status.State != a2a.TaskStateCompleted {
		t.Fatalf("final events %+v %+v", events[len(events)-2], events[len(events)-1])
	}
	for ev, err := range b.SubscribeToTask(ctx, &a2a.SubscribeToTaskRequest{ID: id}) {
		if ev != nil || !errors.Is(err, a2a.ErrUnsupportedOperation) {
			t.Fatalf("terminal subscribe %v %v", ev, err)
		}
	}
}
