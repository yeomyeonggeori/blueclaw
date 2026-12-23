package agentruntime

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate"
	"github.com/yeomyeonggeori/blueclaw/internal/policy"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

type ScheduleRunner struct {
	taskLauncher *TaskLauncher
	scheduler    task.Scheduler
	workspaceID  string
}

type ScheduleRunRequest struct {
	Schedule         task.Schedule
	ReferenceTime    time.Time
	PersonAccess     policy.PersonAccess
	WorkspaceID      string
	ResponseLanguage string
}

type ScheduleRunResult struct {
	Schedule     task.Schedule
	LaunchResult TaskLaunchResult
	DidRun       bool
}

func NewScheduleRunner(taskLauncher *TaskLauncher) ScheduleRunner {
	return ScheduleRunner{
		taskLauncher: taskLauncher,
		scheduler:    task.Scheduler{},
	}
}

func (scheduleRunner ScheduleRunner) RunIfDue(ctx context.Context, request ScheduleRunRequest) (ScheduleRunResult, error) {
	referenceTime := request.ReferenceTime
	if referenceTime.IsZero() {
		referenceTime = time.Now().UTC()
	}
	schedule := request.Schedule
	if !scheduleRunner.scheduler.IsScheduleDue(schedule, referenceTime) {
		return ScheduleRunResult{Schedule: schedule}, nil
	}
	if scheduleRunner.skipEmptyBriefing(ctx, request, referenceTime) {
		advancedSchedule, errorValue := scheduleRunner.scheduler.AdvanceSchedule(schedule, referenceTime)
		return ScheduleRunResult{Schedule: advancedSchedule}, errorValue
	}
	launchResult, errorValue := scheduleRunner.taskLauncher.Launch(ctx, scheduleRunner.launchRequestFor(request, referenceTime))
	if errorValue != nil {
		return ScheduleRunResult{}, errorValue
	}
	return scheduleRunner.advancedPast(schedule, referenceTime, launchResult)
}

func (scheduleRunner ScheduleRunner) ReportOutlivedStartWindow(ctx context.Context, request ScheduleRunRequest) (ScheduleRunResult, error) {
	launchResult := scheduleRunner.taskLauncher.FailWithoutRunning(
		ctx,
		scheduleRunner.launchRequestFor(request, request.ReferenceTime),
		"scheduled_start_window",
		outlivedStartWindowReason(request.Schedule, request.ReferenceTime),
	)
	return scheduleRunner.advancedPast(request.Schedule, request.ReferenceTime, launchResult)
}

func (scheduleRunner ScheduleRunner) advancedPast(schedule task.Schedule, referenceTime time.Time, launchResult TaskLaunchResult) (ScheduleRunResult, error) {
	advancedSchedule, errorValue := scheduleRunner.scheduler.AdvanceSchedule(schedule, referenceTime)
	if errorValue != nil {
		return ScheduleRunResult{}, errorValue
	}
	advancedSchedule.LastTaskRunID = launchResult.TurnResult.TaskRun.TaskRunID
	return ScheduleRunResult{Schedule: advancedSchedule, LaunchResult: launchResult, DidRun: true}, nil
}

func (scheduleRunner ScheduleRunner) launchRequestFor(request ScheduleRunRequest, referenceTime time.Time) TaskLaunchRequest {
	schedule := request.Schedule
	return TaskLaunchRequest{
		Source:                    TaskLaunchSourceScheduled,
		SourceReference:           schedule.ScheduleID,
		RequesterPersonID:         schedule.CreatorPersonID,
		ProfileName:               schedule.AgentProfileName,
		Platform:                  schedule.Platform,
		ConversationID:            task.ScheduleSessionID(schedule.ScheduleID),
		DeliveryConversationID:    schedule.ConversationID,
		ReplyTargetID:             schedule.ReplyTargetID,
		Prompt:                    schedule.Prompt,
		ResponseLanguage:          request.ResponseLanguage,
		ScheduledRun:              scheduledRunContext(schedule, referenceTime),
		ScheduledApprovedCall:     schedule.ApprovedCall,
		StandingApproval:          standingApprovalOf(schedule),
		PersonAccess:              request.PersonAccess,
		AccessibleConversationIDs: []string{task.ScheduleSessionID(schedule.ScheduleID)},
	}
}

func outlivedStartWindowReason(schedule task.Schedule, referenceTime time.Time) error {
	timeZone := scheduleTimeZone(schedule)
	reason := fmt.Sprintf(
		"the run scheduled for %s was not done by %s, and a scheduled run not done within %s of its time is reported instead of run late",
		formatOptionalScheduledRunTime(schedule.NextRunAt, timeZone),
		formatScheduledRunTime(referenceTime, timeZone),
		task.ScheduledRunStartWindow,
	)
	if lastError := strings.TrimSpace(schedule.LastError); lastError != "" {
		return errors.New(reason + "; its last attempt failed: " + lastError)
	}
	return errors.New(reason + "; no attempt started in time")
}

func scheduledRunContext(schedule task.Schedule, referenceTime time.Time) agentcontract.ScheduledRunContext {
	timeZone := scheduleTimeZone(schedule)
	return agentcontract.ScheduledRunContext{
		ScheduleID:        strings.TrimSpace(schedule.ScheduleID),
		Name:              strings.TrimSpace(schedule.Name),
		Kind:              string(schedule.Kind),
		Cadence:           describeScheduleCadence(schedule),
		CronExpression:    strings.TrimSpace(schedule.CronExpression),
		TimeZone:          timeZone,
		OccurrenceAt:      formatScheduledRunTime(scheduledRunOccurrenceAt(schedule, referenceTime), timeZone),
		RunAt:             formatOptionalScheduledRunTime(schedule.RunAt, timeZone),
		IntervalSecond:    schedule.IntervalSecond,
		CompletedRunCount: schedule.CompletedRunCount,
		MaxRunCount:       schedule.MaxRunCount,
		LastRunAt:         formatOptionalScheduledRunTime(schedule.LastRunAt, timeZone),
		NextRunAt:         formatOptionalScheduledRunTime(schedule.NextRunAt, timeZone),
		ExpiresAt:         formatOptionalScheduledRunTime(schedule.ExpiresAt, timeZone),
	}
}

func scheduledRunOccurrenceAt(schedule task.Schedule, referenceTime time.Time) time.Time {
	if schedule.NextRunAt != nil && !schedule.NextRunAt.IsZero() {
		return *schedule.NextRunAt
	}
	return referenceTime
}

func describeScheduleCadence(schedule task.Schedule) string {
	switch schedule.Kind {
	case task.ScheduleKindOnce:
		if schedule.RunAt == nil {
			return "one-time"
		}
		return "one-time at " + formatScheduledRunTime(*schedule.RunAt, scheduleTimeZone(schedule))
	case task.ScheduleKindInterval:
		if schedule.IntervalSecond <= 0 {
			return "interval"
		}
		return "every " + (time.Duration(schedule.IntervalSecond) * time.Second).String()
	case task.ScheduleKindCron:
		return describeCronScheduleCadence(schedule)
	default:
		return string(schedule.Kind)
	}
}

func describeCronScheduleCadence(schedule task.Schedule) string {
	cronExpression := strings.TrimSpace(schedule.CronExpression)
	timeZone := scheduleTimeZone(schedule)
	fieldTexts := strings.Fields(cronExpression)
	if len(fieldTexts) != 5 {
		return strings.TrimSpace("cron " + cronExpression + " " + timeZone)
	}
	timeText := singleCronTimeText(fieldTexts[1], fieldTexts[0])
	if timeText == "" {
		return "cron " + cronExpression + " " + timeZone
	}
	if fieldTexts[2] == "*" && fieldTexts[3] == "*" && fieldTexts[4] == "*" {
		return "daily at " + timeText + " " + timeZone
	}
	return "cron " + cronExpression + " at " + timeText + " " + timeZone
}

func singleCronTimeText(hourText string, minuteText string) string {
	hour, errorValue := strconv.Atoi(hourText)
	if errorValue != nil || hour < 0 || hour > 23 {
		return ""
	}
	minute, errorValue := strconv.Atoi(minuteText)
	if errorValue != nil || minute < 0 || minute > 59 {
		return ""
	}
	return fmt.Sprintf("%02d:%02d", hour, minute)
}

func scheduleTimeZone(schedule task.Schedule) string {
	return task.ScheduleTimeZoneName(schedule.TimeZone)
}

func formatOptionalScheduledRunTime(timeValue *time.Time, timeZone string) string {
	if timeValue == nil {
		return ""
	}
	return formatScheduledRunTime(*timeValue, timeZone)
}

func formatScheduledRunTime(timeValue time.Time, timeZone string) string {
	if timeValue.IsZero() {
		return ""
	}
	location, errorValue := time.LoadLocation(timeZone)
	if errorValue != nil {
		return timeValue.UTC().Format(time.RFC3339)
	}
	return timeValue.In(location).Format(time.RFC3339)
}

func standingApprovalOf(schedule task.Schedule) *approvalgate.StandingApproval {
	standingApproval := approvalgate.ScheduleStandingApproval(schedule.CreatorPersonID, schedule.ScheduleID)
	return &standingApproval
}
