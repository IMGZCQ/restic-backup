package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

const (
	healthCacheTTL        = 5 * time.Minute
	healthCheckTimeout    = 25 * time.Second
	maxHealthCheckWorkers = 4
	healthAuditInterval   = 5 * time.Minute
)

type healthCheckCache struct {
	View      repositoryHealthView
	CheckedAt time.Time
}

type repositoryHealthView struct {
	RepositoryID           string     `json:"repositoryId"`
	RepositoryName         string     `json:"repositoryName"`
	Status                 string     `json:"status"`
	Reachable              bool       `json:"reachable"`
	CheckedAt              *time.Time `json:"checkedAt,omitempty"`
	LastSuccessfulBackupAt *time.Time `json:"lastSuccessfulBackupAt,omitempty"`
	DaysSinceLastSuccess   *int       `json:"daysSinceLastSuccess,omitempty"`
	NextScheduledRunAt     *time.Time `json:"nextScheduledRunAt,omitempty"`
	Overdue                bool       `json:"overdue"`
	LastBackupStatus       string     `json:"lastBackupStatus,omitempty"`
	LastBackupError        string     `json:"lastBackupError,omitempty"`
	ConsecutiveFailures    int        `json:"consecutiveFailures,omitempty"`
	Error                  string     `json:"error,omitempty"`
}

func (s *service) repositoryHealthList(
	ctx context.Context,
	force bool,
	notify bool,
) []repositoryHealthView {
	repositories := s.store.listRepositories()
	results := make([]repositoryHealthView, len(repositories))
	if len(repositories) == 0 {
		return results
	}

	workers := maxHealthCheckWorkers
	if len(repositories) < workers {
		workers = len(repositories)
	}
	semaphore := make(chan struct{}, workers)
	var wait sync.WaitGroup
	for index := range repositories {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()

			health, err := s.repositoryHealth(
				ctx,
				repositories[index].ID,
				force,
				notify,
			)
			if err != nil {
				health = s.repositoryHealthFromRecord(repositories[index], s.clockNow())
				health.Status = "unknown"
				health.Error = safeJobText(err.Error())
			}
			results[index] = health
		}(index)
	}
	wait.Wait()
	return results
}

func (s *service) repositoryHealth(
	ctx context.Context,
	repositoryID string,
	force bool,
	notify bool,
) (repositoryHealthView, error) {
	repo, err := s.store.repository(repositoryID)
	if err != nil {
		return repositoryHealthView{}, err
	}

	now := s.clockNow()
	if !force {
		s.healthMu.RLock()
		cached, found := s.healthCache[repositoryID]
		s.healthMu.RUnlock()
		if found && now.Sub(cached.CheckedAt) < healthCacheTTL {
			return cached.View, nil
		}
	}

	health := s.repositoryHealthFromRecord(repo.repositoryRecord, now)
	if s.jobs.busy(repositoryID) {
		health.Status = "busy"
		health.Error = "Repository has an active job"
		return health, nil
	}

	checkCtx, cancel := context.WithTimeout(ctx, healthCheckTimeout)
	defer cancel()
	_, checkErr := s.restic.run(checkCtx, repo, nil, "cat", "config")
	checkedAt := s.clockNow().UTC()
	health.CheckedAt = &checkedAt
	if checkErr != nil {
		health.Status = "unreachable"
		health.Reachable = false
		health.Error = safeJobText(checkErr.Error())
		if notify {
			s.notifyRepositoryUnreachable(repo.repositoryRecord, health.Error)
		}
	} else {
		health.Status = "healthy"
		health.Reachable = true
		health.Error = ""
		s.store.clearNotificationState(repositoryID, "repository-unreachable")
	}

	s.healthMu.Lock()
	if s.healthCache == nil {
		s.healthCache = map[string]healthCheckCache{}
	}
	s.healthCache[repositoryID] = healthCheckCache{View: health, CheckedAt: checkedAt}
	s.healthMu.Unlock()
	return health, nil
}

func (s *service) runHealthAuditor(ctx context.Context) {
	s.auditRepositoryHealth(ctx, true, true)
	ticker := time.NewTicker(healthAuditInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.auditRepositoryHealth(ctx, true, true)
		}
	}
}

func (s *service) auditRepositoryHealth(ctx context.Context, force, notify bool) []repositoryHealthView {
	s.healthAuditMu.Lock()
	defer s.healthAuditMu.Unlock()
	if ctx.Err() != nil {
		return nil
	}
	repositories := s.repositoryHealthList(ctx, force, notify)
	if notify {
		s.notifyOverdueRepositories(s.clockNow())
	}
	return repositories
}

func (s *service) repositoryHealthFromRecord(
	record repositoryRecord,
	now time.Time,
) repositoryHealthView {
	health := repositoryHealthView{
		RepositoryID:        record.ID,
		RepositoryName:      record.Name,
		Status:              "unknown",
		LastBackupStatus:    record.LastBackupStatus,
		LastBackupError:     record.LastBackupError,
		ConsecutiveFailures: record.ConsecutiveBackupFailures,
	}
	if record.LastBackupAt != nil {
		lastSuccess := record.LastBackupAt.UTC()
		health.LastSuccessfulBackupAt = &lastSuccess
		days := int(now.UTC().Sub(lastSuccess).Hours() / 24)
		if days < 0 {
			days = 0
		}
		health.DaysSinceLastSuccess = &days
	}
	if next := s.store.nextScheduledRun(record.ID); next != nil {
		nextUTC := next.UTC()
		health.NextScheduledRunAt = &nextUTC
	}

	threshold := time.Duration(s.store.settings().OverdueThresholdHours) * time.Hour
	reference := record.CreatedAt.UTC()
	if record.LastBackupAt != nil {
		reference = record.LastBackupAt.UTC()
	}
	health.Overdue = threshold > 0 && now.UTC().Sub(reference) >= threshold
	return health
}

func (s *service) clockNow() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now().UTC()
}

func validateRestoreOverwrite(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return "if-changed", nil
	}
	switch value {
	case "if-changed", "always", "if-newer", "never":
		return value, nil
	default:
		return "", errors.New("restore conflict policy must be if-changed, always, if-newer, or never")
	}
}
