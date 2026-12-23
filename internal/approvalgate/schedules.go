package approvalgate

import (
	"context"

	"github.com/yeomyeonggeori/blueclaw/internal/task"
)

type Schedules interface {
	ScheduleApprovedCall(context.Context, task.ApprovedCallScheduleRequest) (task.Schedule, error)
}

func (gate *Gate) UseSchedules(schedules Schedules) {
	gate.schedules = schedules
}
