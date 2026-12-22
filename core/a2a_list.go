package core

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/a2aproject/a2a-go/v2/a2a"
)

// ListTasks lists the caller's ingress tasks, newest update first. The page
// token is a cursor over (update time, ID), so paging stays stable while tasks
// change. Filters: contextId, status and statusTimestampAfter.
func (b *Bus) ListTasks(ctx context.Context, req *a2a.ListTasksRequest) (*a2a.ListTasksResponse, error) {
	if req == nil || req.Tenant != "" || req.PageSize < 0 || req.PageSize > 100 || (req.HistoryLength != nil && *req.HistoryLength < 0) {
		return nil, a2a.ErrInvalidParams
	}
	size := req.PageSize
	if size == 0 {
		size = 50
	}
	var cursorAt int64
	var cursorID string
	if req.PageToken != "" {
		if _, err := fmt.Sscanf(req.PageToken, "%d:%s", &cursorAt, &cursorID); err != nil || !validID.MatchString(cursorID) {
			return nil, a2a.ErrInvalidParams
		}
	}
	ks, err := keys(b.store.Deliveries)
	if err != nil {
		return nil, a2a.ErrInternalError
	}
	type entry struct {
		at   int64
		task *a2a.Task
	}
	var all []entry
	for _, id := range ks {
		if !strings.HasPrefix(id, ingressPrefix) {
			continue
		}
		d, err := b.DeliveryFor(ctx, id)
		if err != nil || d.IngressMessageID == "" || d.State == "preparing" {
			continue
		}
		t := ingressTask(d, req.HistoryLength)
		if (req.ContextID != "" && t.ContextID != req.ContextID) || (req.Status != "" && t.Status.State != req.Status) ||
			(req.StatusTimestampAfter != nil && !d.UpdatedAt.After(*req.StatusTimestampAfter)) {
			continue
		}
		if !req.IncludeArtifacts {
			t.Artifacts = nil
		}
		all = append(all, entry{d.UpdatedAt.UnixNano(), t})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].at != all[j].at {
			return all[i].at > all[j].at
		}
		return all[i].task.ID > all[j].task.ID
	})
	resp := &a2a.ListTasksResponse{Tasks: []*a2a.Task{}, TotalSize: len(all), PageSize: size}
	for _, e := range all {
		if req.PageToken != "" && (e.at > cursorAt || (e.at == cursorAt && string(e.task.ID) >= cursorID)) {
			continue
		}
		if len(resp.Tasks) == size {
			last := resp.Tasks[size-1]
			resp.NextPageToken = fmt.Sprintf("%d:%s", last.Status.Timestamp.UnixNano(), last.ID)
			break
		}
		resp.Tasks = append(resp.Tasks, e.task)
	}
	return resp, nil
}
