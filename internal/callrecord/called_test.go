package callrecord

import (
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func TestARunWhoseCallsWereForgottenStillCountsAsHavingCalledAnExternalServer(t *testing.T) {
	ownWork := agentcontract.TaskEvent{Name: "tool.note_create.requested"}
	if CalledAnExternalServer([]agentcontract.TaskEvent{ownWork}) {
		t.Fatal("a run that only wrote a note called no external server")
	}
	if !CalledAnExternalServer([]agentcontract.TaskEvent{ownWork, {Name: task.TaskEventToolResultsForgotten}}) {
		t.Fatal("the forgotten calls were to an external server, so nothing may be remembered from this run")
	}
}
