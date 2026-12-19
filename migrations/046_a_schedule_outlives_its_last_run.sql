ALTER TABLE schedule DROP CONSTRAINT schedule_last_task_run_id_fkey;
ALTER TABLE schedule
  ADD CONSTRAINT schedule_last_task_run_id_fkey
  FOREIGN KEY (last_task_run_id) REFERENCES task_run(task_run_id) ON DELETE SET NULL;
