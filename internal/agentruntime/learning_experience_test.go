package agentruntime

import (
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func TestLearningExperienceCarriesWhatARehearsalNeedsToAskAgain(t *testing.T) {
	taskRunService := task.NewTaskRunService(task.NewTaskEventService())
	taskRun := taskRunService.CreateTaskRun("person-1", "conversation-1", "find the sample policy")
	taskRun.Status = agentcontract.TaskStatusCompleted
	request := TaskLaunchRequest{Source: TaskLaunchSourceConnector, RequesterPersonID: "person-1", RequesterName: "이샘플", ConversationType: "direct", Prompt: taskRun.Prompt}
	result := TaskLaunchResult{TurnResult: agentcontract.AgentTurnResult{TaskRun: taskRun}}

	experience, isComplete := LearningExperienceOf(request, result, nil, nil, nil)

	if !isComplete || experience.Audience != "person:person-1" {
		t.Fatalf("expected a completed person experience, got %+v", experience)
	}
	rehearsed, errorValue := (&Rehearser{}).requestFor(experience)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if rehearsed.Prompt != request.Prompt || rehearsed.RequesterName != request.RequesterName || rehearsed.ConversationType != request.ConversationType || rehearsed.Source != request.Source {
		t.Fatalf("rehearsal would ask %+v, the original asked %+v", rehearsed, request)
	}
}

func TestLearningExperienceIgnoresOpenTask(t *testing.T) {
	taskRunService := task.NewTaskRunService(task.NewTaskEventService())
	taskRun := taskRunService.CreateTaskRun("person-1", "conversation-1", "still working")

	experience, isComplete := LearningExperienceOf(TaskLaunchRequest{RequesterPersonID: "person-1", Prompt: taskRun.Prompt}, TaskLaunchResult{TurnResult: agentcontract.AgentTurnResult{TaskRun: taskRun}}, nil, nil, nil)

	if isComplete || experience.TaskID != "" {
		t.Fatalf("expected an open task to be ignored, got %+v", experience)
	}
}

func TestATaskAnExternalServerAnsweredIsNotLearnedFrom(t *testing.T) {
	taskRunService := task.NewTaskRunService(task.NewTaskEventService())
	taskRun := taskRunService.CreateTaskRun("person-1", "conversation-1", "summarize my unread mail")
	taskRun.Status = agentcontract.TaskStatusCompleted
	events := []agentcontract.TaskEvent{{TaskRunID: taskRun.TaskRunID, Name: agentcontract.ToolTaskEventName("gmail__search_threads", agentcontract.ToolTaskEventRequestedSuffix), Body: "{}"}}
	isAnsweredByAnExternalServer := func(toolName string) bool { return toolName == "gmail__search_threads" }

	experience, isComplete := LearningExperienceOf(TaskLaunchRequest{RequesterPersonID: "person-1", Prompt: taskRun.Prompt}, TaskLaunchResult{TurnResult: agentcontract.AgentTurnResult{TaskRun: taskRun}}, events, nil, isAnsweredByAnExternalServer)

	if isComplete || experience.TaskID != "" {
		t.Fatalf("a task that read the person's mail became learning evidence: %+v", experience)
	}
}
