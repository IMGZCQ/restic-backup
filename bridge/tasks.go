package main

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	taskScheduleInterval = "interval"
	taskScheduleDaily    = "daily"
	taskScheduleWeekly   = "weekly"
	taskOwnershipPrefix  = "__mdesk_task:"
	internalTagPrefix    = "__mdesk_"
	relativeLayoutTag    = "__mdesk_layout:relative-v1"
)

type taskSchedule struct {
	Type       string `json:"type"`
	EveryHours int    `json:"everyHours,omitempty"`
	Time       string `json:"time,omitempty"`
	Weekdays   []int  `json:"weekdays,omitempty"`
}

type backupTaskRecord struct {
	ID                   string       `json:"id"`
	RepositoryID         string       `json:"repositoryId"`
	Name                 string       `json:"name"`
	Paths                []string     `json:"paths"`
	Tags                 []string     `json:"tags,omitempty"`
	Excludes             []string     `json:"excludes,omitempty"`
	MatchPatterns        []string     `json:"matchPatterns,omitempty"`
	MatchCaseInsensitive bool         `json:"matchCaseInsensitive,omitempty"`
	Host                 string       `json:"host,omitempty"`
	OneFileSystem        bool         `json:"oneFileSystem,omitempty"`
	ExcludeCaches        bool         `json:"excludeCaches,omitempty"`
	Schedule             taskSchedule `json:"schedule"`
	Enabled              bool         `json:"enabled"`
	SnapshotLimit        int          `json:"snapshotLimit"`
	LastRunAt            *time.Time   `json:"lastRunAt,omitempty"`
	LastStatus           string       `json:"lastStatus,omitempty"`
	LastError            string       `json:"lastError,omitempty"`
	NextRunAt            *time.Time   `json:"nextRunAt,omitempty"`
	CreatedAt            time.Time    `json:"createdAt"`
	UpdatedAt            time.Time    `json:"updatedAt"`
}

func cloneTask(record backupTaskRecord) backupTaskRecord {
	record.Paths = append([]string(nil), record.Paths...)
	record.Tags = append([]string(nil), record.Tags...)
	record.Excludes = append([]string(nil), record.Excludes...)
	record.MatchPatterns = append([]string(nil), record.MatchPatterns...)
	record.Schedule.Weekdays = append([]int(nil), record.Schedule.Weekdays...)
	return record
}

func (s *store) taskNameExistsLocked(repositoryID, name, excludeTaskID string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, task := range s.config.Tasks {
		if task.ID == excludeTaskID || task.RepositoryID != repositoryID {
			continue
		}
		if strings.ToLower(strings.TrimSpace(task.Name)) == name {
			return true
		}
	}
	return false
}

func (s *store) listTasks(repositoryID string) ([]backupTaskRecord, error) {
	if err := validateID(repositoryID); err != nil {
		return nil, err
	}
	if _, err := s.repository(repositoryID); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]backupTaskRecord, 0)
	for _, task := range s.config.Tasks {
		if task.RepositoryID == repositoryID {
			result = append(result, cloneTask(task))
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		return result[i].CreatedAt.After(result[j].CreatedAt)
	})
	return result, nil
}

func (s *store) task(repositoryID, taskID string) (backupTaskRecord, error) {
	if err := validateID(repositoryID); err != nil {
		return backupTaskRecord{}, err
	}
	if err := validateID(taskID); err != nil {
		return backupTaskRecord{}, errors.New("backup task not found")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, task := range s.config.Tasks {
		if task.ID == taskID && task.RepositoryID == repositoryID {
			return cloneTask(task), nil
		}
	}
	return backupTaskRecord{}, errors.New("backup task not found")
}

func (s *store) createTask(record backupTaskRecord) (backupTaskRecord, error) {
	if err := validateID(record.RepositoryID); err != nil {
		return backupTaskRecord{}, err
	}
	if _, err := s.repository(record.RepositoryID); err != nil {
		return backupTaskRecord{}, err
	}
	id, err := randomID(10)
	if err != nil {
		return backupTaskRecord{}, err
	}
	now := time.Now().UTC()
	record.ID = id
	record.CreatedAt = now
	record.UpdatedAt = now
	record.LastRunAt = nil
	record.LastStatus = ""
	record.LastError = ""
	record.NextRunAt = nextTaskRun(record.Schedule, record.Enabled, now)
	record = cloneTask(record)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.taskNameExistsLocked(record.RepositoryID, record.Name, "") {
		return backupTaskRecord{}, errors.New("backup task name already exists in this repository")
	}
	s.config.Tasks = append(s.config.Tasks, record)
	if err := s.saveConfigLocked(); err != nil {
		s.config.Tasks = s.config.Tasks[:len(s.config.Tasks)-1]
		return backupTaskRecord{}, err
	}
	return cloneTask(record), nil
}

func (s *store) updateTask(repositoryID, taskID string, record backupTaskRecord) (backupTaskRecord, error) {
	if err := validateID(repositoryID); err != nil {
		return backupTaskRecord{}, err
	}
	if err := validateID(taskID); err != nil {
		return backupTaskRecord{}, errors.New("backup task not found")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for index := range s.config.Tasks {
		current := &s.config.Tasks[index]
		if current.ID != taskID || current.RepositoryID != repositoryID {
			continue
		}
		if s.taskNameExistsLocked(repositoryID, record.Name, taskID) {
			return backupTaskRecord{}, errors.New("backup task name already exists in this repository")
		}
		previous := cloneTask(*current)
		record.ID = previous.ID
		record.RepositoryID = previous.RepositoryID
		record.CreatedAt = previous.CreatedAt
		record.UpdatedAt = time.Now().UTC()
		record.LastRunAt = previous.LastRunAt
		record.LastStatus = previous.LastStatus
		record.LastError = previous.LastError
		record.NextRunAt = nextTaskRun(record.Schedule, record.Enabled, record.UpdatedAt)
		record = cloneTask(record)
		*current = record
		if err := s.saveConfigLocked(); err != nil {
			*current = previous
			return backupTaskRecord{}, err
		}
		return cloneTask(record), nil
	}
	return backupTaskRecord{}, errors.New("backup task not found")
}

func (s *store) deleteTask(repositoryID, taskID string) error {
	if err := validateID(repositoryID); err != nil {
		return err
	}
	if err := validateID(taskID); err != nil {
		return errors.New("backup task not found")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for index, task := range s.config.Tasks {
		if task.ID != taskID || task.RepositoryID != repositoryID {
			continue
		}
		previous := s.config.Tasks
		s.config.Tasks = append([]backupTaskRecord(nil), s.config.Tasks[:index]...)
		s.config.Tasks = append(s.config.Tasks, previous[index+1:]...)
		if err := s.saveConfigLocked(); err != nil {
			s.config.Tasks = previous
			return err
		}
		return nil
	}
	return errors.New("backup task not found")
}

func (s *store) dueTasks(now time.Time) []backupTaskRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]backupTaskRecord, 0)
	for _, task := range s.config.Tasks {
		if task.Enabled && task.NextRunAt != nil && !task.NextRunAt.After(now) {
			result = append(result, cloneTask(task))
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].NextRunAt.Before(*result[j].NextRunAt)
	})
	return result
}

func (s *store) recordTaskRun(repositoryID, taskID string, finishedAt time.Time, status, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for index := range s.config.Tasks {
		task := &s.config.Tasks[index]
		if task.ID != taskID || task.RepositoryID != repositoryID {
			continue
		}
		timestamp := finishedAt.UTC()
		task.LastRunAt = &timestamp
		task.LastStatus = status
		task.LastError = safeJobText(message)
		task.UpdatedAt = timestamp
		task.NextRunAt = nextTaskRun(task.Schedule, task.Enabled, finishedAt)
		_ = s.saveConfigLocked()
		return
	}
}

func normalizeTaskSchedule(input taskSchedule) (taskSchedule, error) {
	switch strings.ToLower(strings.TrimSpace(input.Type)) {
	case taskScheduleInterval:
		if input.EveryHours < 1 || input.EveryHours > 24*366 {
			return taskSchedule{}, errors.New("interval schedule must be between 1 and 8784 hours")
		}
		return taskSchedule{Type: taskScheduleInterval, EveryHours: input.EveryHours}, nil
	case taskScheduleDaily:
		value, err := normalizeScheduleTime(input.Time)
		if err != nil {
			return taskSchedule{}, err
		}
		return taskSchedule{Type: taskScheduleDaily, Time: value}, nil
	case taskScheduleWeekly:
		value, err := normalizeScheduleTime(input.Time)
		if err != nil {
			return taskSchedule{}, err
		}
		if len(input.Weekdays) == 0 || len(input.Weekdays) > 7 {
			return taskSchedule{}, errors.New("weekly schedule requires between 1 and 7 weekdays")
		}
		seen := map[int]struct{}{}
		weekdays := make([]int, 0, len(input.Weekdays))
		for _, weekday := range input.Weekdays {
			if weekday < 0 || weekday > 6 {
				return taskSchedule{}, errors.New("weekdays must be between 0 and 6")
			}
			if _, exists := seen[weekday]; exists {
				continue
			}
			seen[weekday] = struct{}{}
			weekdays = append(weekdays, weekday)
		}
		sort.Ints(weekdays)
		return taskSchedule{Type: taskScheduleWeekly, Time: value, Weekdays: weekdays}, nil
	default:
		return taskSchedule{}, errors.New("schedule type must be interval, daily, or weekly")
	}
}

func normalizeScheduleTime(value string) (string, error) {
	value = strings.TrimSpace(value)
	parsed, err := time.Parse("15:04", value)
	if err != nil {
		return "", errors.New("schedule time must use HH:MM")
	}
	return parsed.Format("15:04"), nil
}

func nextTaskRun(schedule taskSchedule, enabled bool, after time.Time) *time.Time {
	if !enabled {
		return nil
	}
	localAfter := after.In(time.Local)
	var next time.Time
	switch schedule.Type {
	case taskScheduleInterval:
		if schedule.EveryHours < 1 {
			return nil
		}
		next = after.Add(time.Duration(schedule.EveryHours) * time.Hour)
	case taskScheduleDaily, taskScheduleWeekly:
		parsed, err := time.Parse("15:04", schedule.Time)
		if err != nil {
			return nil
		}
		if schedule.Type == taskScheduleDaily {
			for offset := 0; offset <= 1; offset++ {
				day := localAfter.AddDate(0, 0, offset)
				candidate := time.Date(
					day.Year(), day.Month(), day.Day(),
					parsed.Hour(), parsed.Minute(), 0, 0, localAfter.Location(),
				)
				if candidate.After(localAfter) {
					next = candidate
					break
				}
			}
		} else {
			allowed := map[time.Weekday]struct{}{}
			for _, weekday := range schedule.Weekdays {
				allowed[time.Weekday(weekday)] = struct{}{}
			}
			for offset := 0; offset <= 7; offset++ {
				day := localAfter.AddDate(0, 0, offset)
				if _, ok := allowed[day.Weekday()]; !ok {
					continue
				}
				candidate := time.Date(
					day.Year(), day.Month(), day.Day(),
					parsed.Hour(), parsed.Minute(), 0, 0, localAfter.Location(),
				)
				if candidate.After(localAfter) {
					next = candidate
					break
				}
			}
		}
	default:
		return nil
	}
	if next.IsZero() {
		return nil
	}
	utc := next.UTC()
	return &utc
}

func taskOwnershipTag(taskID string) string {
	return taskOwnershipPrefix + taskID
}

func isReservedTaskTag(value string) bool {
	return strings.HasPrefix(strings.TrimSpace(value), taskOwnershipPrefix)
}

func isInternalSnapshotTag(value string) bool {
	return strings.HasPrefix(strings.TrimSpace(value), internalTagPrefix)
}

func taskScheduleLabel(schedule taskSchedule) string {
	switch schedule.Type {
	case taskScheduleInterval:
		if schedule.EveryHours%24 == 0 {
			return fmt.Sprintf("Every %d day(s)", schedule.EveryHours/24)
		}
		return fmt.Sprintf("Every %d hour(s)", schedule.EveryHours)
	case taskScheduleDaily:
		return "Daily at " + schedule.Time
	case taskScheduleWeekly:
		values := make([]string, 0, len(schedule.Weekdays))
		for _, weekday := range schedule.Weekdays {
			values = append(values, strconv.Itoa(weekday))
		}
		return "Weekly at " + schedule.Time + " (" + strings.Join(values, ",") + ")"
	default:
		return "Not scheduled"
	}
}
