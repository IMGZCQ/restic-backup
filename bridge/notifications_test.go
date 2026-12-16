package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type notificationTestEnv struct {
	service    *service
	store      *store
	repository repositoryRecord
	events     <-chan webhookPayload
}

func newNotificationTestEnv(t *testing.T) notificationTestEnv {
	t.Helper()

	store, err := openStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repository, err := store.createRepository(
		"Notification repository",
		filepath.Join(t.TempDir(), "repository"),
		"repository-password",
		false,
		nil,
		nil,
		"",
	)
	if err != nil {
		t.Fatal(err)
	}

	events := make(chan webhookPayload, 16)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		var payload webhookPayload
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			http.Error(w, "invalid payload", http.StatusBadRequest)
			return
		}
		events <- payload
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)

	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	svc := &service{
		store:      store,
		httpClient: server.Client(),
		clock: func() time.Time {
			return now
		},
	}
	if err := svc.setWebhookURL(server.URL); err != nil {
		t.Fatal(err)
	}

	return notificationTestEnv{
		service:    svc,
		store:      store,
		repository: repository.repositoryRecord,
		events:     events,
	}
}

func updateNotificationPreferences(
	t *testing.T,
	store *store,
	preferences notificationPreferences,
) {
	t.Helper()
	if err := store.updateSettings(nil, nil, &preferences); err != nil {
		t.Fatal(err)
	}
}

func waitForWebhookPayload(t *testing.T, events <-chan webhookPayload) webhookPayload {
	t.Helper()
	select {
	case payload := <-events:
		return payload
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for webhook payload")
		return webhookPayload{}
	}
}

func assertNoWebhookPayload(t *testing.T, events <-chan webhookPayload) {
	t.Helper()
	select {
	case payload := <-events:
		t.Fatalf("unexpected webhook payload: %+v", payload)
	case <-time.After(150 * time.Millisecond):
	}
}

func TestLegacyConfigUsesNotificationDefaults(t *testing.T) {
	dataDir := t.TempDir()
	config := []byte(`{
		"schema": 2,
		"defaultHost": "legacy-host",
		"repositories": []
	}`)
	if err := os.WriteFile(filepath.Join(dataDir, "config.json"), config, 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := openStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	preferences := store.notificationPreferences()
	if !preferences.Failures ||
		preferences.TaskStarted ||
		!preferences.TaskSucceeded ||
		!preferences.TaskSkipped ||
		!preferences.RepositoryUnreachable ||
		!preferences.Overdue ||
		!preferences.StorageExhausted {
		t.Fatalf("unexpected notification defaults: %+v", preferences)
	}
}

func TestNotificationPreferencesPersist(t *testing.T) {
	dataDir := t.TempDir()
	store, err := openStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	preferences := notificationPreferences{
		Failures:              true,
		TaskStarted:           true,
		TaskSucceeded:         false,
		TaskSkipped:           true,
		RepositoryUnreachable: false,
		Overdue:               true,
		StorageExhausted:      false,
	}
	updateNotificationPreferences(t, store, preferences)

	reloaded, err := openStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if actual := reloaded.notificationPreferences(); actual != preferences {
		t.Fatalf("notification preferences did not persist: got %+v want %+v", actual, preferences)
	}
}

func TestScheduledTaskStartedNotificationIsEnabledAndDeduplicated(t *testing.T) {
	env := newNotificationTestEnv(t)
	preferences := defaultNotificationPreferences()
	preferences.TaskStarted = true
	updateNotificationPreferences(t, env.store, preferences)

	task := backupTaskRecord{
		ID:           "task-start",
		RepositoryID: env.repository.ID,
		Name:         "Nightly documents",
	}
	view := jobView{
		ID:           "job-start",
		RepositoryID: env.repository.ID,
		TaskID:       task.ID,
		TaskName:     task.Name,
		Trigger:      "scheduled",
		Status:       jobQueued,
	}
	env.service.notifyTaskStarted(task, view)
	payload := waitForWebhookPayload(t, env.events)
	if payload.Event != "backup_task_started" ||
		payload.Trigger != "scheduled" ||
		payload.Status != jobRunning ||
		payload.JobID != view.ID ||
		payload.TaskID != task.ID ||
		payload.TaskName != task.Name {
		t.Fatalf("unexpected start notification: %+v", payload)
	}
	if payload.Title != "定时备份已开始" ||
		!strings.Contains(payload.Message, task.Name) ||
		!strings.Contains(payload.Message, "已开始执行") {
		t.Fatalf("unexpected start notification copy: %+v", payload)
	}

	env.service.notifyTaskStarted(task, view)
	env.service.notifyTaskStarted(task, jobView{
		ID:           "job-manual",
		RepositoryID: env.repository.ID,
		TaskID:       task.ID,
		TaskName:     task.Name,
		Trigger:      "manual",
		Status:       jobQueued,
	})
	assertNoWebhookPayload(t, env.events)
}

func TestScheduledTaskSucceededNotificationIsEnabled(t *testing.T) {
	env := newNotificationTestEnv(t)
	preferences := defaultNotificationPreferences()
	preferences.TaskSucceeded = true
	updateNotificationPreferences(t, env.store, preferences)

	view := jobView{
		ID:           "job-success",
		RepositoryID: env.repository.ID,
		TaskID:       "task-success",
		TaskName:     "Weekly photos",
		Trigger:      "scheduled",
		Status:       jobSuccess,
	}
	env.service.notifyTaskSucceeded(view)
	payload := waitForWebhookPayload(t, env.events)
	if payload.Event != "backup_task_succeeded" ||
		payload.Trigger != "scheduled" ||
		payload.Status != jobSuccess ||
		payload.JobID != view.ID ||
		payload.TaskID != view.TaskID ||
		payload.TaskName != view.TaskName {
		t.Fatalf("unexpected success notification: %+v", payload)
	}
	if payload.Title != "定时备份已完成" || !strings.Contains(payload.Message, view.TaskName) {
		t.Fatalf("unexpected success notification copy: %+v", payload)
	}

	env.service.notifyTaskSucceeded(jobView{
		ID:           "job-manual-success",
		RepositoryID: env.repository.ID,
		TaskID:       "manual-task",
		TaskName:     "Manual task",
		Trigger:      "manual",
		Status:       jobSuccess,
	})
	env.service.notifyTaskSucceeded(jobView{
		ID:           "job-scheduled-failure",
		RepositoryID: env.repository.ID,
		TaskID:       "failed-task",
		TaskName:     "Failed task",
		Trigger:      "scheduled",
		Status:       jobFailed,
	})
	assertNoWebhookPayload(t, env.events)
}

func TestDisabledNotificationPreferencesSuppressEvents(t *testing.T) {
	env := newNotificationTestEnv(t)
	updateNotificationPreferences(t, env.store, notificationPreferences{})

	task := backupTaskRecord{
		ID:           "disabled-task",
		RepositoryID: env.repository.ID,
		Name:         "Disabled task",
	}
	env.service.notifyRepositoryUnreachable(env.repository, "repository is offline")
	env.service.notifyTaskSkipped(task, task.Name, "repo busy", time.Now().UTC())
	env.service.notifyTaskStartFailure(task, task.Name, "cannot start", time.Now().UTC())
	env.service.notifyBackupResult(jobView{
		ID:           "disabled-backup",
		RepositoryID: env.repository.ID,
		Action:       "backup",
		Status:       jobFailed,
		Error:        "backup failed",
	}, repositoryRecord{
		ID:                        env.repository.ID,
		Name:                      env.repository.Name,
		ConsecutiveBackupFailures: 1,
	})
	env.service.notifyTaskStarted(task, jobView{
		ID:           "disabled-start",
		RepositoryID: env.repository.ID,
		TaskID:       task.ID,
		TaskName:     task.Name,
		Trigger:      "scheduled",
		Status:       jobQueued,
	})
	env.service.notifyTaskSucceeded(jobView{
		ID:           "disabled-success",
		RepositoryID: env.repository.ID,
		TaskID:       task.ID,
		TaskName:     task.Name,
		Trigger:      "scheduled",
		Status:       jobSuccess,
	})

	assertNoWebhookPayload(t, env.events)
}

func TestBackupFailureNotificationUsesThresholds(t *testing.T) {
	env := newNotificationTestEnv(t)
	preferences := defaultNotificationPreferences()
	preferences.StorageExhausted = false
	updateNotificationPreferences(t, env.store, preferences)

	view := jobView{
		ID:           "failed-backup",
		RepositoryID: env.repository.ID,
		Action:       "backup",
		TaskID:       "failed-task",
		TaskName:     "Failed task",
		Trigger:      "scheduled",
		Status:       jobFailed,
		Error:        "access denied",
	}
	record := repositoryRecord{
		ID:                        env.repository.ID,
		Name:                      env.repository.Name,
		ConsecutiveBackupFailures: 3,
	}
	env.service.notifyBackupResult(view, record)
	assertNoWebhookPayload(t, env.events)

	record.ConsecutiveBackupFailures = 10
	env.service.notifyBackupResult(view, record)
	payload := waitForWebhookPayload(t, env.events)
	if payload.Event != "backup_failed" ||
		payload.Trigger != "scheduled" ||
		payload.Status != jobFailed ||
		payload.JobID != view.ID ||
		payload.TaskID != view.TaskID {
		t.Fatalf("unexpected failure notification: %+v", payload)
	}
	if payload.Title != "备份连续失败 10 次" ||
		!strings.Contains(payload.Message, "已连续失败 10 次") ||
		!strings.Contains(payload.Message, "access denied") {
		t.Fatalf("unexpected failure notification copy: %+v", payload)
	}
}
