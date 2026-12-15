package task

// ForgetEndedTaskRunEvents drops the copy of a run's ledger the event service
// keeps in memory once the run has ended. Register it only where the ledger
// has a repository: without one, that copy is the ledger.
func ForgetEndedTaskRunEvents(taskEventService *TaskEventService) func(TaskRun) {
	return func(taskRun TaskRun) {
		if !taskRunHasEnded(taskRun.Status) {
			return
		}
		taskEventService.RemoveTaskRunEvents(taskRun.TaskRunID)
	}
}
