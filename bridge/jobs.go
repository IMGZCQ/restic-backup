package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	jobQueued    = "queued"
	jobRunning   = "running"
	jobSuccess   = "success"
	jobPartial   = "partial"
	jobFailed    = "failed"
	jobCancelled = "cancelled"
)

type jobProgress struct {
	PercentDone    float64 `json:"percentDone"`
	BytesDone      int64   `json:"bytesDone"`
	TotalBytes     int64   `json:"totalBytes"`
	FilesDone      int64   `json:"filesDone"`
	TotalFiles     int64   `json:"totalFiles"`
	SecondsElapsed float64 `json:"secondsElapsed"`
}

type jobOutcome struct {
	Message string `json:"message,omitempty"`
	Warning string `json:"warning,omitempty"`
	Partial bool   `json:"partial,omitempty"`
	Data    any    `json:"data,omitempty"`
}

type jobView struct {
	ID           string      `json:"id"`
	RepositoryID string      `json:"repositoryId"`
	Action       string      `json:"action"`
	TaskID       string      `json:"taskId,omitempty"`
	TaskName     string      `json:"taskName,omitempty"`
	Trigger      string      `json:"trigger,omitempty"`
	Status       string      `json:"status"`
	Message      string      `json:"message,omitempty"`
	Warning      string      `json:"warning,omitempty"`
	Error        string      `json:"error,omitempty"`
	Progress     jobProgress `json:"progress"`
	Logs         []string    `json:"logs,omitempty"`
	Result       any         `json:"result,omitempty"`
	CreatedAt    time.Time   `json:"createdAt"`
	StartedAt    *time.Time  `json:"startedAt,omitempty"`
	FinishedAt   *time.Time  `json:"finishedAt,omitempty"`
}

type jobState struct {
	ID           string             `json:"id"`
	RepositoryID string             `json:"repositoryId"`
	Action       string             `json:"action"`
	TaskID       string             `json:"taskId,omitempty"`
	TaskName     string             `json:"taskName,omitempty"`
	Trigger      string             `json:"trigger,omitempty"`
	Status       string             `json:"status"`
	Message      string             `json:"message,omitempty"`
	Warning      string             `json:"warning,omitempty"`
	Error        string             `json:"error,omitempty"`
	Progress     jobProgress        `json:"progress"`
	Logs         []string           `json:"logs,omitempty"`
	Result       any                `json:"result,omitempty"`
	CreatedAt    time.Time          `json:"createdAt"`
	StartedAt    *time.Time         `json:"startedAt,omitempty"`
	FinishedAt   *time.Time         `json:"finishedAt,omitempty"`
	Cancel       context.CancelFunc `json:"-"`
}

type persistedJobs struct {
	Schema int         `json:"schema"`
	Jobs   []*jobState `json:"jobs"`
}

type jobRun func(context.Context, string) (jobOutcome, error)
type jobFinish func(jobView)

type jobMeta struct {
	TaskID   string
	TaskName string
	Trigger  string
}

type jobManager struct {
	mu                      sync.RWMutex
	wg                      sync.WaitGroup
	path                    string
	jobs                    map[string]*jobState
	active                  map[string]string
	interruptedRepositories []string
}

func newJobManager(dataDir string) (*jobManager, error) {
	manager := &jobManager{
		path:                    filepath.Join(dataDir, "jobs.json"),
		jobs:                    map[string]*jobState{},
		active:                  map[string]string{},
		interruptedRepositories: []string{},
	}
	if err := manager.load(); err != nil {
		return nil, err
	}
	return manager, nil
}

func (m *jobManager) load() error {
	data, err := os.ReadFile(m.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read jobs.json: %w", err)
	}
	var persisted persistedJobs
	if err := json.Unmarshal(data, &persisted); err != nil {
		return fmt.Errorf("parse jobs.json: %w", err)
	}
	now := time.Now().UTC()
	changed := false
	interrupted := map[string]struct{}{}
	for _, job := range persisted.Jobs {
		if job == nil || job.ID == "" || validateID(job.ID) != nil {
			continue
		}
		if job.Status == jobQueued || job.Status == jobRunning {
			job.Status = jobFailed
			job.Error = "Application stopped before the job completed"
			job.FinishedAt = &now
			if validateID(job.RepositoryID) == nil {
				interrupted[job.RepositoryID] = struct{}{}
			}
			changed = true
		}
		m.jobs[job.ID] = job
	}
	for repositoryID := range interrupted {
		m.interruptedRepositories = append(m.interruptedRepositories, repositoryID)
	}
	sort.Strings(m.interruptedRepositories)
	if changed {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.persistLocked()
	}
	return nil
}

func (m *jobManager) interruptedRepositoryIDs() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]string(nil), m.interruptedRepositories...)
}

func (m *jobManager) start(repositoryID, action string, run jobRun, finish jobFinish) (jobView, error) {
	return m.startWithMeta(repositoryID, action, jobMeta{}, run, finish)
}

func (m *jobManager) startWithMeta(
	repositoryID,
	action string,
	meta jobMeta,
	run jobRun,
	finish jobFinish,
) (jobView, error) {
	if err := validateID(repositoryID); err != nil {
		return jobView{}, err
	}
	if strings.TrimSpace(action) == "" || len(action) > 64 {
		return jobView{}, errors.New("invalid job action")
	}
	id, err := randomID(10)
	if err != nil {
		return jobView{}, err
	}
	now := time.Now().UTC()
	job := &jobState{
		ID:           id,
		RepositoryID: repositoryID,
		Action:       action,
		TaskID:       strings.TrimSpace(meta.TaskID),
		TaskName:     safeJobText(meta.TaskName),
		Trigger:      strings.TrimSpace(meta.Trigger),
		Status:       jobQueued,
		Message:      "Job queued",
		CreatedAt:    now,
		Logs:         []string{},
	}

	m.mu.Lock()
	if existing := m.active[repositoryID]; existing != "" {
		m.mu.Unlock()
		return jobView{}, fmt.Errorf("repository already has a running job (%s)", existing)
	}
	ctx, cancel := context.WithCancel(context.Background())
	job.Cancel = cancel
	m.jobs[id] = job
	m.active[repositoryID] = id
	view := viewForJob(job)
	_ = m.persistLocked()
	m.wg.Add(1)
	m.mu.Unlock()

	go m.execute(ctx, job, run, finish)
	return view, nil
}

func (m *jobManager) execute(ctx context.Context, job *jobState, run jobRun, finish jobFinish) {
	defer m.wg.Done()
	started := time.Now().UTC()
	m.mu.Lock()
	job.Status = jobRunning
	job.Message = "Running"
	job.StartedAt = &started
	m.mu.Unlock()

	outcome, runErr := run(ctx, job.ID)

	finished := time.Now().UTC()
	m.mu.Lock()
	job.FinishedAt = &finished
	job.Result = outcome.Data
	job.Warning = strings.TrimSpace(outcome.Warning)
	if ctx.Err() != nil {
		job.Status = jobCancelled
		job.Message = "Job cancelled"
		job.Error = ""
	} else if runErr != nil {
		job.Status = jobFailed
		job.Message = "Job failed"
		job.Error = safeJobText(runErr.Error())
		if len(job.Logs) == 0 {
			job.Logs = append(
				job.Logs,
				"Job failed before restic produced command output: "+job.Error,
			)
		}
	} else {
		job.Status = jobSuccess
		if outcome.Partial {
			job.Status = jobPartial
		}
		job.Message = strings.TrimSpace(outcome.Message)
		if job.Message == "" {
			job.Message = "Operation completed"
		}
		if job.Warning != "" {
			job.Message += " (with warnings)"
		}
	}
	job.Cancel = nil
	delete(m.active, job.RepositoryID)
	view := viewForJob(job)
	_ = m.persistLocked()
	m.mu.Unlock()

	if finish != nil {
		finish(view)
	}
}

func (m *jobManager) updateProgress(id string, progress jobProgress) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job := m.jobs[id]
	if job == nil || job.Status != jobRunning {
		return
	}
	job.Progress = progress
}

func (m *jobManager) setMessage(id, message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job := m.jobs[id]
	if job == nil || job.Status != jobRunning {
		return
	}
	job.Message = safeJobText(message)
}

func (m *jobManager) addLog(id, line string) {
	line = safeJobText(line)
	if line == "" {
		return
	}
	if len(line) > 2000 {
		line = line[:2000] + "..."
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	job := m.jobs[id]
	if job == nil {
		return
	}
	job.Logs = append(job.Logs, line)
	if len(job.Logs) > 40 {
		job.Logs = append([]string(nil), job.Logs[len(job.Logs)-40:]...)
	}
}

func (m *jobManager) list() []jobView {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make([]jobView, 0, len(m.jobs))
	for _, job := range m.jobs {
		result = append(result, viewForJob(job))
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].CreatedAt.After(result[j].CreatedAt)
	})
	if len(result) > 100 {
		result = result[:100]
	}
	return result
}

func (m *jobManager) get(id string) (jobView, error) {
	if err := validateID(id); err != nil {
		return jobView{}, errors.New("job not found")
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	job := m.jobs[id]
	if job == nil {
		return jobView{}, errors.New("job not found")
	}
	return viewForJob(job), nil
}

func (m *jobManager) cancel(id string) (jobView, error) {
	if err := validateID(id); err != nil {
		return jobView{}, errors.New("job not found")
	}
	m.mu.Lock()
	job := m.jobs[id]
	if job == nil {
		m.mu.Unlock()
		return jobView{}, errors.New("job not found")
	}
	if job.Status != jobQueued && job.Status != jobRunning {
		view := viewForJob(job)
		m.mu.Unlock()
		return view, errors.New("job is no longer running")
	}
	cancel := job.Cancel
	job.Message = "Cancellation requested"
	view := viewForJob(job)
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return view, nil
}

func (m *jobManager) delete(id string) error {
	if err := validateID(id); err != nil {
		return errors.New("job not found")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	job := m.jobs[id]
	if job == nil {
		return errors.New("job not found")
	}
	if job.Status == jobQueued || job.Status == jobRunning {
		return errors.New("job is running and cannot be deleted")
	}
	delete(m.jobs, id)
	return m.persistLocked()
}

func (m *jobManager) clear() (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	deleted := 0
	for id, job := range m.jobs {
		if job.Status == jobQueued || job.Status == jobRunning {
			continue
		}
		delete(m.jobs, id)
		deleted++
	}
	if deleted == 0 {
		return 0, nil
	}
	return deleted, m.persistLocked()
}

func (m *jobManager) busy(repositoryID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.active[repositoryID] != ""
}

func (m *jobManager) busyTask(taskID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, jobID := range m.active {
		if job := m.jobs[jobID]; job != nil && job.TaskID == taskID {
			return true
		}
	}
	return false
}

func (m *jobManager) cancelAll() {
	m.mu.RLock()
	cancels := make([]context.CancelFunc, 0, len(m.active))
	for _, id := range m.active {
		if job := m.jobs[id]; job != nil && job.Cancel != nil {
			cancels = append(cancels, job.Cancel)
		}
	}
	m.mu.RUnlock()
	for _, cancel := range cancels {
		cancel()
	}
}

func (m *jobManager) shutdown(timeout time.Duration) {
	m.cancelAll()
	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

func (m *jobManager) persistLocked() error {
	jobs := make([]*jobState, 0, len(m.jobs))
	for _, job := range m.jobs {
		jobs = append(jobs, job)
	}
	sort.Slice(jobs, func(i, j int) bool {
		return jobs[i].CreatedAt.After(jobs[j].CreatedAt)
	})
	if len(jobs) > 100 {
		jobs = jobs[:100]
	}
	data, err := json.MarshalIndent(persistedJobs{Schema: 1, Jobs: jobs}, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicWrite(m.path, data, 0o600)
}

func viewForJob(job *jobState) jobView {
	logs := append([]string(nil), job.Logs...)
	return jobView{
		ID:           job.ID,
		RepositoryID: job.RepositoryID,
		Action:       job.Action,
		TaskID:       job.TaskID,
		TaskName:     job.TaskName,
		Trigger:      job.Trigger,
		Status:       job.Status,
		Message:      job.Message,
		Warning:      job.Warning,
		Error:        job.Error,
		Progress:     job.Progress,
		Logs:         logs,
		Result:       job.Result,
		CreatedAt:    job.CreatedAt,
		StartedAt:    job.StartedAt,
		FinishedAt:   job.FinishedAt,
	}
}

func safeJobText(value string) string {
	value = strings.TrimSpace(value)
	value = strings.Map(func(r rune) rune {
		switch {
		case r == '\x1b':
			return -1
		case r < 0x20 && r != '\t':
			return ' '
		default:
			return r
		}
	}, value)
	return strings.TrimSpace(value)
}
