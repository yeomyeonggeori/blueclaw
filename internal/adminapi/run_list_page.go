package adminapi

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/task"
)

var errRunListCursor = errors.New("cursor is not one a previous run list gave")

type runListPosition struct {
	CreatedAt time.Time `json:"createdAt"`
	TaskRunID string    `json:"taskRunID"`
}

type runListPage struct {
	taskRuns   []task.TaskRun
	nextCursor string
}

func pageOfRuns(taskRuns []task.TaskRun, cursor string, offsetValue string, limitValue string) (runListPage, error) {
	remaining, errorValue := runsAfterCursor(taskRuns, cursor)
	if errorValue != nil {
		return runListPage{}, errorValue
	}
	paged := pageTaskRunList(remaining, offsetValue, limitValue)
	if len(paged) == 0 || parseNonNegativeInteger(offsetValue)+len(paged) >= len(remaining) {
		return runListPage{taskRuns: paged}, nil
	}
	return runListPage{taskRuns: paged, nextCursor: cursorOfRun(paged[len(paged)-1])}, nil
}

func runsAfterCursor(taskRuns []task.TaskRun, cursor string) ([]task.TaskRun, error) {
	if strings.TrimSpace(cursor) == "" {
		return taskRuns, nil
	}
	after, errorValue := runListPositionOf(cursor)
	if errorValue != nil {
		return nil, errorValue
	}
	start := slices.IndexFunc(taskRuns, func(taskRun task.TaskRun) bool {
		return compareNewestFirst(after, positionOfRun(taskRun)) < 0
	})
	if start < 0 {
		return []task.TaskRun{}, nil
	}
	return taskRuns[start:], nil
}

func positionOfRun(taskRun task.TaskRun) runListPosition {
	return runListPosition{CreatedAt: taskRun.CreatedAt.Round(0), TaskRunID: taskRun.TaskRunID}
}

func compareNewestFirst(left runListPosition, right runListPosition) int {
	return cmp.Or(right.CreatedAt.Compare(left.CreatedAt), cmp.Compare(left.TaskRunID, right.TaskRunID))
}

func cursorOfRun(taskRun task.TaskRun) string {
	document, _ := json.Marshal(positionOfRun(taskRun))
	return base64.RawURLEncoding.EncodeToString(document)
}

func runListPositionOf(cursor string) (runListPosition, error) {
	document, errorValue := base64.RawURLEncoding.DecodeString(strings.TrimSpace(cursor))
	if errorValue != nil {
		return runListPosition{}, errRunListCursor
	}
	var position runListPosition
	if json.Unmarshal(document, &position) != nil || position.TaskRunID == "" || position.CreatedAt.IsZero() {
		return runListPosition{}, errRunListCursor
	}
	return position, nil
}
