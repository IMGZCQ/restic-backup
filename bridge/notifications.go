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
	reason := notificationReason(message)
	s.notifyEvent(
		record,
		"repository-unreachable",
		"unreachable",
		"repository_unreachable",
		"备份仓库无法连接",
		fmt.Sprintf(
			"仓库「%s」健康检查失败：%s。请检查网络、仓库地址与登录凭据，确认服务器可访问后重试。",
			repositoryLabel(record),
			reason,
		),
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
	repository := repositoryLabel(record)
	task := notificationTaskLabel(view.TaskName)
	reason := notificationReason(message)
	if preferences.Failures &&
		(failures == 1 || failures == 2 || failures == 10 || failures == 20) {
		title := "备份失败"
		detail := fmt.Sprintf(
			"仓库「%s」的任务「%s」备份失败：%s。请打开任务日志查看详细原因，修复后重新执行备份。",
			repository,
			task,
			reason,
		)
		if failures > 1 {
			title = fmt.Sprintf("备份连续失败 %d 次", failures)
			detail = fmt.Sprintf(
				"仓库「%s」的任务「%s」已连续失败 %d 次：%s。请尽快打开任务日志排查，修复后重新执行备份。",
				repository,
				task,
				failures,
				reason,
			)
		}
		s.notifyEvent(
			record,
			"backup-failure",
			strconv.Itoa(failures),
			"backup_failed",
			title,
			detail,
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
			"备份存储空间不足",
			fmt.Sprintf(
				"仓库「%s」的任务「%s」备份未完成：存储空间不足（%s）。请清理磁盘空间或更换容量更充足的备份位置后重试。",
				repository,
				task,
				reason,
			),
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
		"定时备份已跳过",
		fmt.Sprintf(
			"定时备份任务「%s」本次已跳过：%s。请等待当前任务结束后再试，下次计划会继续执行。",
			notificationTaskLabel(taskName),
			notificationReason(message),
		),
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
		"定时备份启动失败",
		fmt.Sprintf(
			"定时备份任务「%s」无法启动：%s。请检查仓库配置与应用运行状态后重试。",
			notificationTaskLabel(taskName),
			notificationReason(message),
		),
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
			"仓库「%s」已连续超过 %d 小时没有成功备份。请尽快执行一次备份；如果上次备份失败，请先查看失败原因。",
			repositoryLabel(record),
			settings.OverdueThresholdHours,
		)
		if record.LastBackupError != "" {
			message += "上次错误：" + notificationReason(record.LastBackupError) + "。"
		}
		s.notifyEvent(
			record,
			"backup-overdue",
			"overdue",
			"backup_overdue",
			"备份已超期",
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
		"定时备份已开始",
		fmt.Sprintf(
			"定时备份任务「%s」已开始执行，完成后会再发送一条结果通知。",
			notificationTaskLabel(taskName),
		),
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
		"定时备份已完成",
		fmt.Sprintf(
			"定时备份任务「%s」已成功完成，可前往快照页查看本次新快照。",
			notificationTaskLabel(taskName),
		),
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

const notificationUnknownReason = "未返回具体原因"

// repositoryLabel 返回通知里展示的仓库名称；缺失时退回仓库 ID。
func repositoryLabel(record repositoryRecord) string {
	if name := strings.TrimSpace(record.Name); name != "" {
		return name
	}
	if id := strings.TrimSpace(record.ID); id != "" {
		return id
	}
	return "未命名仓库"
}

// notificationTaskLabel 返回通知里展示的任务名称；手动备份没有任务名时用固定文案。
func notificationTaskLabel(value string) string {
	if name := strings.TrimSpace(value); name != "" {
		return name
	}
	return "手动备份"
}

// notificationReason 把已知的调度提示翻译成中文，其余保留原始技术原因，便于排查。
func notificationReason(message string) string {
	trimmed := strings.TrimSpace(message)
	if trimmed == "" {
		return notificationUnknownReason
	}
	if strings.Contains(
		strings.ToLower(trimmed),
		"skipped because the repository already has an active job",
	) {
		return "同一仓库正有任务执行"
	}
	const startFailurePrefix = "Scheduled backup could not start: "
	if strings.HasPrefix(trimmed, startFailurePrefix) {
		trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, startFailurePrefix))
		if trimmed == "" {
			return notificationUnknownReason
		}
	}
	return trimmed
}

func isStorageExhaustion(message string) bool {
	message = strings.ToLower(message)
	return strings.Contains(message, "no space left") ||
		strings.Contains(message, "insufficient storage") ||
		strings.Contains(message, "not enough space")
}
