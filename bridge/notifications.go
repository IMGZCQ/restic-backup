package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type webhookPayload struct {
	Event      string         `json:"event"`
	Title      string         `json:"title"`
	Message    string         `json:"message"`
	Severity   string         `json:"severity"`
	OccurredAt time.Time      `json:"occurredAt"`
	Repository map[string]any `json:"repository,omitempty"`
	JobID      string         `json:"jobId,omitempty"`
	TaskID     string         `json:"taskId,omitempty"`
	TaskName   string         `json:"taskName,omitempty"`
	Trigger    string         `json:"trigger,omitempty"`
	Status     string         `json:"status,omitempty"`
}

type webhookMetadata struct {
	JobID    string
	TaskID   string
	TaskName string
	Trigger  string
	Status   string
}

func validateWebhookURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("webhook URL is required")
	}
	if len(value) > 4096 || strings.ContainsAny(value, "\x00\r\n") {
		return "", errors.New("webhook URL is invalid")
	}
	parsed, err := url.ParseRequestURI(value)
	if err != nil || parsed.Host == "" {
		return "", errors.New("webhook URL must be an absolute HTTP or HTTPS URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", errors.New("webhook URL must use HTTP or HTTPS")
	}
	if parsed.User != nil {
		return "", errors.New("webhook URL must not contain embedded credentials")
	}
	return value, nil
}

func (s *service) setWebhookURL(value string) error {
	clean, err := validateWebhookURL(value)
	if err != nil {
		return err
	}
	return s.store.setWebhookURL(clean)
}

// testWebhook 旧版接口：向已保存的「自定义」渠道发一条测试通知。
func (s *service) testWebhook(ctx context.Context) error {
	result, err := s.testNotificationChannel(ctx, notificationChannelCustom, notificationChannelCredential{})
	if err != nil {
		return err
	}
	if !result.OK {
		return errors.New(result.Message)
	}
	return nil
}

func (s *service) notifyRepositoryUnreachable(record repositoryRecord, message string) {
	if !s.store.notificationPreferences().RepositoryUnreachable {
		return
	}
	s.notifyEvent(
		record,
		"repository-unreachable",
		"unreachable",
		"repository_unreachable",
		"Backup repository is unreachable",
		message,
		"error",
		webhookMetadata{Status: "unreachable"},
	)
}

func (s *service) notifyBackupResult(view jobView, record repositoryRecord) {
	if view.Action != "backup" || record.ID == "" {
		return
	}
	if view.Status != jobFailed && view.Status != jobPartial {
		return
	}

	message := strings.TrimSpace(view.Error)
	if message == "" {
		message = strings.TrimSpace(view.Warning)
	}
	if message == "" {
		message = view.Message
	}
	preferences := s.store.notificationPreferences()
	metadata := webhookMetadata{
		JobID:    view.ID,
		TaskID:   view.TaskID,
		TaskName: view.TaskName,
		Trigger:  view.Trigger,
		Status:   view.Status,
	}
	failures := record.ConsecutiveBackupFailures
	if preferences.Failures &&
		(failures == 1 || failures == 2 || failures == 10 || failures == 20) {
		s.notifyEvent(
			record,
			"backup-failure",
			strconv.Itoa(failures),
			"backup_failed",
			"Backup failed",
			message,
			"error",
			metadata,
		)
	}
	if preferences.StorageExhausted && isStorageExhaustion(message) {
		s.notifyEvent(
			record,
			"storage-exhausted",
			"active",
			"storage_exhausted",
			"Backup storage is full",
			message,
			"error",
			metadata,
		)
	}
}

func (s *service) notifyTaskSkipped(task backupTaskRecord, taskName, message string, now time.Time) {
	if !s.store.notificationPreferences().TaskSkipped {
		return
	}
	stateValue := now.UTC().Format(time.RFC3339)
	if task.NextRunAt != nil {
		stateValue = task.NextRunAt.UTC().Format(time.RFC3339)
	}
	record := repositoryRecord{ID: task.RepositoryID, Name: taskName}
	s.notifyEvent(
		record,
		"task-skipped:"+task.ID,
		stateValue,
		"backup_task_skipped",
		"Scheduled backup was skipped",
		message,
		"warning",
		webhookMetadata{
			TaskID:   task.ID,
			TaskName: taskName,
			Trigger:  "scheduled",
			Status:   "skipped",
		},
	)
}

func (s *service) notifyTaskStartFailure(task backupTaskRecord, taskName, message string, now time.Time) {
	if !s.store.notificationPreferences().TaskSkipped {
		return
	}
	stateValue := now.UTC().Format(time.RFC3339)
	if task.NextRunAt != nil {
		stateValue = task.NextRunAt.UTC().Format(time.RFC3339)
	}
	record := repositoryRecord{ID: task.RepositoryID, Name: taskName}
	s.notifyEvent(
		record,
		"task-start-failure:"+task.ID,
		stateValue,
		"backup_task_start_failed",
		"Scheduled backup could not start",
		message,
		"error",
		webhookMetadata{
			TaskID:   task.ID,
			TaskName: taskName,
			Trigger:  "scheduled",
			Status:   jobFailed,
		},
	)
}

func (s *service) notifyOverdueRepositories(now time.Time) {
	settings := s.store.settings()
	if settings.NotificationPreferences == nil || !settings.NotificationPreferences.Overdue {
		return
	}
	threshold := time.Duration(settings.OverdueThresholdHours) * time.Hour
	if threshold <= 0 {
		return
	}
	for _, record := range s.store.listRepositories() {
		reference := record.CreatedAt.UTC()
		if record.LastBackupAt != nil {
			reference = record.LastBackupAt.UTC()
		}
		if now.UTC().Sub(reference) < threshold {
			continue
		}
		message := fmt.Sprintf(
			"No successful backup has completed for more than %d hours.",
			settings.OverdueThresholdHours,
		)
		if record.LastBackupError != "" {
			message += " Last error: " + record.LastBackupError
		}
		s.notifyEvent(
			record,
			"backup-overdue",
			"overdue",
			"backup_overdue",
			"Backup is overdue",
			message,
			"warning",
			webhookMetadata{Status: "overdue"},
		)
	}
}

func (s *service) notifyTaskStarted(task backupTaskRecord, view jobView) {
	if view.Trigger != "scheduled" || !s.store.notificationPreferences().TaskStarted {
		return
	}
	taskName := strings.TrimSpace(view.TaskName)
	if taskName == "" {
		taskName = task.Name
	}
	record := repositoryRecord{ID: task.RepositoryID, Name: taskName}
	s.notifyEvent(
		record,
		"task-started:"+task.ID,
		view.ID,
		"backup_task_started",
		"Scheduled backup started",
		"Scheduled backup task started: "+taskName,
		"info",
		webhookMetadata{
			JobID:    view.ID,
			TaskID:   task.ID,
			TaskName: taskName,
			Trigger:  view.Trigger,
			Status:   jobRunning,
		},
	)
}

func (s *service) notifyTaskSucceeded(view jobView) {
	if view.Trigger != "scheduled" ||
		view.Status != jobSuccess ||
		!s.store.notificationPreferences().TaskSucceeded {
		return
	}
	taskName := strings.TrimSpace(view.TaskName)
	if taskName == "" {
		taskName = view.TaskID
	}
	record := repositoryRecord{ID: view.RepositoryID, Name: taskName}
	s.notifyEvent(
		record,
		"task-succeeded:"+view.TaskID,
		view.ID,
		"backup_task_succeeded",
		"Scheduled backup completed",
		"Scheduled backup task completed successfully: "+taskName,
		"info",
		webhookMetadata{
			JobID:    view.ID,
			TaskID:   view.TaskID,
			TaskName: taskName,
			Trigger:  view.Trigger,
			Status:   view.Status,
		},
	)
}

func (s *service) notifyEvent(
	record repositoryRecord,
	stateKey,
	stateValue,
	event,
	title,
	message,
	severity string,
	metadata webhookMetadata,
) {
	channels := s.store.configuredNotificationChannels()
	if len(channels) == 0 {
		return
	}
	updated, changed, err := s.store.markNotificationState(record.ID, stateKey, stateValue)
	if err != nil || !changed {
		return
	}
	if updated.Name != "" {
		record = updated
	}
	message = safeJobText(strings.TrimSpace(message))
	if len(message) > 1000 {
		message = message[:1000] + "..."
	}
	payload := webhookPayload{
		Event:      event,
		Title:      title,
		Message:    message,
		Severity:   severity,
		OccurredAt: s.clockNow().UTC(),
		JobID:      metadata.JobID,
		TaskID:     metadata.TaskID,
		TaskName:   safeJobText(metadata.TaskName),
		Trigger:    metadata.Trigger,
		Status:     metadata.Status,
		Repository: map[string]any{
			"id":   record.ID,
			"name": record.Name,
		},
	}
	go func() {
		// 每个渠道单独计时，避免一条慢渠道拖垮其余渠道的投递。
		for _, channel := range channels {
			ctx, cancel := context.WithTimeout(context.Background(), webhookDeliveryTimeout)
			result := s.deliverChannel(ctx, channel.Type, channel.Cred, payload)
			cancel()
			if !result.OK {
				// 只记录渠道、事件与脱敏后的原因，绝不写入完整地址或密钥。
				log.Printf(
					"notification %s via %s failed: %s",
					payload.Event,
					channel.Type,
					result.Message,
				)
			}
		}
	}()
}

func isStorageExhaustion(message string) bool {
	message = strings.ToLower(message)
	return strings.Contains(message, "no space left") ||
		strings.Contains(message, "insufficient storage") ||
		strings.Contains(message, "not enough space")
}
