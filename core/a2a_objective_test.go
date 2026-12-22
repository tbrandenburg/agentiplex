package core

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/tbrandenburg/agentiplex/internal/security"
)

func objectiveRecord(id, caller, turnState string) (Delivery, Delivery) {
	now := time.Now().UTC()
	child := scopedID("ft-", "", id+":1")
	parent := Delivery{ID: id, Kind: "until-done", Caller: caller, IngressMessageID: "m-" + id, Target: "lead", Text: "objective", State: "continuing", UpdatedAt: now,
		Follow: &FollowThrough{Options: FollowOptions{MaxTurns: 3, TimeoutSeconds: 3600}, StartedAt: now, Deadline: now.Add(time.Hour), Turns: []string{child}}}
	return parent, Delivery{ID: child, ParentID: id, Target: "lead", Text: "turn", State: turnState, UpdatedAt: now}
}

func TestCancelTaskOnlyWhenNothingRuns(t *testing.T) {
	b := retentionBus(t)
	ctx := context.Background()
	busy, busyChild := objectiveRecord("a2a-busy", "", "accepted")
	idle, idleChild := objectiveRecord("a2a-idle", "", "completed")
	for _, d := range []Delivery{busy, busyChild} {
		putDelivery(t, b, d)
	}
	if _, err := b.CancelTask(ctx, &a2a.CancelTaskRequest{ID: "a2a-busy"}); !errors.Is(err, a2a.ErrTaskNotCancelable) {
		t.Fatalf("running work: %v", err)
	}
	if d, _ := b.Delivery("a2a-busy"); d.State != "continuing" {
		t.Fatalf("refused cancel changed state %s", d.State)
	}
	if err := b.save(&busyChild, "completed", ""); err != nil {
		t.Fatal(err)
	}
	putDelivery(t, b, idle)
	putDelivery(t, b, idleChild)
	if _, err := b.CancelTask(ctx, &a2a.CancelTaskRequest{ID: "a2a-idle"}); !errors.Is(err, a2a.ErrTaskNotCancelable) {
		t.Fatalf("another objective still open: %v", err)
	}
	if err := b.save(&busy, "failed", "done"); err != nil {
		t.Fatal(err)
	}
	task, err := b.CancelTask(ctx, &a2a.CancelTaskRequest{ID: "a2a-idle"})
	if err != nil || task.Status.State != a2a.TaskStateCanceled {
		t.Fatalf("cancel %+v %v", task, err)
	}
	if _, err = b.CancelTask(ctx, &a2a.CancelTaskRequest{ID: "a2a-idle"}); err != nil {
		t.Fatalf("idempotent cancel: %v", err)
	}
	if _, err = b.ResolveFollow(ctx, "a2a-idle", idleChild.ID, "done", "late"); !errors.Is(err, ErrConflict) {
		t.Fatalf("resolution after cancel: %v", err)
	}
	if _, err = b.CancelTask(ctx, &a2a.CancelTaskRequest{ID: "a2a-busy"}); !errors.Is(err, a2a.ErrTaskNotCancelable) {
		t.Fatalf("terminal task: %v", err)
	}
}

func TestListTasksIsCallerScopedAndPaged(t *testing.T) {
	b := retentionBus(t)
	for i, c := range []string{"alice", "alice", "bob"} {
		d, _ := objectiveRecord("a2a-t"+string(rune('a'+i)), c, "completed")
		d.State = "completed"
		d.UpdatedAt = time.Now().UTC().Add(time.Duration(i) * time.Second)
		putDelivery(t, b, d)
	}
	alice := security.WithPrincipal(context.Background(), security.Principal{Role: security.RoleAgent, AgentID: "alice"})
	page, err := b.ListTasks(alice, &a2a.ListTasksRequest{PageSize: 1})
	if err != nil || page.TotalSize != 2 || len(page.Tasks) != 1 || page.Tasks[0].ID != "a2a-tb" || page.NextPageToken == "" {
		t.Fatalf("page 1 %+v %v", page, err)
	}
	page, err = b.ListTasks(alice, &a2a.ListTasksRequest{PageSize: 1, PageToken: page.NextPageToken})
	if err != nil || len(page.Tasks) != 1 || page.Tasks[0].ID != "a2a-ta" || page.NextPageToken != "" {
		t.Fatalf("page 2 %+v %v", page, err)
	}
	bob := security.WithPrincipal(context.Background(), security.Principal{Role: security.RoleAgent, AgentID: "bob"})
	if other, err := b.ListTasks(bob, &a2a.ListTasksRequest{}); err != nil || len(other.Tasks) != 1 || other.Tasks[0].ID != "a2a-tc" {
		t.Fatalf("bob %+v %v", other, err)
	}
	if _, err = b.GetTask(bob, &a2a.GetTaskRequest{ID: "a2a-ta"}); !errors.Is(err, a2a.ErrTaskNotFound) {
		t.Fatalf("cross-caller get: %v", err)
	}
}

func TestObjectiveAuthorizationAndTruthfulStates(t *testing.T) {
	b := retentionBus(t)
	agent := security.WithPrincipal(context.Background(), security.Principal{Role: security.RoleAgent, AgentID: "lead"})
	if _, err := b.SendMessage(agent, &a2a.SendMessageRequest{Message: textMsg("m1", "objective")}); !errors.Is(err, a2a.ErrUnauthorized) {
		t.Fatalf("agent admission: %v", err)
	}
	op := security.WithPrincipal(context.Background(), security.Principal{Role: security.RoleOperator})
	if _, err := b.SendMessage(op, &a2a.SendMessageRequest{Message: textMsg("m1", "objective")}); !errors.Is(err, a2a.ErrUnsupportedOperation) {
		t.Fatalf("operator without a team: %v", err)
	}
	d, _ := objectiveRecord("a2a-u", "", "uncertain")
	d.State = "uncertain"
	d.Detail = "child unknown"
	task := objectiveTask(d, nil)
	if task.Status.State != a2a.TaskStateFailed || task.Status.Message == nil || !strings.Contains(task.Status.Message.Parts[0].Text(), "cannot confirm") {
		t.Fatalf("uncertain %+v", task.Status)
	}
	d.State, d.Detail = "input-required", "continuation turn budget exhausted"
	if got := objectiveTask(d, nil).Status.State; got != a2a.TaskStateFailed {
		t.Fatalf("non-resumable stop reported %s", got)
	}
}

func textMsg(id, text string) *a2a.Message {
	m := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart(text))
	m.ID = id
	return m
}
