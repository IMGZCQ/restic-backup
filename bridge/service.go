package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultCommandTimeout = 2 * time.Minute
	connectionTestTimeout = 45 * time.Second
	maintenanceTimeout    = 12 * time.Hour
	startupUnlockTimeout  = 20 * time.Second
)

var snapshotIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8,64}$`)

type service struct {
	version       string
	resticPath    string
	resticVersion string
	dataDir       string
	platform      string
	runtimeMode   string
	store         *store
	jobs          *jobManager
	restic        *resticClient
	clock         func() time.Time
	httpClient    *http.Client
	healthMu      sync.RWMutex
	healthCache   map[string]healthCheckCache
	healthAuditMu sync.Mutex
}

type createRepositoryRequest struct {
	Name         string            `json:"name"`
	Location     string            `json:"location"`
	Password     string            `json:"password"`
	Passwordless bool              `json:"passwordless"`
	Env          map[string]string `json:"env"`
	SFTP         *sftpRecord       `json:"sftp"`
	SSHPassword  string            `json:"sshPassword"`
}

type updateRepositoryRequest struct {
	Name        string            `json:"name"`
	Location    string            `json:"location"`
	Env         map[string]string `json:"env"`
	SFTP        *sftpRecord       `json:"sftp"`
	SSHPassword string            `json:"sshPassword"`
}

type backupRequest struct {
	Paths         []string `json:"paths"`
	Tags          []string `json:"tags"`
	Excludes      []string `json:"excludes"`
	Host          string   `json:"host"`
	OneFileSystem bool     `json:"oneFileSystem"`
	ExcludeCaches bool     `json:"excludeCaches"`
}

type taskRequest struct {
	Name                 string       `json:"name"`
	Paths                []string     `json:"paths"`
	Tags                 []string     `json:"tags"`
	Excludes             []string     `json:"excludes"`
	MatchPatterns        []string     `json:"matchPatterns"`
	MatchCaseInsensitive bool         `json:"matchCaseInsensitive"`
	Host                 string       `json:"host"`
	OneFileSystem        bool         `json:"oneFileSystem"`
	ExcludeCaches        bool         `json:"excludeCaches"`
	Schedule             taskSchedule `json:"schedule"`
	Enabled              *bool        `json:"enabled"`
	SnapshotLimit        int          `json:"snapshotLimit"`
}

type restoreRequest struct {
	Snapshot  string   `json:"snapshot"`
	Target    string   `json:"target"`
	Include   []string `json:"include"`
	Exclude   []string `json:"exclude"`
	Verify    bool     `json:"verify"`
	Overwrite string   `json:"overwrite"`
}

type checkRequest struct {
	ReadDataPercent int `json:"readDataPercent"`
}

type forgetRequest struct {
	Mode   string `json:"mode"`
	Amount int    `json:"amount"`
	Prune  bool   `json:"prune"`
}

type settingsRequest struct {
	DefaultHost             *string                  `json:"defaultHost"`
	OverdueThresholdHours   *int                     `json:"overdueThresholdHours"`
	NotificationPreferences *notificationPreferences `json:"notificationPreferences"`
}

type createRepositoryResponse struct {
	Repository         repositoryView `json:"repository"`
	Job                *jobView       `json:"job,omitempty"`
	ExistingRepository bool           `json:"existingRepository,omitempty"`
}

type repositoryTestResponse struct {
	Status       string `json:"status"`
	Endpoint     string `json:"endpoint,omitempty"`
	Port         int    `json:"port,omitempty"`
	SFTPPath     string `json:"sftpPath,omitempty"`
	AuthMode     string `json:"authMode,omitempty"`
	Passwordless bool   `json:"passwordless,omitempty"`
}

type snapshotEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Type  string `json:"type"`
	Size  int64  `json:"size"`
	MTime string `json:"mtime,omitempty"`
}

func (s *service) recoverInterruptedRepositories(ctx context.Context) {
	for _, repositoryID := range s.jobs.interruptedRepositoryIDs() {
		repo, err := s.store.repository(repositoryID)
		if err != nil {
			log.Printf("skip stale-lock recovery for repository %s: %v", repositoryID, err)
			continue
		}
		attemptCtx, cancel := context.WithTimeout(ctx, startupUnlockTimeout)
		_, err = s.restic.run(attemptCtx, repo, nil, "unlock")
		cancel()
		if err != nil {
			log.Printf("safe stale-lock recovery failed for repository %s: %v", repositoryID, err)
			continue
		}
		log.Printf("safe stale-lock recovery completed for repository %s", repositoryID)
	}
}

func (s *service) systemView() map[string]any {
	repos := s.store.listRepositories()
	active := 0
	for _, job := range s.jobs.list() {
		if job.Status == jobQueued || job.Status == jobRunning {
			active++
		}
	}
	platform := strings.TrimSpace(s.platform)
	if platform == "" {
		platform = "MDesk MPK native"
	}
	runtimeMode := strings.TrimSpace(s.runtimeMode)
	if runtimeMode == "" {
		runtimeMode = "root"
	}
	return map[string]any{
		"name":            "Restic Backup",
		"version":         s.version,
		"resticVersion":   s.resticVersion,
		"defaultHost":     s.store.defaultHost(),
		"repositoryCount": len(repos),
		"activeJobs":      active,
		"platform":        platform,
		"runtimeMode":     runtimeMode,
	}
}

func (s *service) createRepository(request createRepositoryRequest) (createRepositoryResponse, error) {
	repo, err := s.store.createRepository(
		request.Name,
		request.Location,
		request.Password,
		request.Passwordless,
		request.Env,
		request.SFTP,
		request.SSHPassword,
	)
	if err != nil {
		return createRepositoryResponse{}, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), connectionTestTimeout)
	_, probeErr := s.restic.run(ctx, repo, nil, "cat", "config")
	cancel()
	if probeErr == nil {
		view, viewErr := s.store.publicRepository(repo.ID)
		if viewErr != nil {
			_ = s.store.deleteRepository(repo.ID)
			return createRepositoryResponse{}, viewErr
		}
		return createRepositoryResponse{
			Repository:         view,
			ExistingRepository: true,
		}, nil
	}
	if !isRepositoryMissingError(probeErr) {
		cleanupErr := s.store.deleteRepository(repo.ID)
		if isRepositoryPasswordError(probeErr) {
			return createRepositoryResponse{}, errors.New(
				"检测到已有 Restic 仓库，但仓库密码不正确，请重新输入仓库密码。",
			)
		}
		if cleanupErr != nil {
			return createRepositoryResponse{}, fmt.Errorf(
				"%w; remove temporary repository configuration: %v",
				probeErr,
				cleanupErr,
			)
		}
		return createRepositoryResponse{}, probeErr
	}

	job, err := s.startRepositoryJob(repo.ID, "init", func(ctx context.Context, jobID string) (jobOutcome, error) {
		return s.runSimpleJob(ctx, jobID, repo, "initialize repository", "init")
	})
	if err != nil {
		_ = s.store.deleteRepository(repo.ID)
		return createRepositoryResponse{}, err
	}
	view, _ := s.store.publicRepository(repo.ID)
	return createRepositoryResponse{Repository: view, Job: &job}, nil
}

func (s *service) updateRepository(id string, request updateRepositoryRequest) (repositoryView, error) {
	if s.jobs.busy(id) {
		return repositoryView{}, errors.New("repository already has a running job")
	}
	repo, err := s.store.updateRepository(
		id,
		request.Name,
		request.Location,
		request.Env,
		request.SFTP,
		request.SSHPassword,
	)
	if err != nil {
		return repositoryView{}, err
	}
	return viewForRecord(repo.repositoryRecord, repo.SSHPassword != ""), nil
}

func (s *service) testRepository(id string) (repositoryTestResponse, error) {
	repo, err := s.store.repository(id)
	if err != nil {
		return repositoryTestResponse{}, err
	}
	response := repositoryTestResponse{
		Status:       "ok",
		Passwordless: repo.Passwordless,
	}
	if repo.SFTP != nil {
		_, _, sftpPath := parseSFTPTarget(repo.Location)
		response.Endpoint = sftpEndpoint(repo)
		response.Port = effectiveSFTPPort(repo.SFTP)
		response.SFTPPath = sftpPath
		response.AuthMode = normalizeSFTPAuthMode(repo.SFTP.AuthMode, repo.SFTP.IdentityFile)
	}

	ctx, cancel := context.WithTimeout(context.Background(), connectionTestTimeout)
	defer cancel()
	if _, err := s.restic.run(ctx, repo, nil, "cat", "config"); err != nil {
		if isRepositoryMissingError(err) {
			response.Status = "uninitialized"
			return response, nil
		}
		return repositoryTestResponse{}, err
	}
	return response, nil
}

func (s *service) initializeRepository(id string) (jobView, error) {
	repo, err := s.store.repository(id)
	if err != nil {
		return jobView{}, err
	}
	return s.startRepositoryJob(id, "init", func(ctx context.Context, jobID string) (jobOutcome, error) {
		return s.runSimpleJob(ctx, jobID, repo, "initialize repository", "init")
	})
}

func (s *service) queueBackup(id string, request backupRequest) (jobView, error) {
	repo, err := s.store.repository(id)
	if err != nil {
		return jobView{}, err
	}
	paths, err := normalizeBackupPaths(request.Paths)
	if err != nil {
		return jobView{}, err
	}
	if err := verifyBackupPathsAccessible(paths); err != nil {
		return jobView{}, err
	}
	workingDir, backupPaths, err := prepareBackupInvocation(paths)
	if err != nil {
		return jobView{}, err
	}
	tags, err := normalizeTags(request.Tags)
	if err != nil {
		return jobView{}, err
	}
	excludes, err := normalizePatterns(request.Excludes, "exclude pattern")
	if err != nil {
		return jobView{}, err
	}
	host, err := validateOptionalText(request.Host, 255, "host")
	if err != nil {
		return jobView{}, err
	}
	if host == "" {
		host = s.store.defaultHost()
	}

	job, err := s.startRepositoryJob(id, "backup", func(ctx context.Context, jobID string) (jobOutcome, error) {
		args := []string{"backup", "--json"}
		if host != "" {
			args = append(args, "--host", host)
		}
		if request.OneFileSystem {
			args = append(args, "--one-file-system")
		}
		if request.ExcludeCaches {
			args = append(args, "--exclude-caches")
		}
		for _, tag := range tags {
			args = append(args, "--tag", tag)
		}
		args = append(args, "--tag", relativeLayoutTag)
		for _, pattern := range excludes {
			args = append(args, "--exclude", pattern)
		}
		args = append(args, "--")
		args = append(args, backupPaths...)

		summary := map[string]any(nil)
		run, err := s.restic.runInDir(ctx, workingDir, repo, func(stream, line string) {
			if progress, ok := parseResticProgress(line); ok {
				s.jobs.updateProgress(jobID, progress)
				return
			}
			if parsed, ok := parseBackupSummary(line); ok {
				summary = parsed
				s.jobs.updateProgress(jobID, jobProgress{PercentDone: 1})
				s.jobs.addLog(jobID, line)
				return
			}
			s.jobs.addLog(jobID, line)
		}, args...)
		if err != nil {
			return jobOutcome{}, err
		}
		s.jobs.updateProgress(jobID, jobProgress{PercentDone: 1})
		outcome := jobOutcome{Message: "Backup completed", Data: summary}
		if snapshotID, _ := summary["snapshot_id"].(string); snapshotID != "" {
			outcome.Message = "Backup completed, snapshot " + shortID(snapshotID)
		}
		if run.Partial {
			outcome.Partial = true
			outcome.Warning = "Some files could not be read. The partial backup was saved; review the job log."
		}
		return outcome, nil
	})
	if err != nil {
		return jobView{}, err
	}
	if err := s.store.saveLastBackupConfig(id, backupConfig{
		Paths:         paths,
		Tags:          tags,
		Excludes:      excludes,
		Host:          host,
		OneFileSystem: request.OneFileSystem,
		ExcludeCaches: request.ExcludeCaches,
	}); err != nil {
		log.Printf("save last backup configuration for repository %s: %v", id, err)
	}
	return job, nil
}

func (s *service) listTasks(repositoryID string) ([]backupTaskRecord, error) {
	return s.store.listTasks(repositoryID)
}

func (s *service) createTask(repositoryID string, request taskRequest) (backupTaskRecord, error) {
	record, err := s.normalizeTaskRequest(repositoryID, request, true)
	if err != nil {
		return backupTaskRecord{}, err
	}
	return s.store.createTask(record)
}

func (s *service) updateTask(repositoryID, taskID string, request taskRequest) (backupTaskRecord, error) {
	if s.jobs.busyTask(taskID) {
		return backupTaskRecord{}, errors.New("backup task is running and cannot be edited")
	}
	current, err := s.store.task(repositoryID, taskID)
	if err != nil {
		return backupTaskRecord{}, err
	}
	record, err := s.normalizeTaskRequest(repositoryID, request, current.Enabled)
	if err != nil {
		return backupTaskRecord{}, err
	}
	return s.store.updateTask(repositoryID, taskID, record)
}

func (s *service) normalizeTaskRequest(
	repositoryID string,
	request taskRequest,
	defaultEnabled bool,
) (backupTaskRecord, error) {
	name, err := validateOptionalText(request.Name, 80, "backup task name")
	if err != nil {
		return backupTaskRecord{}, err
	}
	if name == "" {
		return backupTaskRecord{}, errors.New("backup task name is required")
	}
	paths, err := normalizeBackupPaths(request.Paths)
	if err != nil {
		return backupTaskRecord{}, err
	}
	tags, err := normalizeTags(request.Tags)
	if err != nil {
		return backupTaskRecord{}, err
	}
	for _, tag := range tags {
		if isInternalSnapshotTag(tag) {
			return backupTaskRecord{}, errors.New("tags may not use the reserved __mdesk_ prefix")
		}
	}
	excludes, err := normalizePatterns(request.Excludes, "exclude pattern")
	if err != nil {
		return backupTaskRecord{}, err
	}
	matchPatterns, err := normalizeMatchPatterns(request.MatchPatterns)
	if err != nil {
		return backupTaskRecord{}, err
	}
	matchCaseInsensitive := request.MatchCaseInsensitive && len(matchPatterns) > 0
	host, err := validateOptionalText(request.Host, 255, "host")
	if err != nil {
		return backupTaskRecord{}, err
	}
	if host == "" {
		host = s.store.defaultHost()
	}
	schedule, err := normalizeTaskSchedule(request.Schedule)
	if err != nil {
		return backupTaskRecord{}, err
	}
	if request.SnapshotLimit < 0 || request.SnapshotLimit > 10000 {
		return backupTaskRecord{}, errors.New("snapshot limit must be between 0 and 10000")
	}
	enabled := defaultEnabled
	if request.Enabled != nil {
		enabled = *request.Enabled
	}
	return backupTaskRecord{
		RepositoryID:         repositoryID,
		Name:                 name,
		Paths:                paths,
		Tags:                 tags,
		Excludes:             excludes,
		MatchPatterns:        matchPatterns,
		MatchCaseInsensitive: matchCaseInsensitive,
		Host:                 host,
		OneFileSystem:        request.OneFileSystem,
		ExcludeCaches:        request.ExcludeCaches,
		Schedule:             schedule,
		Enabled:              enabled,
		SnapshotLimit:        request.SnapshotLimit,
	}, nil
}

func (s *service) deleteTask(repositoryID, taskID string) error {
	if s.jobs.busyTask(taskID) {
		return errors.New("backup task is running and cannot be deleted")
	}
	return s.store.deleteTask(repositoryID, taskID)
}

func (s *service) runTask(repositoryID, taskID string) (jobView, error) {
	task, err := s.store.task(repositoryID, taskID)
	if err != nil {
		return jobView{}, err
	}
	return s.queueTaskBackup(task, "manual")
}

func (s *service) queueTaskBackup(task backupTaskRecord, trigger string) (jobView, error) {
	repo, err := s.store.repository(task.RepositoryID)
	if err != nil {
		return jobView{}, err
	}
	if s.jobs.busyTask(task.ID) {
		return jobView{}, errors.New("backup task is already running")
	}
	if err := verifyBackupPathsAccessible(task.Paths); err != nil {
		return jobView{}, err
	}
	workingDir, backupPaths, err := prepareBackupInvocation(task.Paths)
	if err != nil {
		return jobView{}, err
	}
	tags := append([]string(nil), task.Tags...)
	tags = append(tags, taskOwnershipTag(task.ID))
	tags = append(tags, relativeLayoutTag)

	job, err := s.startTaskRepositoryJob(
		task,
		jobMeta{TaskID: task.ID, TaskName: task.Name, Trigger: trigger},
		func(ctx context.Context, jobID string) (jobOutcome, error) {
			backupWorkingDir := workingDir
			backupTargets := backupPaths
			var manifestPath string
			if len(task.MatchPatterns) > 0 {
				selection, selectionErr := selectMatchingBackupFiles(
					task.Paths,
					task.MatchPatterns,
					task.MatchCaseInsensitive,
					task.Excludes,
				)
				if selectionErr != nil {
					return jobOutcome{}, selectionErr
				}
				manifestPath, selectionErr = writeBackupFileManifest(
					s.dataDir,
					selection.RelativeFiles,
				)
				if selectionErr != nil {
					return jobOutcome{}, selectionErr
				}
				defer os.Remove(manifestPath)
				backupWorkingDir = selection.WorkingDir
				backupTargets = nil
				s.jobs.addLog(jobID, fmt.Sprintf(
					"backup filter matched %d file(s)",
					len(selection.RelativeFiles),
				))
			}

			args := []string{"backup", "--json"}
			if task.Host != "" {
				args = append(args, "--host", task.Host)
			}
			if task.OneFileSystem {
				args = append(args, "--one-file-system")
			}
			if task.ExcludeCaches {
				args = append(args, "--exclude-caches")
			}
			for _, tag := range tags {
				args = append(args, "--tag", tag)
			}
			args = append(args, backupExcludeArgs(task.Excludes)...)
			if manifestPath != "" {
				args = append(args, "--files-from-verbatim", manifestPath)
			} else {
				args = append(args, "--")
				args = append(args, backupTargets...)
			}

			summary := map[string]any(nil)
			run, err := s.restic.runInDir(ctx, backupWorkingDir, repo, func(stream, line string) {
				if progress, ok := parseResticProgress(line); ok {
					s.jobs.updateProgress(jobID, progress)
					return
				}
				if parsed, ok := parseBackupSummary(line); ok {
					summary = parsed
					s.jobs.updateProgress(jobID, jobProgress{PercentDone: 1})
					s.jobs.addLog(jobID, line)
					return
				}
				s.jobs.addLog(jobID, line)
			}, args...)
			if err != nil {
				return jobOutcome{}, err
			}
			s.jobs.updateProgress(jobID, jobProgress{PercentDone: 1})
			outcome := jobOutcome{Message: "Backup task completed", Data: summary}
			if snapshotID, _ := summary["snapshot_id"].(string); snapshotID != "" {
				outcome.Message = "Backup task completed, snapshot " + shortID(snapshotID)
			}
			if run.Partial {
				outcome.Partial = true
				outcome.Warning = "Some files could not be read. The partial backup was saved; review the job log."
			}
			if task.SnapshotLimit > 0 {
				if cleanupErr := s.enforceTaskSnapshotLimit(ctx, repo, task, jobID); cleanupErr != nil {
					cleanupWarning := "Snapshot limit cleanup failed: " + safeJobText(cleanupErr.Error())
					if outcome.Warning == "" {
						outcome.Warning = cleanupWarning
					} else {
						outcome.Warning += " " + cleanupWarning
					}
				}
			}
			return outcome, nil
		},
	)
	if err != nil {
		return jobView{}, err
	}
	s.notifyTaskStarted(task, job)
	return job, nil
}

func (s *service) enforceTaskSnapshotLimit(
	ctx context.Context,
	repo repository,
	task backupTaskRecord,
	jobID string,
) error {
	run, err := s.restic.run(
		ctx,
		repo,
		nil,
		"snapshots",
		"--json",
		"--tag",
		taskOwnershipTag(task.ID),
	)
	if err != nil {
		return err
	}
	var snapshots []map[string]any
	jsonValue := strings.Join(run.Stdout, "\n")
	if strings.TrimSpace(jsonValue) == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(jsonValue), &snapshots); err != nil {
		return fmt.Errorf("parse task snapshots output: %w", err)
	}
	if len(snapshots) <= task.SnapshotLimit {
		return nil
	}
	sort.Slice(snapshots, func(i, j int) bool {
		leftTime := stringValue(snapshots[i]["time"])
		rightTime := stringValue(snapshots[j]["time"])
		if leftTime == rightTime {
			return snapshotIDValue(snapshots[i]) < snapshotIDValue(snapshots[j])
		}
		return leftTime < rightTime
	})
	excess := len(snapshots) - task.SnapshotLimit
	args := []string{"forget"}
	for _, snapshot := range snapshots[:excess] {
		snapshotID := snapshotIDValue(snapshot)
		if err := validateSnapshotID(snapshotID); err != nil {
			return fmt.Errorf("task snapshot has invalid ID %q", snapshotID)
		}
		args = append(args, snapshotID)
	}
	s.jobs.addLog(jobID, fmt.Sprintf(
		"snapshot limit %d reached; forgetting %d oldest task snapshot(s)",
		task.SnapshotLimit,
		excess,
	))
	_, err = s.restic.run(ctx, repo, func(_, line string) {
		s.jobs.addLog(jobID, line)
	}, args...)
	return err
}

func (s *service) snapshots(ctx context.Context, id string) ([]map[string]any, error) {
	repo, err := s.store.repository(id)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, defaultCommandTimeout)
	defer cancel()
	run, err := s.restic.run(ctx, repo, nil, "snapshots", "--json")
	if err != nil {
		return nil, err
	}
	var snapshots []map[string]any
	jsonValue := strings.Join(run.Stdout, "\n")
	if strings.TrimSpace(jsonValue) == "" {
		return []map[string]any{}, nil
	}
	if err := json.Unmarshal([]byte(jsonValue), &snapshots); err != nil {
		return nil, fmt.Errorf("parse restic snapshots output: %w", err)
	}
	sort.Slice(snapshots, func(i, j int) bool {
		return stringValue(snapshots[i]["time"]) > stringValue(snapshots[j]["time"])
	})
	for _, snapshot := range snapshots {
		rawTags, _ := snapshot["tags"].([]any)
		visibleTags := make([]any, 0, len(rawTags))
		for _, rawTag := range rawTags {
			tag := stringValue(rawTag)
			if !isInternalSnapshotTag(tag) {
				visibleTags = append(visibleTags, tag)
			}
		}
		snapshot["tags"] = visibleTags
	}
	return snapshots, nil
}

func (s *service) snapshotDetail(ctx context.Context, repositoryID, snapshotID string) (map[string]any, error) {
	if err := validateSnapshotID(snapshotID); err != nil {
		return nil, err
	}
	repo, err := s.store.repository(repositoryID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, defaultCommandTimeout)
	defer cancel()
	run, err := s.restic.run(ctx, repo, nil, "snapshots", snapshotID, "--json")
	if err != nil {
		return nil, err
	}
	snapshot, err := snapshotMetadataFromJSON(run.Stdout)
	if err != nil {
		return nil, err
	}
	return publicSnapshotMetadata(snapshot), nil
}

func (s *service) snapshotEntries(
	ctx context.Context,
	repositoryID,
	snapshotID,
	requestedPath string,
	offset,
	limit int,
) (map[string]any, error) {
	if err := validateSnapshotID(snapshotID); err != nil {
		return nil, err
	}
	requestedPath, err := normalizeSnapshotPath(requestedPath)
	if err != nil {
		return nil, err
	}
	if offset < 0 {
		return nil, errors.New("snapshot entry offset must not be negative")
	}
	limit, err = boundedLimit(limit, 500, 1000)
	if err != nil {
		return nil, err
	}
	repo, err := s.store.repository(repositoryID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, defaultCommandTimeout)
	defer cancel()

	entries := make([]snapshotEntry, 0)
	_, err = s.restic.runLines(ctx, "", repo, func(line string) error {
		var item map[string]any
		if err := json.Unmarshal([]byte(line), &item); err != nil {
			return fmt.Errorf("parse restic ls output: %w", err)
		}
		if stringValue(item["message_type"]) != "node" {
			return nil
		}
		itemPath := snapshotNodePath(item)
		if itemPath == "" || itemPath == requestedPath {
			return nil
		}
		if pathpkg.Dir(itemPath) != requestedPath {
			return nil
		}
		entry := snapshotEntryFromNode(item)
		if entry.Path == "" {
			return nil
		}
		entries = append(entries, entry)
		return nil
	}, "ls", "--json", snapshotID, requestedPath)
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool {
		leftDir := entries[i].Type == "dir"
		rightDir := entries[j].Type == "dir"
		if leftDir != rightDir {
			return leftDir
		}
		left := strings.ToLower(entries[i].Name)
		right := strings.ToLower(entries[j].Name)
		if left == right {
			return entries[i].Name < entries[j].Name
		}
		return left < right
	})

	start := offset
	if start > len(entries) {
		start = len(entries)
	}
	end := start + limit
	if end > len(entries) {
		end = len(entries)
	}
	parent := pathpkg.Dir(requestedPath)
	if requestedPath == "/" {
		parent = ""
	}
	return map[string]any{
		"path":    requestedPath,
		"parent":  parent,
		"entries": entries[start:end],
		"offset":  offset,
		"limit":   limit,
		"hasMore": end < len(entries),
	}, nil
}

func (s *service) snapshotSearch(
	ctx context.Context,
	repositoryID,
	snapshotID,
	query string,
	limit int,
) (map[string]any, error) {
	if err := validateSnapshotID(snapshotID); err != nil {
		return nil, err
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("snapshot search query is required")
	}
	if len(query) > 256 || strings.ContainsAny(query, "\x00\r\n") {
		return nil, errors.New("snapshot search query is invalid")
	}
	var err error
	limit, err = boundedLimit(limit, 200, 500)
	if err != nil {
		return nil, err
	}
	repo, err := s.store.repository(repositoryID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()

	needle := strings.ToLower(query)
	entries := make([]snapshotEntry, 0, limit)
	scanned := 0
	truncated := false
	_, err = s.restic.runLines(ctx, "", repo, func(line string) error {
		var item map[string]any
		if err := json.Unmarshal([]byte(line), &item); err != nil {
			return fmt.Errorf("parse restic ls output: %w", err)
		}
		if stringValue(item["message_type"]) != "node" {
			return nil
		}
		itemPath := snapshotNodePath(item)
		if itemPath == "" {
			return nil
		}
		scanned++
		if !strings.Contains(strings.ToLower(itemPath), needle) {
			return nil
		}
		if len(entries) >= limit {
			truncated = true
			return errStopResticOutput
		}
		entries = append(entries, snapshotEntryFromNode(item))
		return nil
	}, "ls", "--json", snapshotID)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"query":     query,
		"entries":   entries,
		"scanned":   scanned,
		"truncated": truncated,
	}, nil
}

func (s *service) snapshotDownload(
	ctx context.Context,
	repositoryID,
	snapshotID,
	requestedPath string,
	dst io.Writer,
) error {
	if err := validateSnapshotID(snapshotID); err != nil {
		return err
	}
	requestedPath, err := normalizeSnapshotPath(requestedPath)
	if err != nil {
		return err
	}
	if requestedPath == "/" {
		return errors.New("snapshot download path must identify a file")
	}
	repo, err := s.store.repository(repositoryID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, maintenanceTimeout)
	defer cancel()
	_, err = s.restic.stream(ctx, repo, dst, "dump", snapshotID, requestedPath)
	return err
}

func (s *service) deleteSnapshot(repositoryID, snapshotID string) (jobView, error) {
	if err := validateSnapshotID(snapshotID); err != nil {
		return jobView{}, err
	}
	repo, err := s.store.repository(repositoryID)
	if err != nil {
		return jobView{}, err
	}
	return s.startRepositoryJob(
		repositoryID,
		"forget",
		func(ctx context.Context, jobID string) (jobOutcome, error) {
			s.jobs.setMessage(jobID, "Deleting snapshot "+shortID(snapshotID)+"...")
			run, err := s.restic.run(ctx, repo, func(_, line string) {
				s.jobs.addLog(jobID, line)
			}, "forget", snapshotID)
			if err != nil {
				return jobOutcome{}, err
			}
			outcome := jobOutcome{
				Message: "Snapshot " + shortID(snapshotID) + " deleted",
				Data: map[string]any{
					"snapshot":       snapshotID,
					"spaceReclaimed": false,
				},
			}
			if run.Partial {
				outcome.Partial = true
				outcome.Warning = "The snapshot may not have been fully removed. Review the job log."
			}
			return outcome, nil
		},
	)
}

func publicSnapshotMetadata(snapshot map[string]any) map[string]any {
	result := make(map[string]any, len(snapshot))
	for key, value := range snapshot {
		result[key] = value
	}
	rawTags, _ := result["tags"].([]any)
	visibleTags := make([]any, 0, len(rawTags))
	for _, rawTag := range rawTags {
		tag := stringValue(rawTag)
		if !isInternalSnapshotTag(tag) {
			visibleTags = append(visibleTags, tag)
		}
	}
	result["tags"] = visibleTags
	return result
}

func normalizeSnapshotPath(value string) (string, error) {
	if value == "" {
		return "/", nil
	}
	if strings.ContainsAny(value, "\x00\r\n") {
		return "", errors.New("snapshot path is invalid")
	}
	if !strings.HasPrefix(value, "/") {
		return "", errors.New("snapshot path must be absolute")
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == ".." {
			return "", errors.New("snapshot path may not contain parent segments")
		}
	}
	cleaned := pathpkg.Clean(value)
	if cleaned == "." {
		cleaned = "/"
	}
	return cleaned, nil
}

func snapshotNodePath(item map[string]any) string {
	if value := strings.TrimSpace(stringValue(item["path"])); value != "" && value != "<nil>" {
		return value
	}
	name := strings.TrimSpace(stringValue(item["name"]))
	if name == "" || name == "<nil>" {
		return ""
	}
	return name
}

func snapshotEntryFromNode(item map[string]any) snapshotEntry {
	itemPath := snapshotNodePath(item)
	entry := snapshotEntry{
		Name:  strings.TrimSpace(stringValue(item["name"])),
		Path:  itemPath,
		Type:  strings.TrimSpace(stringValue(item["type"])),
		Size:  snapshotNodeSize(item["size"]),
		MTime: strings.TrimSpace(stringValue(item["mtime"])),
	}
	if entry.Name == "" || entry.Name == "<nil>" {
		entry.Name = pathpkg.Base(itemPath)
	}
	if entry.Type == "" || entry.Type == "<nil>" {
		entry.Type = strings.TrimSpace(stringValue(item["node_type"]))
	}
	if entry.Type == "directory" {
		entry.Type = "dir"
	}
	if entry.Type == "dir" {
		entry.Size = 0
	}
	return entry
}

func snapshotNodeSize(value any) int64 {
	switch number := value.(type) {
	case float64:
		if number < 0 {
			return 0
		}
		return int64(number)
	case int64:
		if number < 0 {
			return 0
		}
		return number
	case int:
		if number < 0 {
			return 0
		}
		return int64(number)
	case json.Number:
		parsed, err := strconv.ParseInt(number.String(), 10, 64)
		if err == nil && parsed >= 0 {
			return parsed
		}
	}
	return 0
}

func boundedLimit(value, defaultValue, maximum int) (int, error) {
	if value == 0 {
		return defaultValue, nil
	}
	if value < 0 {
		return 0, errors.New("limit must not be negative")
	}
	if value > maximum {
		return maximum, nil
	}
	return value, nil
}

func (s *service) stats(id string) (map[string]any, error) {
	repo, err := s.store.repository(id)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), defaultCommandTimeout)
	defer cancel()
	run, err := s.restic.run(ctx, repo, nil, "stats", "--json")
	if err != nil {
		return nil, err
	}
	jsonValue := strings.Join(run.Stdout, "\n")
	if strings.TrimSpace(jsonValue) == "" {
		return map[string]any{}, nil
	}
	var stats map[string]any
	if err := json.Unmarshal([]byte(jsonValue), &stats); err != nil {
		return nil, fmt.Errorf("parse restic stats output: %w", err)
	}
	return stats, nil
}

func (s *service) queueRestore(id string, request restoreRequest) (jobView, error) {
	repo, err := s.store.repository(id)
	if err != nil {
		return jobView{}, err
	}
	snapshot := strings.TrimSpace(request.Snapshot)
	if snapshot == "" || len(snapshot) > 128 || strings.ContainsAny(snapshot, "\x00\r\n") {
		return jobView{}, errors.New("snapshot is required")
	}
	target, err := validateRestoreTarget(request.Target)
	if err != nil {
		return jobView{}, err
	}
	includes, err := normalizePatterns(request.Include, "include path")
	if err != nil {
		return jobView{}, err
	}
	excludes, err := normalizePatterns(request.Exclude, "exclude pattern")
	if err != nil {
		return jobView{}, err
	}
	if len(includes) > 0 && len(excludes) > 0 {
		return jobView{}, errors.New("restore include and exclude patterns are mutually exclusive")
	}
	overwrite, err := validateRestoreOverwrite(request.Overwrite)
	if err != nil {
		return jobView{}, err
	}

	return s.startRepositoryJob(id, "restore", func(ctx context.Context, jobID string) (jobOutcome, error) {
		snapshotInfo, infoErr := s.restic.run(ctx, repo, nil, "snapshots", snapshot, "--json")
		if infoErr != nil {
			return jobOutcome{}, infoErr
		}
		snapshotMeta, err := snapshotMetadataFromJSON(snapshotInfo.Stdout)
		if err != nil {
			return jobOutcome{}, err
		}
		restorePaths, err := snapshotPaths(snapshotMeta)
		if err != nil {
			return jobOutcome{}, err
		}

		effectiveTarget := target
		effectiveIncludes := append([]string(nil), includes...)
		effectiveExcludes := append([]string(nil), excludes...)
		if snapshotHasTag(snapshotMeta, relativeLayoutTag) {
			base, baseErr := commonSnapshotBase(restorePaths)
			if baseErr != nil {
				return jobOutcome{}, baseErr
			}
			effectiveTarget = relativeRestoreTarget(effectiveTarget, restorePaths)
			if err := ensureRestoreDirectory(effectiveTarget); err != nil {
				return jobOutcome{}, err
			}
			for index, include := range effectiveIncludes {
				effectiveIncludes[index], err = relativeSnapshotRestorePattern(
					base,
					include,
					"include path",
				)
				if err != nil {
					return jobOutcome{}, err
				}
			}
			for index, exclude := range effectiveExcludes {
				if filepath.IsAbs(exclude) {
					effectiveExcludes[index], err = relativeRestorePattern(
						base,
						exclude,
						"exclude pattern",
					)
					if err != nil {
						return jobOutcome{}, err
					}
				}
			}
			if err := ensureRelativeRestoreParents(effectiveTarget, effectiveIncludes); err != nil {
				return jobOutcome{}, err
			}
		} else {
			restoreRoots := includes
			if len(restoreRoots) == 0 {
				restoreRoots = restorePaths
			}
			if err := ensureRestoreParentDirectories(target, restoreRoots); err != nil {
				return jobOutcome{}, err
			}
		}

		args := []string{"restore", snapshot, "--json", "--target", effectiveTarget}
		args = append(args, "--overwrite", overwrite)
		for _, path := range effectiveIncludes {
			args = append(args, "--include", path)
		}
		for _, pattern := range effectiveExcludes {
			args = append(args, "--exclude", pattern)
		}
		if request.Verify {
			args = append(args, "--verify")
		}
		summary := map[string]any(nil)
		failedItems := 0
		run, err := s.restic.run(ctx, repo, func(stream, line string) {
			if progress, ok := parseResticProgress(line); ok {
				s.jobs.updateProgress(jobID, progress)
				return
			}
			if parsed, ok := parseRestoreSummary(line); ok {
				summary = parsed
				s.jobs.updateProgress(jobID, jobProgress{PercentDone: 1})
				s.jobs.addLog(jobID, line)
				return
			}
			if isResticErrorLine(line) {
				failedItems++
			}
			s.jobs.addLog(jobID, line)
		}, args...)
		result := buildRestoreResult(
			target,
			effectiveTarget,
			overwrite,
			request.Verify,
			len(effectiveIncludes),
			summary,
			failedItems,
			err,
		)
		if err != nil {
			return jobOutcome{Data: result}, err
		}
		s.jobs.updateProgress(jobID, jobProgress{PercentDone: 1})
		outcome := jobOutcome{
			Message: "Restore completed",
			Data:    result,
		}
		if run.Partial {
			outcome.Partial = true
			outcome.Warning = "Some files were not restored. Review the job log."
		}
		return outcome, nil
	})
}

func (s *service) queueCheck(id string, request checkRequest) (jobView, error) {
	repo, err := s.store.repository(id)
	if err != nil {
		return jobView{}, err
	}
	if request.ReadDataPercent < 0 || request.ReadDataPercent > 100 {
		return jobView{}, errors.New("readDataPercent must be between 0 and 100")
	}
	return s.startRepositoryJob(id, "check", func(ctx context.Context, jobID string) (jobOutcome, error) {
		args := []string{"check"}
		if request.ReadDataPercent > 0 {
			args = append(args, fmt.Sprintf("--read-data-subset=%d%%", request.ReadDataPercent))
		}
		run, err := s.restic.run(ctx, repo, func(stream, line string) {
			s.jobs.addLog(jobID, line)
		}, args...)
		if err != nil {
			return jobOutcome{}, err
		}
		outcome := jobOutcome{Message: "Repository integrity check completed"}
		if run.Partial {
			outcome.Partial = true
			outcome.Warning = "The check reported a partial result. Review the job log."
		}
		return outcome, nil
	})
}

func (s *service) queueForget(id string, request forgetRequest) (jobView, error) {
	repo, err := s.store.repository(id)
	if err != nil {
		return jobView{}, err
	}
	if request.Amount < 1 || request.Amount > 10000 {
		return jobView{}, errors.New("cleanup amount must be between 1 and 10000")
	}
	switch request.Mode {
	case "last", "days", "weeks", "months", "years":
	default:
		return jobView{}, errors.New("unsupported snapshot cleanup mode")
	}
	return s.startRepositoryJob(id, "forget", func(ctx context.Context, jobID string) (jobOutcome, error) {
		s.jobs.setMessage(jobID, "Reading snapshots for cleanup...")
		listRun, err := s.restic.run(ctx, repo, func(_, line string) {
			s.jobs.addLog(jobID, line)
		}, "snapshots", "--json")
		if err != nil {
			return jobOutcome{}, err
		}
		snapshots, err := parseCleanupSnapshots(listRun.Stdout)
		if err != nil {
			return jobOutcome{}, err
		}
		candidates, err := selectCleanupSnapshots(snapshots, request.Mode, request.Amount, time.Now())
		if err != nil {
			return jobOutcome{}, err
		}
		rule := cleanupRuleLabel(request.Mode, request.Amount)
		s.jobs.addLog(jobID, fmt.Sprintf("%s；匹配到 %d 个快照", rule, len(candidates)))

		for start := 0; start < len(candidates); start += cleanupBatchSize {
			end := start + cleanupBatchSize
			if end > len(candidates) {
				end = len(candidates)
			}
			args := []string{"forget"}
			for _, snapshot := range candidates[start:end] {
				args = append(args, snapshot.ID)
			}
			_, err = s.restic.run(ctx, repo, func(stream, line string) {
				if progress, ok := parseResticProgress(line); ok {
					s.jobs.updateProgress(jobID, progress)
					return
				}
				s.jobs.addLog(jobID, line)
			}, args...)
			if err != nil {
				return jobOutcome{}, err
			}
		}

		partial := listRun.Partial
		if request.Prune {
			s.jobs.setMessage(jobID, "Reclaiming repository space...")
			pruneRun, pruneErr := s.restic.run(ctx, repo, func(stream, line string) {
				if progress, ok := parseResticProgress(line); ok {
					s.jobs.updateProgress(jobID, progress)
					return
				}
				s.jobs.addLog(jobID, line)
			}, "prune")
			if pruneErr != nil {
				return jobOutcome{}, pruneErr
			}
			partial = partial || pruneRun.Partial
		}

		message := fmt.Sprintf("Snapshot cleanup removed %d snapshot(s)", len(candidates))
		if len(candidates) == 0 {
			message = "No old snapshots matched the cleanup rule"
		}
		outcome := jobOutcome{Message: message}
		if partial {
			outcome.Partial = true
			outcome.Warning = "Some snapshots could not be removed. Review the job log."
		}
		return outcome, nil
	})
}

const cleanupBatchSize = 200

type cleanupSnapshot struct {
	ID   string
	Time time.Time
}

func parseCleanupSnapshots(lines []string) ([]cleanupSnapshot, error) {
	jsonValue := strings.TrimSpace(strings.Join(lines, "\n"))
	if jsonValue == "" {
		return []cleanupSnapshot{}, nil
	}
	var rawSnapshots []struct {
		ID      string `json:"id"`
		ShortID string `json:"short_id"`
		Time    string `json:"time"`
	}
	if err := json.Unmarshal([]byte(jsonValue), &rawSnapshots); err != nil {
		return nil, fmt.Errorf("parse restic snapshots output: %w", err)
	}
	snapshots := make([]cleanupSnapshot, 0, len(rawSnapshots))
	for _, raw := range rawSnapshots {
		snapshotID := strings.TrimSpace(raw.ID)
		if snapshotID == "" {
			snapshotID = strings.TrimSpace(raw.ShortID)
		}
		if err := validateSnapshotID(snapshotID); err != nil {
			return nil, fmt.Errorf("snapshot has invalid ID %q", snapshotID)
		}
		snapshotTime, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(raw.Time))
		if err != nil {
			return nil, fmt.Errorf("snapshot %s has invalid time %q", shortID(snapshotID), raw.Time)
		}
		snapshots = append(snapshots, cleanupSnapshot{ID: snapshotID, Time: snapshotTime})
	}
	return snapshots, nil
}

func selectCleanupSnapshots(
	snapshots []cleanupSnapshot,
	mode string,
	amount int,
	now time.Time,
) ([]cleanupSnapshot, error) {
	if amount < 1 || amount > 10000 {
		return nil, errors.New("cleanup amount must be between 1 and 10000")
	}
	sorted := append([]cleanupSnapshot(nil), snapshots...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Time.Equal(sorted[j].Time) {
			return sorted[i].ID < sorted[j].ID
		}
		return sorted[i].Time.After(sorted[j].Time)
	})
	if mode == "last" {
		if amount >= len(sorted) {
			return []cleanupSnapshot{}, nil
		}
		return append([]cleanupSnapshot(nil), sorted[amount:]...), nil
	}

	now = now.UTC()
	var cutoff time.Time
	switch mode {
	case "days":
		cutoff = now.AddDate(0, 0, -amount)
	case "weeks":
		cutoff = now.AddDate(0, 0, -amount*7)
	case "months":
		cutoff = now.AddDate(0, -amount, 0)
	case "years":
		cutoff = now.AddDate(-amount, 0, 0)
	default:
		return nil, errors.New("unsupported snapshot cleanup mode")
	}

	selected := make([]cleanupSnapshot, 0, len(sorted))
	for _, snapshot := range sorted {
		if snapshot.Time.Before(cutoff) {
			selected = append(selected, snapshot)
		}
	}
	return selected, nil
}

func cleanupRuleLabel(mode string, amount int) string {
	switch mode {
	case "last":
		return fmt.Sprintf("保留最新 %d 份快照，清理其余旧快照", amount)
	case "days":
		return fmt.Sprintf("清理超过 %d 天的旧快照", amount)
	case "weeks":
		return fmt.Sprintf("清理超过 %d 星期的旧快照", amount)
	case "months":
		return fmt.Sprintf("清理超过 %d 个月的旧快照", amount)
	case "years":
		return fmt.Sprintf("清理超过 %d 年的旧快照", amount)
	default:
		return "未知的旧快照清理规则"
	}
}

func (s *service) queuePrune(id string) (jobView, error) {
	repo, err := s.store.repository(id)
	if err != nil {
		return jobView{}, err
	}
	return s.startRepositoryJob(id, "prune", func(ctx context.Context, jobID string) (jobOutcome, error) {
		run, err := s.restic.run(ctx, repo, func(stream, line string) {
			if progress, ok := parseResticProgress(line); ok {
				s.jobs.updateProgress(jobID, progress)
				return
			}
			s.jobs.addLog(jobID, line)
		}, "prune")
		if err != nil {
			return jobOutcome{}, err
		}
		outcome := jobOutcome{Message: "Repository prune completed"}
		if run.Partial {
			outcome.Partial = true
			outcome.Warning = "Some unused data could not be removed. Review the job log."
		}
		return outcome, nil
	})
}

func (s *service) deleteRepository(id string) error {
	if s.jobs.busy(id) {
		return errors.New("repository has a running job and cannot be deleted")
	}
	return s.store.deleteRepository(id)
}

func (s *service) startRepositoryJob(id, action string, run jobRun) (jobView, error) {
	return s.jobs.start(id, action, func(ctx context.Context, jobID string) (jobOutcome, error) {
		jobCtx, cancel := context.WithTimeout(ctx, timeoutForAction(action))
		defer cancel()
		return run(jobCtx, jobID)
	}, func(view jobView) {
		finishedAt := time.Now().UTC()
		if view.FinishedAt != nil {
			finishedAt = *view.FinishedAt
		}
		message := view.Warning
		if view.Error != "" {
			message = view.Error
		}
		record := s.store.recordJobResult(
			view.RepositoryID,
			finishedAt,
			view.Action,
			view.Status,
			message,
			view.Action == "backup",
		)
		if view.Action == "backup" {
			s.notifyBackupResult(view, record)
		}
	})
}

func (s *service) startTaskRepositoryJob(
	task backupTaskRecord,
	meta jobMeta,
	run jobRun,
) (jobView, error) {
	return s.jobs.startWithMeta(
		task.RepositoryID,
		"backup",
		meta,
		func(ctx context.Context, jobID string) (jobOutcome, error) {
			jobCtx, cancel := context.WithTimeout(ctx, timeoutForAction("backup"))
			defer cancel()
			return run(jobCtx, jobID)
		},
		func(view jobView) {
			finishedAt := time.Now().UTC()
			if view.FinishedAt != nil {
				finishedAt = *view.FinishedAt
			}
			message := view.Warning
			if view.Error != "" {
				message = view.Error
			}
			record := s.store.recordJobResult(
				view.RepositoryID,
				finishedAt,
				view.Action,
				view.Status,
				message,
				true,
			)
			s.notifyBackupResult(view, record)
			s.store.recordTaskRun(
				view.RepositoryID,
				view.TaskID,
				finishedAt,
				view.Status,
				message,
			)
			s.notifyTaskSucceeded(view)
		},
	)
}

func (s *service) runSimpleJob(ctx context.Context, jobID string, repo repository, label, command string) (jobOutcome, error) {
	s.jobs.setMessage(jobID, label+"...")
	run, err := s.restic.run(ctx, repo, func(stream, line string) {
		s.jobs.addLog(jobID, line)
	}, command)
	if err != nil {
		return jobOutcome{}, err
	}
	outcome := jobOutcome{Message: "Operation completed"}
	if command == "init" {
		outcome.Message = "Repository initialized"
		supported, annotationErr := s.restic.writeRepositoryAnnotation(
			ctx,
			repo,
			s.version,
			s.resticVersion,
			time.Now(),
		)
		if annotationErr != nil {
			outcome.Warning = appendJobWarning(
				outcome.Warning,
				"Repository initialized, but the repository description could not be written: "+
					safeJobText(annotationErr.Error()),
			)
		} else if !supported {
			s.jobs.addLog(
				jobID,
				"repository description skipped because this backend does not expose a writable filesystem",
			)
		}
	}
	if run.Partial {
		outcome.Partial = true
		outcome.Warning = appendJobWarning(
			outcome.Warning,
			"restic returned a partial-success status. Review the job log.",
		)
	}
	return outcome, nil
}

func appendJobWarning(existing, warning string) string {
	existing = strings.TrimSpace(existing)
	warning = strings.TrimSpace(warning)
	if existing == "" {
		return warning
	}
	if warning == "" {
		return existing
	}
	return existing + " " + warning
}

func timeoutForAction(action string) time.Duration {
	switch action {
	case "backup", "restore", "check", "prune":
		return maintenanceTimeout
	case "forget":
		return maintenanceTimeout
	default:
		return 5 * time.Minute
	}
}

func normalizeBackupPaths(input []string) ([]string, error) {
	if len(input) == 0 || len(input) > 128 {
		return nil, errors.New("provide between 1 and 128 backup paths")
	}
	seen := map[string]struct{}{}
	result := make([]string, 0, len(input))
	for _, raw := range input {
		path := strings.TrimSpace(raw)
		if err := ensureAbsolutePath(path); err != nil {
			return nil, fmt.Errorf("backup path %q: %w", path, err)
		}
		path = filepath.Clean(path)
		if _, exists := seen[path]; exists {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("backup path %q is unavailable: %w", path, err)
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return nil, fmt.Errorf("backup path %q is not a file or directory", path)
		}
		seen[path] = struct{}{}
		result = append(result, path)
	}
	return result, nil
}

func verifyBackupPathsAccessible(paths []string) error {
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("backup path is not accessible to the application user: %s: %w", path, err)
		}
		if info.IsDir() {
			if err := verifyDirectoryAccessible(path); err != nil {
				return fmt.Errorf("backup directory is not readable by the application user: %s: %w", path, err)
			}
			continue
		}
		file, err := os.Open(path)
		if err != nil {
			return fmt.Errorf("backup file is not readable by the application user: %s: %w", path, err)
		}
		if err := file.Close(); err != nil {
			return fmt.Errorf("close backup file %s: %w", path, err)
		}
	}
	return nil
}

func verifyDirectoryAccessible(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	_, readErr := directory.Readdirnames(1)
	closeErr := directory.Close()
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return readErr
	}
	return closeErr
}

func verifyDirectoryWritable(path string) error {
	file, err := os.CreateTemp(path, ".restic-backup-write-test-*")
	if err != nil {
		return err
	}
	name := file.Name()
	if err := file.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Remove(name)
}

func prepareBackupInvocation(paths []string) (string, []string, error) {
	if len(paths) == 0 {
		return "", nil, errors.New("provide at least one backup path")
	}
	cleaned := make([]string, 0, len(paths))
	for _, value := range paths {
		path := filepath.Clean(value)
		if !filepath.IsAbs(path) {
			return "", nil, fmt.Errorf("backup path must be absolute: %s", value)
		}
		cleaned = append(cleaned, path)
	}

	workingDir := filepath.Dir(cleaned[0])
	for {
		containsAll := true
		for _, path := range cleaned {
			if !pathWithinDirectory(workingDir, path) {
				containsAll = false
				break
			}
		}
		if containsAll {
			break
		}
		parent := filepath.Dir(workingDir)
		if parent == workingDir {
			return "", nil, errors.New("could not determine a common backup directory")
		}
		workingDir = parent
	}

	relative := make([]string, 0, len(cleaned))
	for _, path := range cleaned {
		value, relErr := filepath.Rel(workingDir, path)
		if relErr != nil || filepath.IsAbs(value) ||
			value == ".." || strings.HasPrefix(value, ".."+string(filepath.Separator)) {
			return "", nil, fmt.Errorf("backup path is outside the common backup directory: %s", path)
		}
		relative = append(relative, value)
	}
	return workingDir, relative, nil
}

func pathWithinDirectory(directory, path string) bool {
	value, err := filepath.Rel(directory, path)
	if err != nil || filepath.IsAbs(value) {
		return false
	}
	return value != ".." && !strings.HasPrefix(value, ".."+string(filepath.Separator))
}

func snapshotPathsFromJSON(lines []string) ([]string, error) {
	snapshot, err := snapshotMetadataFromJSON(lines)
	if err != nil {
		return nil, err
	}
	return snapshotPaths(snapshot)
}

func snapshotMetadataFromJSON(lines []string) (map[string]any, error) {
	value := lastJSONValue(lines)
	if value == "" {
		return nil, errors.New("restic returned no snapshot metadata")
	}
	var snapshots []map[string]any
	if err := json.Unmarshal([]byte(value), &snapshots); err != nil {
		return nil, fmt.Errorf("parse snapshot metadata: %w", err)
	}
	if len(snapshots) == 0 {
		return nil, errors.New("snapshot metadata is empty")
	}
	return snapshots[0], nil
}

func snapshotPaths(snapshot map[string]any) ([]string, error) {
	rawPaths, ok := snapshot["paths"].([]any)
	if !ok {
		return nil, errors.New("snapshot metadata has no restore paths")
	}
	paths := make([]string, 0, len(rawPaths))
	for _, rawPath := range rawPaths {
		path := strings.TrimSpace(stringValue(rawPath))
		if filepath.IsAbs(path) {
			paths = append(paths, filepath.Clean(path))
		}
	}
	if len(paths) == 0 {
		return nil, errors.New("snapshot metadata has no absolute restore paths")
	}
	return paths, nil
}

func snapshotHasTag(snapshot map[string]any, wanted string) bool {
	rawTags, _ := snapshot["tags"].([]any)
	for _, rawTag := range rawTags {
		if strings.TrimSpace(stringValue(rawTag)) == wanted {
			return true
		}
	}
	return false
}

func commonSnapshotBase(paths []string) (string, error) {
	if len(paths) == 0 {
		return "", errors.New("snapshot metadata has no restore paths")
	}
	base := filepath.Dir(filepath.Clean(paths[0]))
	for {
		containsAll := true
		for _, backupPath := range paths {
			if !pathWithinDirectory(base, filepath.Clean(backupPath)) {
				containsAll = false
				break
			}
		}
		if containsAll {
			return base, nil
		}
		parent := filepath.Dir(base)
		if parent == base {
			return "", errors.New("could not determine the snapshot restore base directory")
		}
		base = parent
	}
}

func relativeRestoreTarget(target string, snapshotPaths []string) string {
	cleaned := filepath.Clean(target)
	for _, snapshotPath := range snapshotPaths {
		if cleaned == filepath.Clean(snapshotPath) {
			return filepath.Dir(cleaned)
		}
	}
	return cleaned
}

func ensureRelativeRestoreParents(target string, includes []string) error {
	for _, include := range includes {
		cleaned := filepath.Clean(filepath.FromSlash(include))
		if cleaned == "." || filepath.IsAbs(cleaned) {
			continue
		}
		parent := filepath.Dir(cleaned)
		if parent == "." {
			continue
		}
		if strings.ContainsAny(parent, "*?[") {
			continue
		}
		current := target
		for _, component := range strings.Split(parent, string(filepath.Separator)) {
			if component == "" || component == "." {
				continue
			}
			if component == ".." {
				return fmt.Errorf("restore include path escapes target: %s", include)
			}
			current = filepath.Join(current, component)
			if err := ensureRestoreDirectory(current); err != nil {
				return err
			}
		}
	}
	return nil
}

func relativeRestorePattern(base, value, label string) (string, error) {
	cleaned := filepath.Clean(value)
	if !filepath.IsAbs(cleaned) {
		return "", fmt.Errorf("%s must be absolute: %s", label, value)
	}
	relative, err := filepath.Rel(base, cleaned)
	if err != nil || filepath.IsAbs(relative) ||
		relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s is outside the snapshot restore base: %s", label, value)
	}
	return filepath.ToSlash(relative), nil
}

func relativeSnapshotRestorePattern(base, value, label string) (string, error) {
	cleanedBase := filepath.Clean(base)
	var absoluteErr error
	if filepath.IsAbs(value) {
		relative, err := relativeRestorePattern(cleanedBase, value, label)
		if err == nil {
			return relative, nil
		}
		absoluteErr = err
	}

	logicalValue := strings.ReplaceAll(value, `\`, "/")
	if !strings.HasPrefix(logicalValue, "/") {
		logicalValue = "/" + logicalValue
	}
	logical, err := normalizeSnapshotPath(logicalValue)
	if err != nil {
		if absoluteErr != nil {
			return "", absoluteErr
		}
		return "", fmt.Errorf(
			"%s must be a local absolute path or snapshot path: %s",
			label,
			value,
		)
	}
	mapped := filepath.Join(
		cleanedBase,
		filepath.FromSlash(strings.TrimPrefix(logical, "/")),
	)
	relative, err := relativeRestorePattern(cleanedBase, mapped, label)
	if err != nil {
		return "", fmt.Errorf("%s is outside the snapshot restore base: %s", label, value)
	}
	return relative, nil
}

func ensureRestoreDirectory(path string) error {
	if info, err := os.Stat(path); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("restore target path is not a directory: %s", path)
		}
		if err := verifyDirectoryWritable(path); err != nil {
			return fmt.Errorf("restore directory is not writable by the application user: %s: %w", path, err)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect restore directory %s: %w", path, err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		return fmt.Errorf("create restore directory %s: %w", path, err)
	}
	if err := verifyDirectoryWritable(path); err != nil {
		return fmt.Errorf("restore directory is not writable by the application user: %s: %w", path, err)
	}
	return nil
}

func ensureRestoreParentDirectories(target string, roots []string) error {
	target = filepath.Clean(target)
	if info, err := os.Stat(target); err == nil {
		if !info.IsDir() {
			return errors.New("restore target is not a directory")
		}
		if err := verifyDirectoryWritable(target); err != nil {
			return fmt.Errorf("restore target is not writable by the application user: %s: %w", target, err)
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(target, 0o700); err != nil {
			return fmt.Errorf("create restore target: %w", err)
		}
		if err := verifyDirectoryWritable(target); err != nil {
			return fmt.Errorf("restore target is not writable by the application user: %s: %w", target, err)
		}
	} else {
		return fmt.Errorf("inspect restore target: %w", err)
	}

	seen := map[string]struct{}{}
	for _, root := range roots {
		relative, err := restoreRelativeParent(target, root)
		if err != nil {
			return err
		}
		if relative == "." || relative == "" {
			continue
		}
		current := target
		for _, component := range strings.Split(relative, string(filepath.Separator)) {
			if component == "" || component == "." {
				continue
			}
			current = filepath.Join(current, component)
			if _, exists := seen[current]; exists {
				continue
			}
			seen[current] = struct{}{}
			if info, statErr := os.Lstat(current); statErr == nil {
				if info.Mode()&os.ModeSymlink != 0 {
					return fmt.Errorf("restore parent directory may not be a symbolic link: %s", current)
				}
				if !info.IsDir() {
					return fmt.Errorf("restore parent path is not a directory: %s", current)
				}
				mode := info.Mode().Perm()
				if mode&0o700 != 0o700 {
					if chmodErr := os.Chmod(current, mode|0o700); chmodErr != nil {
						return fmt.Errorf("repair restore parent directory %s: %w", current, chmodErr)
					}
				}
			} else if errors.Is(statErr, os.ErrNotExist) {
				if mkdirErr := os.Mkdir(current, 0o700); mkdirErr != nil {
					return fmt.Errorf("create restore parent directory %s: %w", current, mkdirErr)
				}
			} else {
				return fmt.Errorf("inspect restore parent directory %s: %w", current, statErr)
			}
		}
	}
	return nil
}

func restoreRelativeParent(target, root string) (string, error) {
	cleaned := filepath.Clean(root)
	if !filepath.IsAbs(cleaned) {
		return "", fmt.Errorf("restore root must be absolute: %s", root)
	}
	volume := filepath.VolumeName(cleaned)
	cleaned = strings.TrimPrefix(cleaned, volume)
	cleaned = strings.TrimLeft(cleaned, `\/`)
	if cleaned == "" {
		return ".", nil
	}
	parent := filepath.Dir(cleaned)
	if parent == "." {
		return ".", nil
	}
	candidate := filepath.Join(target, parent)
	if !pathWithinDirectory(target, candidate) && filepath.Clean(candidate) != filepath.Clean(target) {
		return "", fmt.Errorf("restore path escapes target: %s", root)
	}
	value, err := filepath.Rel(target, candidate)
	if err != nil {
		return "", fmt.Errorf("resolve restore parent directory: %w", err)
	}
	return value, nil
}

func normalizeTags(input []string) ([]string, error) {
	if len(input) > 32 {
		return nil, errors.New("at most 32 tags are allowed")
	}
	result := make([]string, 0, len(input))
	seen := map[string]struct{}{}
	for _, raw := range input {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		if len(tag) > 128 || strings.ContainsAny(tag, "\x00\r\n") {
			return nil, errors.New("a tag contains invalid characters")
		}
		if isInternalSnapshotTag(tag) {
			return nil, errors.New("tags may not use the reserved __mdesk_ prefix")
		}
		if _, exists := seen[tag]; exists {
			continue
		}
		seen[tag] = struct{}{}
		result = append(result, tag)
	}
	return result, nil
}

func normalizePatterns(input []string, label string) ([]string, error) {
	if len(input) > 256 {
		return nil, fmt.Errorf("too many %ss", label)
	}
	result := make([]string, 0, len(input))
	for _, raw := range input {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		if len(value) > 2048 || strings.ContainsAny(value, "\x00\r\n") {
			return nil, fmt.Errorf("%s contains invalid characters", label)
		}
		result = append(result, value)
	}
	return result, nil
}

func normalizeMatchPatterns(input []string) ([]string, error) {
	values, err := normalizePatterns(input, "match pattern")
	if err != nil {
		return nil, err
	}
	for _, value := range values {
		if strings.HasPrefix(value, "!") {
			return nil, errors.New("match patterns may not start with !")
		}
		if err := validateMatchPattern(value); err != nil {
			return nil, err
		}
	}
	return values, nil
}

func validateRestoreTarget(value string) (string, error) {
	value = strings.TrimSpace(value)
	if err := ensureAbsolutePath(value); err != nil {
		return "", fmt.Errorf("restore target: %w", err)
	}
	clean := filepath.Clean(value)
	if clean == filepath.VolumeName(clean)+string(filepath.Separator) {
		return "", errors.New("restore target may not be a filesystem root")
	}
	parent := filepath.Dir(clean)
	if info, err := os.Stat(parent); err != nil || !info.IsDir() {
		return "", errors.New("restore target parent directory does not exist")
	}
	return clean, nil
}

func validateOptionalText(value string, max int, label string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	if len(value) > max || strings.ContainsAny(value, "\x00\r\n") {
		return "", fmt.Errorf("%s is invalid", label)
	}
	return value, nil
}

func validateSnapshotID(value string) error {
	if !snapshotIDPattern.MatchString(strings.TrimSpace(value)) {
		return errors.New("invalid snapshot ID")
	}
	return nil
}

func lastJSONValue(lines []string) string {
	for index := len(lines) - 1; index >= 0; index-- {
		line := strings.TrimSpace(lines[index])
		if line == "" {
			continue
		}
		if json.Valid([]byte(line)) {
			return line
		}
	}
	return ""
}

func shortID(value string) string {
	if len(value) <= 8 {
		return value
	}
	return value[:8]
}

func stringValue(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	return fmt.Sprint(value)
}

func snapshotIDValue(snapshot map[string]any) string {
	if id := strings.TrimSpace(stringValue(snapshot["id"])); id != "" && id != "<nil>" {
		return id
	}
	if shortID := strings.TrimSpace(stringValue(snapshot["short_id"])); shortID != "" && shortID != "<nil>" {
		return shortID
	}
	return ""
}
