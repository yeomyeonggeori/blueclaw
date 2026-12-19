package acpsession

import (
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
)

type stepsBeforeLaunch struct {
	lastReachedAt time.Time
	timings       []agentruntime.StepBeforeLaunch
}

func newStepsBeforeLaunch() *stepsBeforeLaunch {
	return &stepsBeforeLaunch{lastReachedAt: time.Now()}
}

func (steps *stepsBeforeLaunch) reached(name string) {
	reachedAt := time.Now()
	steps.timings = append(steps.timings, agentruntime.StepBeforeLaunch{Name: name, StartedAt: steps.lastReachedAt, Duration: reachedAt.Sub(steps.lastReachedAt)})
	steps.lastReachedAt = reachedAt
}
