package main

import (
	"context"
	"fmt"
	"log"
	"time"
)

const taskSchedulerInterval = 30 * time.Second

func (s *service) runTaskScheduler(ctx context.Context) {
	s.runDueTasks(ctx, time.Now())
	ticker := time.NewTicker(taskSchedulerInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.runDueTasks(ctx, now)
		}
	}
}

func (s *service) runDueTasks(ctx context.Context, now time.Time) {
	for _, task := range s.store.dueTasks(now) {
		if ctx.Err() != nil {
			return
		}
		if s.jobs.busy(task.RepositoryID) {
			message := "Skipped because the repository already has an active job"
			s.store.recordTaskRun(
				task.RepositoryID,
				task.ID,
				now,
				"skipped",
				message,
			)
			s.notifyTaskSkipped(task, task.Name, message, now)
			log.Printf("scheduled task %s skipped: repository %s is busy", task.ID, task.RepositoryID)
			continue
		}
		job, err := s.queueTaskBackup(task, "scheduled")
		if err != nil {
			message := fmt.Sprintf("Scheduled backup could not start: %v", err)
			s.store.recordTaskRun(task.RepositoryID, task.ID, now, jobFailed, message)
			s.notifyTaskStartFailure(task, task.Name, message, now)
			log.Printf("scheduled task %s failed to start: %v", task.ID, err)
			continue
		}
		log.Printf(
			"scheduled task %s started as job %s for repository %s",
			task.ID,
			job.ID,
			task.RepositoryID,
		)
	}
}
