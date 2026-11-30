package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if isSSHAskpassInvocation() {
		if err := runSSHAskpass(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if isFakeResticInvocation(os.Args[1:]) {
		os.Exit(runFakeRestic(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func TestParseResticProgress(t *testing.T) {
	line := `{"message_type":"status","percent_done":0.42,"bytes_done":42,"total_bytes":100,"files_done":4,"total_files":10,"seconds_elapsed":2.5}`
	progress, ok := parseResticProgress(line)
	if !ok {
		t.Fatal("expected progress line to parse")
	}
	if progress.PercentDone != 0.42 || progress.BytesDone != 42 || progress.TotalFiles != 10 {
		t.Fatalf("unexpected progress: %+v", progress)
	}
	if _, ok := parseResticProgress(`{"message_type":"summary"}`); ok {
		t.Fatal("summary must not parse as progress")
	}
}

func TestBackupExcludeArgsKeepExistingBehavior(t *testing.T) {
	actual := backupExcludeArgs([]string{"*.tmp", "node_modules"})
	want := []string{"--exclude", "*.tmp", "--exclude", "node_modules"}
	if strings.Join(actual, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("unexpected exclude arguments: %#v", actual)
	}
}

func TestNormalizeMatchPatternsRejectsNegation(t *testing.T) {
	values, err := normalizeMatchPatterns([]string{" *.txt ", "", "*.jpg"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(values, "\x00") != "*.txt\x00*.jpg" {
		t.Fatalf("unexpected normalized match patterns: %#v", values)
	}
	if _, err := normalizeMatchPatterns([]string{"*.txt", "!*.jpg"}); err == nil {
		t.Fatal("expected leading ! to be rejected")
	}
}

func TestLegacyBackupTaskWithoutMatchFieldsLoadsDefaults(t *testing.T) {
	var task backupTaskRecord
	if err := json.Unmarshal([]byte(`{
		"id":"legacy-task",
		"repositoryId":"legacy-repository",
		"name":"Legacy task",
		"paths":["/data"]
	}`), &task); err != nil {
		t.Fatal(err)
	}
	if len(task.MatchPatterns) != 0 || task.MatchCaseInsensitive {
		t.Fatalf("legacy task unexpectedly enabled match-only backup: %+v", task)
	}
}

func TestParseSocketMode(t *testing.T) {
	mode, err := parseSocketMode("0666")
	if err != nil {
		t.Fatal(err)
	}
	if mode != 0o666 {
		t.Fatalf("expected mode 0666, got %04o", mode)
	}

	for _, value := range []string{"", "abc", "1000", "-1"} {
		if _, err := parseSocketMode(value); err == nil {
			t.Fatalf("expected mode %q to be rejected", value)
		}
	}
}

func TestWriteAPIErrorKeepsRepositoryValidationAsBadRequest(t *testing.T) {
	recorder := httptest.NewRecorder()
	writeAPIError(recorder, errors.New("use an absolute local path or a supported restic backend URI"))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestWriteAPIErrorMapsResticFailureToBadGateway(t *testing.T) {
	recorder := httptest.NewRecorder()
	writeAPIError(recorder, errors.New("restic exited with code 11: repository is already locked"))
	if recorder.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestWriteAPIErrorMapsTaskConflicts(t *testing.T) {
	for _, message := range []string{
		"backup task name already exists in this repository",
		"backup task is running and cannot be edited",
		"backup task is running and cannot be deleted",
		"backup task is already running",
	} {
		recorder := httptest.NewRecorder()
		writeAPIError(recorder, errors.New(message))
		if recorder.Code != http.StatusConflict {
			t.Fatalf("%q expected 409, got %d: %s", message, recorder.Code, recorder.Body.String())
		}
	}
}

func TestRunTaskReturnsConflictWhileTaskIsActive(t *testing.T) {
	service, _, server := newTestApp(t)
	defer server.Close()

	sourceDir := t.TempDir()
	repository, err := service.store.createRepository(
		"Active task repository",
		t.TempDir(),
		"repository-password",
		false,
		nil,
		nil,
		"",
	)
	if err != nil {
		t.Fatal(err)
	}
	task, err := service.createTask(repository.ID, taskRequest{
		Name:     "Active task",
		Paths:    []string{sourceDir},
		Schedule: taskSchedule{Type: taskScheduleDaily, Time: "03:00"},
		Enabled:  boolPointer(false),
	})
	if err != nil {
		t.Fatal(err)
	}

	blocker, err := service.jobs.startWithMeta(
		repository.ID,
		"backup",
		jobMeta{TaskID: task.ID, TaskName: task.Name},
		func(ctx context.Context, _ string) (jobOutcome, error) {
			<-ctx.Done()
			return jobOutcome{}, ctx.Err()
		},
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		service.jobs.cancelAll()
		service.jobs.shutdown(5 * time.Second)
	}()

	conflict := doJSON[map[string]string](
		t,
		http.MethodPost,
		server.URL+"/apps/mdesk.backup.restic/api/repositories/"+repository.ID+"/tasks/"+task.ID+"/run",
		nil,
		http.StatusConflict,
	)
	if !strings.Contains(conflict["error"], "already running") {
		t.Fatalf("unexpected task run conflict: %q", conflict["error"])
	}
	if blocker.TaskID != task.ID || blocker.Status != jobQueued {
		t.Fatalf("unexpected blocker job: %+v", blocker)
	}
}

func TestResticRunClearsStaleLockAndRetries(t *testing.T) {
	dataDir := t.TempDir()
	repositoryDir := filepath.Join(t.TempDir(), "repository")
	if err := os.MkdirAll(repositoryDir, 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := openStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := store.createRepository(
		"Lock retry",
		repositoryDir,
		"repository-password",
		false,
		nil,
		nil,
		"",
	)
	if err != nil {
		t.Fatal(err)
	}
	lockMarker := filepath.Join(repositoryDir, ".fake-lock-once")
	unlockMarker := filepath.Join(repositoryDir, ".fake-unlock-called")
	if err := os.WriteFile(lockMarker, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	client := &resticClient{path: executable, cacheRoot: filepath.Join(dataDir, "cache")}
	var output []string
	if _, err := client.run(context.Background(), repo, func(_, line string) {
		output = append(output, line)
	}, "forget", "--keep-last=1"); err != nil {
		t.Fatal(err)
	}
	if !fileExists(unlockMarker) {
		t.Fatal("safe restic unlock was not called")
	}
	if !strings.Contains(strings.Join(output, "\n"), "safe restic unlock and retrying once") {
		t.Fatalf("retry diagnostic missing from job output: %v", output)
	}
}

func TestResticRunSerializesCommandsPerRepository(t *testing.T) {
	dataDir := t.TempDir()
	repositoryDir := filepath.Join(t.TempDir(), "repository")
	if err := os.MkdirAll(repositoryDir, 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := openStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := store.createRepository(
		"Serialized commands",
		repositoryDir,
		"repository-password",
		false,
		nil,
		nil,
		"",
	)
	if err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	client := &resticClient{path: executable, cacheRoot: filepath.Join(dataDir, "cache")}
	concurrencyMarker := filepath.Join(repositoryDir, ".fake-concurrency-test")
	if err := os.WriteFile(concurrencyMarker, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	forgetStarted := filepath.Join(repositoryDir, ".fake-forget-started")
	snapshotsStarted := filepath.Join(repositoryDir, ".fake-snapshots-started")
	releaseForget := filepath.Join(repositoryDir, ".fake-release-forget")

	forgetDone := make(chan error, 1)
	go func() {
		_, runErr := client.run(context.Background(), repo, nil, "forget", "--keep-last=1")
		forgetDone <- runErr
	}()
	waitForPath(t, forgetStarted, 5*time.Second)

	snapshotsDone := make(chan error, 1)
	go func() {
		_, runErr := client.run(context.Background(), repo, nil, "snapshots", "--json")
		snapshotsDone <- runErr
	}()
	time.Sleep(200 * time.Millisecond)
	overlapped := fileExists(snapshotsStarted)
	if err := os.WriteFile(releaseForget, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-forgetDone; err != nil {
		t.Fatal(err)
	}
	if err := <-snapshotsDone; err != nil {
		t.Fatal(err)
	}
	if overlapped {
		t.Fatal("snapshot read started while forget still held the repository")
	}
}

func TestResticRunSerializesCommandsForSameRepositoryLocationAcrossIDs(t *testing.T) {
	dataDir := t.TempDir()
	repositoryDir := filepath.Join(t.TempDir(), "repository")
	if err := os.MkdirAll(repositoryDir, 0o700); err != nil {
		t.Fatal(err)
	}
	passwordPath := filepath.Join(dataDir, "repository-password")
	if err := os.WriteFile(passwordPath, []byte("repository-password"), 0o600); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	client := &resticClient{path: executable, cacheRoot: filepath.Join(dataDir, "cache")}
	firstRepo := repository{
		repositoryRecord: repositoryRecord{
			ID:       "first-config",
			Location: repositoryDir,
		},
		PasswordPath: passwordPath,
	}
	secondRepo := repository{
		repositoryRecord: repositoryRecord{
			ID:       "second-config",
			Location: filepath.Clean(repositoryDir) + string(filepath.Separator),
		},
		PasswordPath: passwordPath,
	}

	concurrencyMarker := filepath.Join(repositoryDir, ".fake-concurrency-test")
	if err := os.WriteFile(concurrencyMarker, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	forgetStarted := filepath.Join(repositoryDir, ".fake-forget-started")
	snapshotsStarted := filepath.Join(repositoryDir, ".fake-snapshots-started")
	releaseForget := filepath.Join(repositoryDir, ".fake-release-forget")

	forgetDone := make(chan error, 1)
	go func() {
		_, runErr := client.run(context.Background(), firstRepo, nil, "forget", "--keep-last=1")
		forgetDone <- runErr
	}()
	waitForPath(t, forgetStarted, 5*time.Second)

	snapshotsDone := make(chan error, 1)
	go func() {
		_, runErr := client.run(context.Background(), secondRepo, nil, "snapshots", "--json")
		snapshotsDone <- runErr
	}()
	time.Sleep(200 * time.Millisecond)
	overlapped := fileExists(snapshotsStarted)
	if err := os.WriteFile(releaseForget, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-forgetDone; err != nil {
		t.Fatal(err)
	}
	if err := <-snapshotsDone; err != nil {
		t.Fatal(err)
	}
	if overlapped {
		t.Fatal("snapshot read started while the same physical repository was locked by another config ID")
	}
}

func TestRepositoryLockRecoveryCandidate(t *testing.T) {
	tests := []struct {
		name     string
		exitCode int
		want     bool
	}{
		{name: "explicit lock", exitCode: 11, want: true},
		{name: "signaled child", exitCode: -1, want: true},
		{name: "ordinary failure", exitCode: 1, want: false},
		{name: "missing repository", exitCode: 10, want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := &resticExecutionError{exitCode: test.exitCode, message: "test failure"}
			if got := isRepositoryLockRecoveryCandidate(err); got != test.want {
				t.Fatalf("isRepositoryLockRecoveryCandidate(%d) = %v, want %v", test.exitCode, got, test.want)
			}
		})
	}
	if isRepositoryLockRecoveryCandidate(errors.New("not a restic process failure")) {
		t.Fatal("non-restic errors must not trigger lock recovery")
	}
}

func TestRepositoryCommandArgsUsesBoundedLockRetry(t *testing.T) {
	store, err := openStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo, err := store.createRepository(
		"Lock retry options",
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

	args := repositoryCommandArgs(repo, "")
	index := -1
	for i, arg := range args {
		if arg == "--retry-lock" {
			index = i
			break
		}
	}
	if index < 0 {
		t.Fatalf("repository command args do not contain --retry-lock: %v", args)
	}
	if index+1 >= len(args) || args[index+1] != resticLockRetryDuration {
		t.Fatalf("unexpected restic lock retry duration: %v", args)
	}
}

func TestRepositoryLifecycleAPI(t *testing.T) {
	service, _, server := newTestApp(t)
	defer server.Close()
	baseURL := server.URL + "/apps/mdesk.backup.restic"

	sourceDir := filepath.Join(t.TempDir(), "source")
	if err := os.MkdirAll(sourceDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "hello.txt"), []byte("hello backup"), 0o600); err != nil {
		t.Fatal(err)
	}
	repositoryDir := filepath.Join(t.TempDir(), "repository")
	if err := os.MkdirAll(repositoryDir, 0o700); err != nil {
		t.Fatal(err)
	}

	created := doJSON[createRepositoryResponse](t, http.MethodPost, baseURL+"/api/repositories", map[string]any{
		"name":     "Local files",
		"location": repositoryDir,
		"password": "a-strong-test-password",
		"env":      map[string]string{},
	}, http.StatusAccepted)
	if created.Repository.ID == "" || created.Job == nil || created.Job.ID == "" {
		t.Fatalf("unexpected create response: %+v", created)
	}
	waitForJob(t, baseURL, created.Job.ID, jobSuccess)

	backup := doJSON[jobView](t, http.MethodPost,
		baseURL+"/api/repositories/"+created.Repository.ID+"/backup",
		map[string]any{
			"paths":         []string{sourceDir},
			"tags":          []string{"e2e"},
			"excludes":      []string{"*.tmp"},
			"host":          "mdesk-test",
			"oneFileSystem": false,
			"excludeCaches": true,
		}, http.StatusAccepted)
	backupDone := waitForJob(t, baseURL, backup.ID, jobSuccess)
	if len(backupDone.Logs) == 0 {
		t.Fatal("successful backup job has no command output")
	}
	if !strings.Contains(strings.Join(backupDone.Logs, "\n"), `"message_type":"summary"`) {
		t.Fatalf("successful backup log does not contain restic summary: %#v", backupDone.Logs)
	}

	repositoryAfterBackup := doJSON[repositoryView](
		t,
		http.MethodGet,
		baseURL+"/api/repositories/"+created.Repository.ID,
		nil,
		http.StatusOK,
	)
	if repositoryAfterBackup.LastBackupConfig == nil {
		t.Fatal("last backup configuration was not saved")
	}
	lastBackup := repositoryAfterBackup.LastBackupConfig
	if len(lastBackup.Paths) != 1 || lastBackup.Paths[0] != sourceDir ||
		len(lastBackup.Tags) != 1 || lastBackup.Tags[0] != "e2e" ||
		len(lastBackup.Excludes) != 1 || lastBackup.Excludes[0] != "*.tmp" ||
		lastBackup.Host != "mdesk-test" ||
		lastBackup.OneFileSystem ||
		!lastBackup.ExcludeCaches {
		t.Fatalf("unexpected last backup configuration: %+v", lastBackup)
	}

	snapshots := doJSON[struct {
		Snapshots []map[string]any `json:"snapshots"`
	}](t, http.MethodGet, baseURL+"/api/repositories/"+created.Repository.ID+"/snapshots", nil, http.StatusOK)
	if len(snapshots.Snapshots) != 1 {
		t.Fatalf("expected one snapshot, got %d", len(snapshots.Snapshots))
	}
	stats := doJSON[map[string]any](t, http.MethodGet,
		baseURL+"/api/repositories/"+created.Repository.ID+"/stats", nil, http.StatusOK)
	if intFromJSON(stats["total_size"]) != 4096 {
		t.Fatalf("unexpected stats: %+v", stats)
	}

	restoreTarget := filepath.Join(t.TempDir(), "restore")
	restore := doJSON[jobView](t, http.MethodPost, baseURL+"/api/repositories/"+created.Repository.ID+"/restore",
		map[string]any{
			"snapshot": "abcdef12",
			"target":   restoreTarget,
			"include":  []string{sourceDir},
			"verify":   true,
		}, http.StatusAccepted)
	restoreDone := waitForJob(t, baseURL, restore.ID, jobSuccess)
	if len(restoreDone.Logs) == 0 {
		t.Fatal("successful restore job has no command output")
	}
	if !strings.Contains(strings.Join(restoreDone.Logs, "\n"), `"message_type":"summary"`) {
		t.Fatalf("successful restore log does not contain restic summary: %#v", restoreDone.Logs)
	}

	check := doJSON[jobView](t, http.MethodPost, baseURL+"/api/repositories/"+created.Repository.ID+"/check",
		map[string]any{"readDataPercent": 10}, http.StatusAccepted)
	waitForJob(t, baseURL, check.ID, jobSuccess)

	forget := doJSON[jobView](t, http.MethodPost, baseURL+"/api/repositories/"+created.Repository.ID+"/forget",
		map[string]any{
			"mode":   "last",
			"amount": 3,
			"prune":  true,
		}, http.StatusAccepted)
	waitForJob(t, baseURL, forget.ID, jobSuccess)

	prune := doJSON[jobView](t, http.MethodPost, baseURL+"/api/repositories/"+created.Repository.ID+"/prune",
		map[string]any{}, http.StatusAccepted)
	waitForJob(t, baseURL, prune.ID, jobSuccess)

	request, err := http.NewRequest(http.MethodDelete, baseURL+"/api/repositories/"+created.Repository.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status = %d", response.StatusCode)
	}
	if len(service.store.publicRepositories()) != 0 {
		t.Fatal("repository configuration was not deleted")
	}
}

func TestSnapshotBrowserAPI(t *testing.T) {
	service, _, server := newTestApp(t)
	defer server.Close()

	repositoryDir := t.TempDir()
	repository, err := service.store.createRepository(
		"Snapshot browser",
		repositoryDir,
		"repository-password",
		false,
		nil,
		nil,
		"",
	)
	if err != nil {
		t.Fatal(err)
	}
	const (
		firstSnapshotID  = "11111111111111111111111111111111"
		secondSnapshotID = "22222222222222222222222222222222"
	)
	if err := writeFakeSnapshots(repositoryDir, []map[string]any{
		{
			"id":       secondSnapshotID,
			"short_id": secondSnapshotID[:8],
			"time":     "2026-11-20T11:00:00Z",
			"hostname": "source-two",
			"paths":    []any{"/vol1/2000"},
			"tags":     []any{"secondary"},
		},
		{
			"id":       firstSnapshotID,
			"short_id": firstSnapshotID[:8],
			"time":     "2026-11-20T10:00:00Z",
			"hostname": "source-one",
			"paths":    []any{"/vol1/1000"},
			"tags":     []any{"daily", "__mdesk_task:browser"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	nodes := strings.Join([]string{
		`{"message_type":"node","name":"1000","path":"/vol1/1000","type":"dir"}`,
		`{"message_type":"node","name":"Documents","path":"/vol1/1000/Documents","type":"dir","mtime":"2026-11-20T10:00:00Z"}`,
		`{"message_type":"node","name":"alpha file.txt","path":"/vol1/1000/alpha file.txt","type":"file","size":12,"mtime":"2026-11-20T10:01:00Z"}`,
		`{"message_type":"node","name":"Zeta.txt","path":"/vol1/1000/Zeta.txt","type":"file","size":34}`,
		`{"message_type":"node","name":"测试 文件.txt","path":"/vol1/1000/测试 文件.txt","type":"file","size":56}`,
		`{"message_type":"node","name":"Beta.md","path":"/vol1/1000/Documents/Beta.md","type":"file","size":78}`,
		`{"message_type":"node","name":"match-1.txt","path":"/vol1/1000/Documents/match-1.txt","type":"file","size":1}`,
		`{"message_type":"node","name":"match-2.txt","path":"/vol1/1000/match-2.txt","type":"file","size":2}`,
		`{"message_type":"node","name":"match-3.txt","path":"/vol1/1000/match-3.txt","type":"file","size":3}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(repositoryDir, ".fake-ls-nodes.jsonl"), []byte(nodes), 0o600); err != nil {
		t.Fatal(err)
	}

	baseURL := server.URL + "/apps/mdesk.backup.restic/api/repositories/" + repository.ID
	detail := doJSON[map[string]any](
		t,
		http.MethodGet,
		baseURL+"/snapshots/"+firstSnapshotID,
		nil,
		http.StatusOK,
	)
	if stringValue(detail["id"]) != firstSnapshotID || stringValue(detail["hostname"]) != "source-one" {
		t.Fatalf("snapshot selector returned the wrong snapshot: %+v", detail)
	}
	tags, _ := detail["tags"].([]any)
	if len(tags) != 1 || stringValue(tags[0]) != "daily" {
		t.Fatalf("internal tags were not hidden: %+v", tags)
	}

	type entriesResponse struct {
		Path    string          `json:"path"`
		Parent  string          `json:"parent"`
		Entries []snapshotEntry `json:"entries"`
		Offset  int             `json:"offset"`
		Limit   int             `json:"limit"`
		HasMore bool            `json:"hasMore"`
	}
	root := doJSON[entriesResponse](
		t,
		http.MethodGet,
		baseURL+"/snapshots/"+firstSnapshotID+"/entries?path=%2Fvol1%2F1000&offset=0&limit=2",
		nil,
		http.StatusOK,
	)
	if root.Path != "/vol1/1000" || root.Parent != "/vol1" || !root.HasMore || len(root.Entries) != 2 {
		t.Fatalf("unexpected root page: %+v", root)
	}
	if root.Entries[0].Name != "Documents" || root.Entries[0].Type != "dir" ||
		root.Entries[1].Name != "alpha file.txt" {
		t.Fatalf("unexpected sorted root entries: %+v", root.Entries)
	}

	nextRoot := doJSON[entriesResponse](
		t,
		http.MethodGet,
		baseURL+"/snapshots/"+firstSnapshotID+"/entries?path=%2Fvol1%2F1000&offset=4&limit=2",
		nil,
		http.StatusOK,
	)
	if nextRoot.HasMore || len(nextRoot.Entries) != 2 ||
		nextRoot.Entries[0].Name != "Zeta.txt" ||
		nextRoot.Entries[1].Name != "测试 文件.txt" {
		t.Fatalf("unexpected second root page: %+v", nextRoot)
	}

	child := doJSON[entriesResponse](
		t,
		http.MethodGet,
		baseURL+"/snapshots/"+firstSnapshotID+"/entries?path=%2Fvol1%2F1000%2FDocuments",
		nil,
		http.StatusOK,
	)
	if child.HasMore || len(child.Entries) != 2 ||
		child.Entries[0].Name != "Beta.md" ||
		child.Entries[1].Name != "match-1.txt" {
		t.Fatalf("unexpected child directory: %+v", child)
	}

	type searchResponse struct {
		Query     string          `json:"query"`
		Entries   []snapshotEntry `json:"entries"`
		Scanned   int             `json:"scanned"`
		Truncated bool            `json:"truncated"`
	}
	search := doJSON[searchResponse](
		t,
		http.MethodGet,
		baseURL+"/snapshots/"+firstSnapshotID+"/search?q=match&limit=2",
		nil,
		http.StatusOK,
	)
	if search.Query != "match" || len(search.Entries) != 2 || !search.Truncated || search.Scanned < 3 {
		t.Fatalf("unexpected limited search response: %+v", search)
	}

	downloadResponse, err := http.Get(
		baseURL + "/snapshots/" + firstSnapshotID + "/download?path=" +
			url.QueryEscape("/vol1/1000/alpha file.txt"),
	)
	if err != nil {
		t.Fatal(err)
	}
	downloadBody, readErr := io.ReadAll(downloadResponse.Body)
	downloadResponse.Body.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if downloadResponse.StatusCode != http.StatusOK {
		t.Fatalf("unexpected download status: %d %s", downloadResponse.StatusCode, downloadBody)
	}
	if string(downloadBody) != "downloaded snapshot file\n" {
		t.Fatalf("unexpected download body: %q", downloadBody)
	}
	if contentType := downloadResponse.Header.Get("Content-Type"); contentType != "application/octet-stream" {
		t.Fatalf("unexpected download content type: %q", contentType)
	}
	if disposition := downloadResponse.Header.Get("Content-Disposition"); !strings.Contains(disposition, "attachment") ||
		!strings.Contains(disposition, "alpha file.txt") {
		t.Fatalf("unexpected download disposition: %q", disposition)
	}
	doJSON[map[string]string](
		t,
		http.MethodGet,
		baseURL+"/snapshots/"+firstSnapshotID+"/download?path="+url.QueryEscape("relative.txt"),
		nil,
		http.StatusBadRequest,
	)

	for name, query := range map[string]string{
		"relative": "path=relative",
		"parent":   "path=" + url.QueryEscape("/vol1/../outside"),
		"nul":      "path=" + url.QueryEscape("/vol1\x00/1000"),
		"newline":  "path=" + url.QueryEscape("/vol1\n/1000"),
		"offset":   "path=" + url.QueryEscape("/vol1/1000") + "&offset=-1",
		"limit":    "path=" + url.QueryEscape("/vol1/1000") + "&limit=-1",
	} {
		t.Run("reject_"+name, func(t *testing.T) {
			doJSON[map[string]string](
				t,
				http.MethodGet,
				baseURL+"/snapshots/"+firstSnapshotID+"/entries?"+query,
				nil,
				http.StatusBadRequest,
			)
		})
	}

	if err := os.WriteFile(filepath.Join(repositoryDir, ".fake-ls-malformed"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	malformed := doJSON[map[string]string](
		t,
		http.MethodGet,
		baseURL+"/snapshots/"+firstSnapshotID+"/entries?path=%2Fvol1%2F1000",
		nil,
		http.StatusBadRequest,
	)
	if !strings.Contains(malformed["error"], "parse restic ls output") {
		t.Fatalf("unexpected malformed ls response: %+v", malformed)
	}
	if err := os.Remove(filepath.Join(repositoryDir, ".fake-ls-malformed")); err != nil {
		t.Fatal(err)
	}

	deleteJob := doJSON[jobView](
		t,
		http.MethodDelete,
		baseURL+"/snapshots/"+secondSnapshotID,
		nil,
		http.StatusAccepted,
	)
	deleted := waitForJob(t, server.URL+"/apps/mdesk.backup.restic", deleteJob.ID, jobSuccess)
	result, _ := deleted.Result.(map[string]any)
	if result["spaceReclaimed"] != false {
		t.Fatalf("snapshot delete must report that space was not reclaimed: %+v", deleted.Result)
	}

	snapshots := doJSON[struct {
		Snapshots []map[string]any `json:"snapshots"`
	}](
		t,
		http.MethodGet,
		baseURL+"/snapshots",
		nil,
		http.StatusOK,
	)
	if len(snapshots.Snapshots) != 1 ||
		stringValue(snapshots.Snapshots[0]["id"]) != firstSnapshotID {
		t.Fatalf("unexpected snapshots after delete: %+v", snapshots.Snapshots)
	}
}

func TestBackupTaskLifecycleSchedulingAndSnapshotLimit(t *testing.T) {
	service, _, server := newTestApp(t)
	defer server.Close()
	baseURL := server.URL + "/apps/mdesk.backup.restic"

	sourceDir := filepath.Join(t.TempDir(), "task-source")
	if err := os.MkdirAll(sourceDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "notes.txt"), []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	repositoryDir := filepath.Join(t.TempDir(), "task-repository")
	if err := os.MkdirAll(repositoryDir, 0o700); err != nil {
		t.Fatal(err)
	}
	created := doJSON[createRepositoryResponse](
		t,
		http.MethodPost,
		baseURL+"/api/repositories",
		map[string]any{
			"name":     "Task repository",
			"location": repositoryDir,
			"password": "a-strong-test-password",
			"env":      map[string]string{},
		},
		http.StatusAccepted,
	)
	waitForJob(t, baseURL, created.Job.ID, jobSuccess)

	taskURL := baseURL + "/api/repositories/" + created.Repository.ID + "/tasks"
	task := doJSON[backupTaskRecord](t, http.MethodPost, taskURL, map[string]any{
		"name":                 "Nightly documents",
		"paths":                []string{sourceDir},
		"tags":                 []string{"documents"},
		"excludes":             []string{"*.tmp"},
		"matchPatterns":        []string{"*.txt", "*.md"},
		"matchCaseInsensitive": true,
		"host":                 "task-host",
		"oneFileSystem":        false,
		"excludeCaches":        true,
		"schedule": map[string]any{
			"type":       "interval",
			"everyHours": 1,
		},
		"enabled":       true,
		"snapshotLimit": 2,
	}, http.StatusCreated)
	if task.ID == "" || task.NextRunAt == nil || !task.Enabled {
		t.Fatalf("unexpected created task: %+v", task)
	}
	if strings.Join(task.MatchPatterns, "\x00") != "*.txt\x00*.md" ||
		!task.MatchCaseInsensitive {
		t.Fatalf("task match filters were not preserved: %+v", task)
	}

	duplicate := doJSON[map[string]string](t, http.MethodPost, taskURL, map[string]any{
		"name":          "nightly documents",
		"paths":         []string{sourceDir},
		"schedule":      map[string]any{"type": "daily", "time": "03:00"},
		"enabled":       false,
		"snapshotLimit": 0,
	}, http.StatusConflict)
	if !strings.Contains(duplicate["error"], "already exists") {
		t.Fatalf("unexpected duplicate task error: %q", duplicate["error"])
	}

	secondTask := doJSON[backupTaskRecord](t, http.MethodPost, taskURL, map[string]any{
		"name":          "Weekly archive",
		"paths":         []string{sourceDir},
		"schedule":      map[string]any{"type": "daily", "time": "05:00"},
		"enabled":       false,
		"snapshotLimit": 0,
	}, http.StatusCreated)
	renameConflict := doJSON[map[string]string](
		t,
		http.MethodPut,
		taskURL+"/"+task.ID,
		map[string]any{
			"name":          "weekly archive",
			"paths":         []string{sourceDir},
			"schedule":      map[string]any{"type": "interval", "everyHours": 2},
			"enabled":       true,
			"snapshotLimit": 2,
		},
		http.StatusConflict,
	)
	if !strings.Contains(renameConflict["error"], "already exists") {
		t.Fatalf("unexpected task rename conflict: %q", renameConflict["error"])
	}
	deleteSecond, err := http.NewRequest(http.MethodDelete, taskURL+"/"+secondTask.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	deleteSecondResponse, err := http.DefaultClient.Do(deleteSecond)
	if err != nil {
		t.Fatal(err)
	}
	deleteSecondResponse.Body.Close()
	if deleteSecondResponse.StatusCode != http.StatusNoContent {
		t.Fatalf("delete second task status = %d", deleteSecondResponse.StatusCode)
	}

	if err := service.deleteRepository(created.Repository.ID); err == nil ||
		!strings.Contains(err.Error(), "backup tasks") {
		t.Fatalf("repository with tasks was not protected: %v", err)
	}

	reserved := doJSON[map[string]string](t, http.MethodPost, taskURL, map[string]any{
		"name":          "Reserved tag",
		"paths":         []string{sourceDir},
		"tags":          []string{taskOwnershipTag("manual")},
		"schedule":      map[string]any{"type": "daily", "time": "03:00"},
		"enabled":       false,
		"snapshotLimit": 0,
	}, http.StatusBadRequest)
	if !strings.Contains(reserved["error"], "__mdesk_") {
		t.Fatalf("unexpected reserved tag error: %q", reserved["error"])
	}

	for run := 0; run < 3; run++ {
		job := doJSON[jobView](
			t,
			http.MethodPost,
			taskURL+"/"+task.ID+"/run",
			nil,
			http.StatusAccepted,
		)
		taskRun := waitForJob(t, baseURL, job.ID, jobSuccess)
		if !strings.Contains(strings.Join(taskRun.Logs, "\n"), `"message_type":"summary"`) {
			t.Fatalf("successful backup task log does not contain restic summary: %#v", taskRun.Logs)
		}
	}
	task = waitForTaskStatus(
		t,
		baseURL,
		created.Repository.ID,
		task.ID,
		jobSuccess,
		task.LastRunAt,
	)
	if task.LastRunAt == nil || task.NextRunAt == nil || !task.NextRunAt.After(*task.LastRunAt) {
		t.Fatalf("task schedule was not advanced: %+v", task)
	}
	manifests, err := filepath.Glob(filepath.Join(service.dataDir, ".restic-backup-match-*.manifest"))
	if err != nil {
		t.Fatal(err)
	}
	if len(manifests) != 0 {
		t.Fatalf("backup match manifests were not removed: %v", manifests)
	}

	snapshots := doJSON[struct {
		Snapshots []map[string]any `json:"snapshots"`
	}](
		t,
		http.MethodGet,
		baseURL+"/api/repositories/"+created.Repository.ID+"/snapshots",
		nil,
		http.StatusOK,
	)
	if len(snapshots.Snapshots) != 2 {
		t.Fatalf("task snapshot limit was not enforced: %d snapshots", len(snapshots.Snapshots))
	}
	for _, snapshot := range snapshots.Snapshots {
		rawTags, _ := snapshot["tags"].([]any)
		for _, rawTag := range rawTags {
			if isInternalSnapshotTag(stringValue(rawTag)) {
				t.Fatalf("internal tag leaked to the UI: %v", rawTags)
			}
		}
	}

	oldestID := stringValue(snapshots.Snapshots[len(snapshots.Snapshots)-1]["id"])
	deleteJob := doJSON[jobView](
		t,
		http.MethodDelete,
		baseURL+"/api/repositories/"+created.Repository.ID+"/snapshots/"+oldestID,
		nil,
		http.StatusAccepted,
	)
	waitForJob(t, baseURL, deleteJob.ID, jobSuccess)
	snapshots = doJSON[struct {
		Snapshots []map[string]any `json:"snapshots"`
	}](
		t,
		http.MethodGet,
		baseURL+"/api/repositories/"+created.Repository.ID+"/snapshots",
		nil,
		http.StatusOK,
	)
	if len(snapshots.Snapshots) != 1 {
		t.Fatalf("single snapshot delete left %d snapshots", len(snapshots.Snapshots))
	}

	updated := doJSON[backupTaskRecord](
		t,
		http.MethodPut,
		taskURL+"/"+task.ID,
		map[string]any{
			"name":                 "Daily documents",
			"paths":                []string{sourceDir},
			"tags":                 []string{"documents"},
			"excludes":             []string{"draft-*"},
			"matchPatterns":        []string{"*.txt"},
			"matchCaseInsensitive": false,
			"host":                 "task-host",
			"oneFileSystem":        true,
			"excludeCaches":        false,
			"schedule": map[string]any{
				"type":     "weekly",
				"time":     "04:30",
				"weekdays": []int{1, 3, 5},
			},
			"enabled":       false,
			"snapshotLimit": 0,
		},
		http.StatusOK,
	)
	if updated.Name != "Daily documents" || updated.Enabled || updated.NextRunAt != nil {
		t.Fatalf("unexpected updated task: %+v", updated)
	}
	if strings.Join(updated.MatchPatterns, "\x00") != "*.txt" ||
		updated.MatchCaseInsensitive {
		t.Fatalf("updated task match filters were not preserved: %+v", updated)
	}

	response, err := http.NewRequest(
		http.MethodDelete,
		taskURL+"/"+task.ID,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	deleteResponse, err := http.DefaultClient.Do(response)
	if err != nil {
		t.Fatal(err)
	}
	deleteResponse.Body.Close()
	if deleteResponse.StatusCode != http.StatusNoContent {
		t.Fatalf("delete task status = %d", deleteResponse.StatusCode)
	}
	if tasks, err := service.store.listTasks(created.Repository.ID); err != nil || len(tasks) != 0 {
		t.Fatalf("task was not deleted: %v %+v", err, tasks)
	}
}

func TestTaskSchedulerRunsOverdueTaskOnceAndSkipsBusyRepository(t *testing.T) {
	service, _, server := newTestApp(t)
	defer server.Close()
	baseURL := server.URL + "/apps/mdesk.backup.restic"

	sourceDir := filepath.Join(t.TempDir(), "scheduled-source")
	if err := os.MkdirAll(sourceDir, 0o700); err != nil {
		t.Fatal(err)
	}
	repositoryDir := filepath.Join(t.TempDir(), "scheduled-repository")
	if err := os.MkdirAll(repositoryDir, 0o700); err != nil {
		t.Fatal(err)
	}
	created := doJSON[createRepositoryResponse](
		t,
		http.MethodPost,
		baseURL+"/api/repositories",
		map[string]any{
			"name":     "Scheduled repository",
			"location": repositoryDir,
			"password": "a-strong-test-password",
			"env":      map[string]string{},
		},
		http.StatusAccepted,
	)
	waitForJob(t, baseURL, created.Job.ID, jobSuccess)
	task, err := service.createTask(created.Repository.ID, taskRequest{
		Name:          "Scheduled task",
		Paths:         []string{sourceDir},
		Schedule:      taskSchedule{Type: taskScheduleInterval, EveryHours: 1},
		Enabled:       boolPointer(true),
		SnapshotLimit: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	makeTaskDue(t, service.store, created.Repository.ID, task.ID, time.Now().Add(-time.Minute))

	service.runDueTasks(context.Background(), time.Now())
	job := waitForTaskJob(t, service.jobs, task.ID)
	if job.Status != jobSuccess {
		t.Fatalf("scheduled job status = %s: %+v", job.Status, job)
	}
	task = waitForTaskStatus(
		t,
		baseURL,
		created.Repository.ID,
		task.ID,
		jobSuccess,
		task.LastRunAt,
	)
	if task.NextRunAt == nil || !task.NextRunAt.After(time.Now()) {
		t.Fatalf("scheduled task next run was not advanced: %+v", task)
	}
	service.runDueTasks(context.Background(), time.Now())
	if jobs := jobsForTask(service.jobs, task.ID); len(jobs) != 1 {
		t.Fatalf("overdue task ran more than once, jobs = %d", len(jobs))
	}

	makeTaskDue(t, service.store, created.Repository.ID, task.ID, time.Now().Add(-time.Minute))
	if err := os.WriteFile(filepath.Join(repositoryDir, ".fake-sleep"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	blocking, err := service.queuePrune(created.Repository.ID)
	if err != nil {
		t.Fatal(err)
	}
	service.runDueTasks(context.Background(), time.Now())
	skipped, err := service.store.task(created.Repository.ID, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if skipped.LastStatus != "skipped" || skipped.NextRunAt == nil {
		t.Fatalf("busy repository task was not recorded as skipped: %+v", skipped)
	}
	if _, err := service.jobs.cancel(blocking.ID); err != nil {
		t.Fatal(err)
	}
	waitForJobInManager(t, service.jobs, blocking.ID)
}

func TestRepositoryLocationCannotBeChangedAfterCreation(t *testing.T) {
	service, _, server := newTestApp(t)
	defer server.Close()

	originalDir := filepath.Join(t.TempDir(), "original")
	replacementDir := filepath.Join(t.TempDir(), "replacement")
	repo, err := service.store.createRepository(
		"Original",
		originalDir,
		"repository-password",
		false,
		nil,
		nil,
		"",
	)
	if err != nil {
		t.Fatal(err)
	}

	baseURL := server.URL + "/apps/mdesk.backup.restic"
	response := doJSON[map[string]string](
		t,
		http.MethodPut,
		baseURL+"/api/repositories/"+repo.ID,
		map[string]any{
			"name":     "Renamed",
			"location": replacementDir,
			"env":      map[string]string{},
		},
		http.StatusBadRequest,
	)
	if !strings.Contains(response["error"], "仓库地址创建后不可修改") {
		t.Fatalf("unexpected location update error: %q", response["error"])
	}

	stored, err := service.store.publicRepository(repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Location != originalDir || stored.Name != "Original" {
		t.Fatalf("repository changed after rejected update: %+v", stored)
	}
}

func TestCreateRepositoryReturnsExistingRepositoryForConfirmation(t *testing.T) {
	service, _, server := newTestApp(t)
	defer server.Close()
	baseURL := server.URL + "/apps/mdesk.backup.restic"
	repositoryDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(repositoryDir, ".fake-initialized"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}

	created := doJSON[createRepositoryResponse](t, http.MethodPost, baseURL+"/api/repositories", map[string]any{
		"name":     "Existing repository",
		"location": repositoryDir,
		"password": "correct-password",
		"env":      map[string]string{},
	}, http.StatusAccepted)
	if !created.ExistingRepository {
		t.Fatal("existing repository was not reported to the UI")
	}
	if created.Job != nil {
		t.Fatalf("existing repository unexpectedly started an init job: %+v", created.Job)
	}
	if fileExists(filepath.Join(repositoryDir, ".fake-init-called")) {
		t.Fatal("existing repository was initialized again")
	}
	if repositories := service.store.publicRepositories(); len(repositories) != 1 {
		t.Fatalf("saved repository count = %d, want 1", len(repositories))
	}
}

func TestCreateRepositorySupportsExistingPasswordlessRepository(t *testing.T) {
	service, _, server := newTestApp(t)
	defer server.Close()
	baseURL := server.URL + "/apps/mdesk.backup.restic"
	repositoryDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(repositoryDir, ".fake-initialized"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}

	created := doJSON[createRepositoryResponse](t, http.MethodPost, baseURL+"/api/repositories", map[string]any{
		"name":         "Existing passwordless repository",
		"location":     repositoryDir,
		"passwordless": true,
		"env":          map[string]string{},
	}, http.StatusAccepted)
	if !created.ExistingRepository || !created.Repository.Passwordless || created.Job != nil {
		t.Fatalf("unexpected passwordless existing repository response: %+v", created)
	}
	passwordFiles, err := filepath.Glob(filepath.Join(service.dataDir, "passwords", "*.key"))
	if err != nil {
		t.Fatal(err)
	}
	if len(passwordFiles) != 0 {
		t.Fatalf("passwordless repository created password files: %v", passwordFiles)
	}
}

func TestCreateRepositoryReportsWrongRepositoryPasswordAndCleansTemporaryConfig(t *testing.T) {
	service, _, server := newTestApp(t)
	defer server.Close()
	baseURL := server.URL + "/apps/mdesk.backup.restic"
	repositoryDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(repositoryDir, ".fake-wrong-password"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}

	failure := doJSON[map[string]any](t, http.MethodPost, baseURL+"/api/repositories", map[string]any{
		"name":     "Wrong password",
		"location": repositoryDir,
		"password": "wrong-password",
		"env":      map[string]string{},
	}, http.StatusBadRequest)
	message := fmt.Sprint(failure["error"])
	if !strings.Contains(message, "已有 Restic 仓库") || !strings.Contains(message, "仓库密码不正确") {
		t.Fatalf("unexpected wrong password error: %q", message)
	}
	if repositories := service.store.publicRepositories(); len(repositories) != 0 {
		t.Fatalf("wrong password left repository configuration: %+v", repositories)
	}
	passwordFiles, err := filepath.Glob(filepath.Join(service.dataDir, "passwords", "*.key"))
	if err != nil {
		t.Fatal(err)
	}
	if len(passwordFiles) != 0 {
		t.Fatalf("wrong password left password files: %v", passwordFiles)
	}
	if fileExists(filepath.Join(repositoryDir, ".fake-init-called")) {
		t.Fatal("wrong repository password triggered init")
	}
}

func TestCreateRepositoryDoesNotInitializeAfterConnectionFailure(t *testing.T) {
	service, _, server := newTestApp(t)
	defer server.Close()
	baseURL := server.URL + "/apps/mdesk.backup.restic"
	repositoryDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(repositoryDir, ".fake-connection-error"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}

	failure := doJSON[map[string]any](t, http.MethodPost, baseURL+"/api/repositories", map[string]any{
		"name":     "Connection failure",
		"location": repositoryDir,
		"password": "repository-password",
		"env":      map[string]string{},
	}, http.StatusBadGateway)
	if message := fmt.Sprint(failure["error"]); !strings.Contains(message, "connect to host") {
		t.Fatalf("unexpected connection failure: %q", message)
	}
	if repositories := service.store.publicRepositories(); len(repositories) != 0 {
		t.Fatalf("connection failure left repository configuration: %+v", repositories)
	}
	if fileExists(filepath.Join(repositoryDir, ".fake-init-called")) {
		t.Fatal("connection failure triggered init")
	}
}

func TestRestoreRejectsMutuallyExclusiveFilters(t *testing.T) {
	service, _, server := newTestApp(t)
	defer server.Close()
	repo, err := service.store.createRepository(
		"Restore filters",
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

	_, err = service.queueRestore(repo.ID, restoreRequest{
		Snapshot: "abcdef12",
		Target:   filepath.Join(t.TempDir(), "restore"),
		Include:  []string{filepath.Join(t.TempDir(), "keep.txt")},
		Exclude:  []string{"*.tmp"},
	})
	if err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
		t.Fatalf("expected mutually exclusive restore filter error, got %v", err)
	}
	if jobs := service.jobs.list(); len(jobs) != 0 {
		t.Fatalf("invalid restore request created a job: %+v", jobs)
	}
}

func TestPasswordlessRepositoryLifecycleAPI(t *testing.T) {
	service, _, server := newTestApp(t)
	defer server.Close()
	baseURL := server.URL + "/apps/mdesk.backup.restic"

	sourceDir := filepath.Join(t.TempDir(), "source-passwordless")
	if err := os.MkdirAll(sourceDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "hello.txt"), []byte("no password"), 0o600); err != nil {
		t.Fatal(err)
	}
	repositoryDir := filepath.Join(t.TempDir(), "repository-passwordless")
	if err := os.MkdirAll(repositoryDir, 0o700); err != nil {
		t.Fatal(err)
	}

	created := doJSON[createRepositoryResponse](t, http.MethodPost, baseURL+"/api/repositories", map[string]any{
		"name":         "No password",
		"location":     repositoryDir,
		"passwordless": true,
		"env":          map[string]string{},
	}, http.StatusAccepted)
	if !created.Repository.Passwordless {
		t.Fatal("expected passwordless repository")
	}
	if created.Job == nil {
		t.Fatal("expected repository initialization job")
	}
	waitForJob(t, baseURL, created.Job.ID, jobSuccess)

	repo, err := service.store.repository(created.Repository.ID)
	if err != nil {
		t.Fatal(err)
	}
	if repo.PasswordPath != "" {
		t.Fatalf("passwordless repository unexpectedly has password file %q", repo.PasswordPath)
	}

	backup := doJSON[jobView](t, http.MethodPost,
		baseURL+"/api/repositories/"+created.Repository.ID+"/backup",
		map[string]any{"paths": []string{sourceDir}},
		http.StatusAccepted)
	waitForJob(t, baseURL, backup.ID, jobSuccess)

	repositoryAfterBackup := doJSON[repositoryView](
		t,
		http.MethodGet,
		baseURL+"/api/repositories/"+created.Repository.ID,
		nil,
		http.StatusOK,
	)
	if repositoryAfterBackup.LastBackupConfig == nil {
		t.Fatal("passwordless backup configuration was not saved")
	}
	if host := repositoryAfterBackup.LastBackupConfig.Host; host != service.store.defaultHost() {
		t.Fatalf("effective backup host = %q, want %q", host, service.store.defaultHost())
	}
}

func TestSFTPRepositoryCommandOptions(t *testing.T) {
	dataDir := t.TempDir()
	store, err := openStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	keyDir := filepath.Join(t.TempDir(), "key folder")
	if err := os.MkdirAll(keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(keyDir, "id_ed25519")
	if err := os.WriteFile(keyPath, []byte("test key"), 0o600); err != nil {
		t.Fatal(err)
	}

	repo, err := store.createRepository(
		"Remote",
		"sftp:backup@example.test:/srv/restic",
		"repository-password",
		false,
		nil,
		&sftpRecord{
			Port:             2222,
			IdentityFile:     keyPath,
			AcceptNewHostKey: true,
		},
		"",
	)
	if err != nil {
		t.Fatal(err)
	}
	if repo.SFTP == nil || repo.SFTP.Port != 2222 || repo.SFTP.IdentityFile != keyPath {
		t.Fatalf("unexpected SFTP settings: %+v", repo.SFTP)
	}

	knownHostsPath := filepath.Join(dataDir, "ssh", "known_hosts")
	args := repositoryCommandArgs(repo, knownHostsPath)
	option := flagValue(args, "--option")
	for _, expected := range []string{
		"BatchMode=yes",
		"ConnectTimeout=15",
		"UserKnownHostsFile=" + knownHostsPath,
		"StrictHostKeyChecking=accept-new",
		"-p 2222",
		"-i '",
	} {
		if !strings.Contains(option, expected) {
			t.Fatalf("SFTP option %q does not contain %q", option, expected)
		}
	}
	assertSFTPArgsRemainIntact(t, option)
}

func TestSFTPRepositoryRejectsZeroPort(t *testing.T) {
	store, err := openStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.createRepository(
		"Invalid port",
		"sftp:backup@example.test:/srv/restic",
		"repository-password",
		false,
		nil,
		&sftpRecord{Port: 0, AuthMode: "agent"},
		"",
	)
	if err == nil || !strings.Contains(err.Error(), "between 1 and 65535") {
		t.Fatalf("expected invalid SFTP port error, got %v", err)
	}
}

func TestLegacySFTPPortDefaultsTo22(t *testing.T) {
	dataDir := t.TempDir()
	config := persistedConfig{
		Schema:      1,
		DefaultHost: "test-host",
		Repositories: []repositoryRecord{
			{
				ID:        "legacy-repository",
				Name:      "Legacy",
				Location:  "sftp:backup@example.test:/srv/restic",
				SFTP:      &sftpRecord{AuthMode: "agent"},
				CreatedAt: time.Now().UTC(),
			},
		},
	}
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "config.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := openStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	view, err := store.publicRepository("legacy-repository")
	if err != nil {
		t.Fatal(err)
	}
	if view.SFTP == nil || view.SFTP.Port != 22 {
		t.Fatalf("legacy SFTP port was not normalized: %+v", view.SFTP)
	}
}

func TestSFTPPasswordAuthenticationCommandOptions(t *testing.T) {
	store, err := openStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const sshPassword = "ssh-password-not-for-command-line"
	repo, err := store.createRepository(
		"Password SFTP",
		"sftp:backup@example.test:/srv/restic",
		"repository-password",
		false,
		nil,
		&sftpRecord{
			Port:             22,
			AuthMode:         "password",
			AcceptNewHostKey: true,
		},
		sshPassword,
	)
	if err != nil {
		t.Fatal(err)
	}
	if repo.SSHPassword != sshPassword {
		t.Fatal("SSH password was not stored for password authentication")
	}

	knownHostsPath := filepath.Join(t.TempDir(), "ssh", "known_hosts")
	args := repositoryCommandArgs(repo, knownHostsPath)
	option := flagValue(args, "--option")
	for _, expected := range []string{
		"BatchMode=no",
		"PreferredAuthentications=password",
		"NumberOfPasswordPrompts=1",
		"UserKnownHostsFile=" + knownHostsPath,
		"StrictHostKeyChecking=accept-new",
		"-p 22",
	} {
		if !strings.Contains(option, expected) {
			t.Fatalf("SFTP option %q does not contain %q", option, expected)
		}
	}
	assertSFTPArgsRemainIntact(t, option)
	if strings.Contains(option, "BatchMode=yes") {
		t.Fatalf("password authentication must not enable SSH batch mode: %q", option)
	}
	if strings.Contains(strings.Join(args, "\x00"), sshPassword) {
		t.Fatal("SSH password must not appear in restic command arguments")
	}
}

func assertSFTPArgsRemainIntact(t *testing.T, option string) {
	t.Helper()
	if strings.Contains(option, ",") {
		t.Fatalf("SFTP arguments must not contain commas because restic splits them: %q", option)
	}
}

func TestSFTPAgentAuthenticationUsesBatchMode(t *testing.T) {
	store, err := openStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo, err := store.createRepository(
		"Agent SFTP",
		"sftp:backup@example.test:/srv/restic",
		"repository-password",
		false,
		nil,
		&sftpRecord{Port: 22, AuthMode: "agent"},
		"",
	)
	if err != nil {
		t.Fatal(err)
	}
	option := flagValue(
		repositoryCommandArgs(repo, filepath.Join(t.TempDir(), "ssh", "known_hosts")),
		"--option",
	)
	if !strings.Contains(option, "BatchMode=yes") {
		t.Fatalf("agent authentication should use batch mode: %q", option)
	}
	if strings.Contains(option, "PreferredAuthentications=password") {
		t.Fatalf("agent authentication must not force password auth: %q", option)
	}
}

func TestResticClientPreparesManagedKnownHosts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ssh", "known_hosts")
	client := &resticClient{knownHostsPath: path}
	if err := client.prepareKnownHosts(); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("known_hosts is not a regular file: %s", info.Mode())
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("known_hosts mode = %04o, want 0600", info.Mode().Perm())
	}
	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("known_hosts directory mode = %04o, want 0700", dirInfo.Mode().Perm())
	}
}

func TestSSHAskpassHelperOutputsStoredPassword(t *testing.T) {
	const sshPassword = "test ssh password"
	env, cleanup, err := prepareSSHAskpass(repository{
		repositoryRecord: repositoryRecord{
			SFTP: &sftpRecord{AuthMode: "password"},
		},
		SSHPassword: sshPassword,
	})
	if err != nil {
		t.Fatal(err)
	}
	secretPath := env[sshAskpassFileEnv]
	defer func() {
		cleanup()
		if fileExists(secretPath) {
			t.Fatal("temporary SSH askpass secret was not removed")
		}
	}()
	if secretPath == "" {
		t.Fatal("SSH askpass secret path was not prepared")
	}

	command := exec.Command(os.Args[0])
	command.Env = append(os.Environ(),
		sshAskpassModeEnv+"=1",
		sshAskpassFileEnv+"="+secretPath,
	)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("run SSH askpass helper: %v: %s", err, output)
	}
	if strings.TrimSpace(string(output)) != sshPassword {
		t.Fatalf("askpass output = %q, want stored password", strings.TrimSpace(string(output)))
	}
}

func TestRepositoryAPIProtectsAndUpdatesSSHPassword(t *testing.T) {
	service, _, server := newTestApp(t)
	defer server.Close()
	const sshPassword = "api-ssh-password"
	repo, err := service.store.createRepository(
		"Remote",
		"sftp:backup@example.test:/srv/restic",
		"",
		true,
		nil,
		&sftpRecord{Port: 22, AuthMode: "password", AcceptNewHostKey: true},
		sshPassword,
	)
	if err != nil {
		t.Fatal(err)
	}
	baseURL := server.URL + "/apps/mdesk.backup.restic"

	response, err := http.Get(baseURL + "/api/repositories/" + repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	var raw bytes.Buffer
	_, readErr := raw.ReadFrom(response.Body)
	response.Body.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET repository status = %d, body = %s", response.StatusCode, raw.String())
	}
	if strings.Contains(raw.String(), sshPassword) || strings.Contains(raw.String(), "sshPassword") {
		t.Fatalf("repository API leaked SSH password data: %s", raw.String())
	}
	var view repositoryView
	if err := json.Unmarshal(raw.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.SFTP == nil || view.SFTP.AuthMode != "password" || !view.SFTP.HasPassword {
		t.Fatalf("unexpected SFTP password view: %+v", view.SFTP)
	}

	update := map[string]any{
		"name":        "Remote Edited",
		"location":    repo.Location,
		"env":         map[string]string{},
		"sftp":        map[string]any{"port": 22, "authMode": "password", "acceptNewHostKey": true},
		"sshPassword": "",
	}
	updated := doJSON[repositoryView](t, http.MethodPut, baseURL+"/api/repositories/"+repo.ID, update, http.StatusOK)
	if updated.SFTP == nil || !updated.SFTP.HasPassword {
		t.Fatal("an empty password edit should preserve the existing SSH password")
	}
	stored, err := service.store.repository(repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.SSHPassword != sshPassword {
		t.Fatal("existing SSH password was not preserved")
	}

	update["sftp"] = map[string]any{"port": 22, "authMode": "agent", "acceptNewHostKey": true}
	updated = doJSON[repositoryView](t, http.MethodPut, baseURL+"/api/repositories/"+repo.ID, update, http.StatusOK)
	if updated.SFTP == nil || updated.SFTP.HasPassword {
		t.Fatal("switching to agent authentication should clear the saved SSH password")
	}
	stored, err = service.store.repository(repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.SSHPassword != "" {
		t.Fatal("saved SSH password was not cleared after switching authentication mode")
	}
}

func TestRepositoryConnectionTestAPI(t *testing.T) {
	service, _, server := newTestApp(t)
	defer server.Close()
	const sshPassword = "connection-test-ssh-password"
	repo, err := service.store.createRepository(
		"Remote test",
		"sftp:backup@example.test:/srv/restic",
		"",
		true,
		nil,
		&sftpRecord{Port: 2222, AuthMode: "password", AcceptNewHostKey: true},
		sshPassword,
	)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(
		http.MethodPost,
		server.URL+"/apps/mdesk.backup.restic/api/repositories/"+repo.ID+"/test",
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	var raw bytes.Buffer
	_, readErr := raw.ReadFrom(response.Body)
	response.Body.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("connection test status = %d, body = %s", response.StatusCode, raw.String())
	}
	if strings.Contains(raw.String(), sshPassword) {
		t.Fatal("connection test response leaked the SSH password")
	}
	var result repositoryTestResponse
	if err := json.Unmarshal(raw.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Status != "ok" || result.Endpoint != "backup@example.test:2222" ||
		result.Port != 2222 || result.SFTPPath != "/srv/restic" || result.AuthMode != "password" {
		t.Fatalf("unexpected connection test response: %+v", result)
	}
}

func TestRepositoryConnectionTestReportsUninitialized(t *testing.T) {
	service, _, server := newTestApp(t)
	defer server.Close()
	baseURL := server.URL + "/apps/mdesk.backup.restic"
	repositoryDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(repositoryDir, ".fake-uninitialized"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	repo, err := service.store.createRepository(
		"Uninitialized",
		repositoryDir,
		"repository-password",
		false,
		nil,
		nil,
		"",
	)
	if err != nil {
		t.Fatal(err)
	}

	result := doJSON[repositoryTestResponse](
		t,
		http.MethodPost,
		baseURL+"/api/repositories/"+repo.ID+"/test",
		nil,
		http.StatusOK,
	)
	if result.Status != "uninitialized" {
		t.Fatalf("connection test status = %q, want uninitialized", result.Status)
	}

	job := doJSON[jobView](
		t,
		http.MethodPost,
		baseURL+"/api/repositories/"+repo.ID+"/init",
		nil,
		http.StatusAccepted,
	)
	waitForJob(t, baseURL, job.ID, jobSuccess)

	result = doJSON[repositoryTestResponse](
		t,
		http.MethodPost,
		baseURL+"/api/repositories/"+repo.ID+"/test",
		nil,
		http.StatusOK,
	)
	if result.Status != "ok" {
		t.Fatalf("connection test status after init = %q, want ok", result.Status)
	}
}

func TestSFTPCommandErrorIncludesConfiguredEndpoint(t *testing.T) {
	err := repositoryCommandError(repository{
		repositoryRecord: repositoryRecord{
			Location: "sftp:backup@example.test:/srv/restic",
			SFTP:     &sftpRecord{Port: 2222, AuthMode: "agent"},
		},
	}, errors.New("permission denied"))
	if err == nil || !strings.Contains(err.Error(), "SSH backup@example.test:2222:") {
		t.Fatalf("command error does not include SFTP endpoint: %v", err)
	}
}

func TestSFTPRepositoryRejectsLocalLocationOptions(t *testing.T) {
	store, err := openStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.createRepository(
		"Wrong backend",
		filepath.Join(t.TempDir(), "repository"),
		"repository-password",
		false,
		nil,
		&sftpRecord{Port: 22},
		"",
	)
	if err == nil || !strings.Contains(err.Error(), "require an sftp") {
		t.Fatalf("expected backend mismatch error, got %v", err)
	}
}

func TestPartialBackupUsesPartialStatus(t *testing.T) {
	service, _, server := newTestApp(t)
	defer server.Close()
	repoDir := filepath.Join(t.TempDir(), "repo-partial")
	sourceDir := filepath.Join(t.TempDir(), "source-partial")
	if err := os.MkdirAll(repoDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sourceDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, ".fake-partial"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	create, err := service.store.createRepository("Partial", repoDir, "password", false, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	job, err := service.queueBackup(create.ID, backupRequest{Paths: []string{sourceDir}})
	if err != nil {
		t.Fatal(err)
	}
	finished := waitForJobInManager(t, service.jobs, job.ID)
	if finished.Status != jobPartial || finished.Warning == "" {
		t.Fatalf("expected partial warning job, got %+v", finished)
	}
}

func TestJobCancellation(t *testing.T) {
	service, _, server := newTestApp(t)
	defer server.Close()
	repoDir := filepath.Join(t.TempDir(), "repo-cancel")
	sourceDir := filepath.Join(t.TempDir(), "source-cancel")
	if err := os.MkdirAll(repoDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sourceDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, ".fake-sleep"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	create, err := service.store.createRepository("Cancel", repoDir, "password", false, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	job, err := service.queueBackup(create.ID, backupRequest{Paths: []string{sourceDir}})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		current, getErr := service.jobs.get(job.ID)
		if getErr == nil && current.Status == jobRunning {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := service.jobs.cancel(job.ID); err != nil {
		t.Fatal(err)
	}
	finished := waitForJobInManager(t, service.jobs, job.ID)
	if finished.Status != jobCancelled {
		t.Fatalf("expected cancelled job, got %+v", finished)
	}
}

func TestRepositoryBusyRejectsSecondJob(t *testing.T) {
	service, _, server := newTestApp(t)
	defer server.Close()
	repoDir := filepath.Join(t.TempDir(), "repo-busy")
	sourceDir := filepath.Join(t.TempDir(), "source-busy")
	if err := os.MkdirAll(repoDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sourceDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, ".fake-sleep"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	create, err := service.store.createRepository("Busy", repoDir, "password", false, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.queueBackup(create.ID, backupRequest{Paths: []string{sourceDir}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.queueBackup(create.ID, backupRequest{Paths: []string{sourceDir}})
	if err == nil || !strings.Contains(err.Error(), "already has a running job") {
		t.Fatalf("expected busy error, got %v", err)
	}
	if _, err := service.jobs.cancel(first.ID); err != nil {
		t.Fatal(err)
	}
	finished := waitForJobInManager(t, service.jobs, first.ID)
	if finished.Status != jobCancelled {
		t.Fatalf("expected cancelled job, got %+v", finished)
	}
}

func TestJobHistoryMarksInterruptedJobsStopped(t *testing.T) {
	dataDir := t.TempDir()
	now := time.Now().UTC()
	data, err := json.Marshal(persistedJobs{
		Schema: 1,
		Jobs: []*jobState{{
			ID:           "abc123",
			RepositoryID: "repo123",
			Action:       "backup",
			Status:       jobRunning,
			CreatedAt:    now,
			StartedAt:    &now,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "jobs.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	manager, err := newJobManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	job, err := manager.get("abc123")
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != jobFailed || !strings.Contains(job.Error, "stopped") {
		t.Fatalf("unexpected recovered job: %+v", job)
	}
	if ids := manager.interruptedRepositoryIDs(); len(ids) != 1 || ids[0] != "repo123" {
		t.Fatalf("unexpected interrupted repository list: %v", ids)
	}
}

func TestServiceSafelyUnlocksRepositoriesAfterInterruptedJob(t *testing.T) {
	dataDir := t.TempDir()
	repositoryDir := filepath.Join(t.TempDir(), "interrupted-repository")
	if err := os.MkdirAll(repositoryDir, 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := openStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := store.createRepository(
		"Interrupted",
		repositoryDir,
		"repository-password",
		false,
		nil,
		nil,
		"",
	)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	data, err := json.Marshal(persistedJobs{
		Schema: 1,
		Jobs: []*jobState{{
			ID:           "interrupted1",
			RepositoryID: repo.ID,
			Action:       "backup",
			Status:       jobRunning,
			CreatedAt:    now,
			StartedAt:    &now,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "jobs.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	jobs, err := newJobManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	svc := &service{
		store: store,
		jobs:  jobs,
		restic: &resticClient{
			path:      executable,
			cacheRoot: filepath.Join(dataDir, "cache"),
		},
	}
	svc.recoverInterruptedRepositories(context.Background())
	if !fileExists(filepath.Join(repositoryDir, ".fake-unlock-called")) {
		t.Fatal("interrupted repository was not safely unlocked")
	}
}

func TestResticIntegration(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("workspace integration binary is prepared for Windows")
	}
	resticPath := filepath.Join("..", ".test-tools", "restic.exe")
	if !fileExists(resticPath) {
		t.Skip("run scripts/prepare-test-tools.ps1 to install the test restic binary")
	}
	service, _, server := newTestAppWithRestic(t, resticPath)
	defer server.Close()
	baseURL := server.URL + "/apps/mdesk.backup.restic"

	sourceDir := filepath.Join(t.TempDir(), "real-source")
	if err := os.MkdirAll(filepath.Join(sourceDir, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "nested", "data.txt"), []byte("real restic"), 0o600); err != nil {
		t.Fatal(err)
	}
	repositoryDir := filepath.Join(t.TempDir(), "real-repository")
	if err := os.MkdirAll(repositoryDir, 0o700); err != nil {
		t.Fatal(err)
	}

	created := doJSON[createRepositoryResponse](t, http.MethodPost, baseURL+"/api/repositories", map[string]any{
		"name":     "Real restic",
		"location": repositoryDir,
		"password": "integration-password",
		"env":      map[string]string{},
	}, http.StatusAccepted)
	if created.Job == nil {
		t.Fatal("expected repository initialization job")
	}
	waitForJobLong(t, baseURL, created.Job.ID, jobSuccess, 90*time.Second)
	annotation, err := os.ReadFile(filepath.Join(repositoryDir, repositoryAnnotationFilename))
	if err != nil {
		t.Fatalf("read repository description after real init: %v", err)
	}
	if !strings.Contains(string(annotation), "作  者：米恋泥") ||
		!strings.Contains(string(annotation), "创建应用：Restic Backup test") {
		t.Fatalf("unexpected repository description after real init:\n%s", annotation)
	}

	backup := doJSON[jobView](t, http.MethodPost,
		baseURL+"/api/repositories/"+created.Repository.ID+"/backup",
		map[string]any{"paths": []string{sourceDir}, "tags": []string{"integration"}},
		http.StatusAccepted)
	waitForJobLong(t, baseURL, backup.ID, jobSuccess, 90*time.Second)

	snapshots := doJSON[struct {
		Snapshots []map[string]any `json:"snapshots"`
	}](t, http.MethodGet, baseURL+"/api/repositories/"+created.Repository.ID+"/snapshots", nil, http.StatusOK)
	if len(snapshots.Snapshots) != 1 {
		t.Fatalf("expected one real snapshot, got %d", len(snapshots.Snapshots))
	}
	snapshotID := stringValue(snapshots.Snapshots[0]["short_id"])
	restoreTarget := filepath.Join(t.TempDir(), "real-restore")
	restore := doJSON[jobView](t, http.MethodPost, baseURL+"/api/repositories/"+created.Repository.ID+"/restore",
		map[string]any{"snapshot": snapshotID, "target": restoreTarget}, http.StatusAccepted)
	waitForJobLong(t, baseURL, restore.ID, jobSuccess, 90*time.Second)
	restoredFile := ""
	if err := filepath.WalkDir(restoreTarget, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() && entry.Name() == "data.txt" {
			restoredFile = path
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if restoredFile == "" {
		t.Fatalf("restored file not found below %s", restoreTarget)
	}
	wantRestoredFile := filepath.Join(restoreTarget, "real-source", "nested", "data.txt")
	if filepath.Clean(restoredFile) != filepath.Clean(wantRestoredFile) {
		t.Fatalf("restored file = %q, want %q", restoredFile, wantRestoredFile)
	}

	includeTarget := filepath.Join(t.TempDir(), "real-include-restore")
	includeRestore := doJSON[jobView](
		t,
		http.MethodPost,
		baseURL+"/api/repositories/"+created.Repository.ID+"/restore",
		map[string]any{
			"snapshot": snapshotID,
			"target":   includeTarget,
			"include":  []string{filepath.Join(sourceDir, "nested", "data.txt")},
		},
		http.StatusAccepted,
	)
	waitForJobLong(t, baseURL, includeRestore.ID, jobSuccess, 90*time.Second)
	wantIncludeFile := filepath.Join(
		includeTarget,
		"real-source",
		"nested",
		"data.txt",
	)
	includeData, err := os.ReadFile(wantIncludeFile)
	if err != nil {
		t.Fatalf("relative include restore did not create %s: %v", wantIncludeFile, err)
	}
	if string(includeData) != "real restic" {
		t.Fatalf("included restore content = %q", includeData)
	}

	check := doJSON[jobView](t, http.MethodPost, baseURL+"/api/repositories/"+created.Repository.ID+"/check",
		map[string]any{"readDataPercent": 0}, http.StatusAccepted)
	waitForJobLong(t, baseURL, check.ID, jobSuccess, 90*time.Second)

	forget := doJSON[jobView](t, http.MethodPost, baseURL+"/api/repositories/"+created.Repository.ID+"/forget",
		map[string]any{"mode": "last", "amount": 2, "prune": true}, http.StatusAccepted)
	waitForJobLong(t, baseURL, forget.ID, jobSuccess, 90*time.Second)
	_ = service
}

func TestSelectCleanupSnapshots(t *testing.T) {
	now := time.Date(2026, time.November, 28, 12, 0, 0, 0, time.UTC)
	snapshots := []cleanupSnapshot{
		{ID: "11111111", Time: now.Add(-24 * time.Hour)},
		{ID: "22222222", Time: now.Add(-10 * 24 * time.Hour)},
		{ID: "33333333", Time: now.Add(-11 * 24 * time.Hour)},
		{ID: "44444444", Time: now.AddDate(0, -1, 0)},
		{ID: "55555555", Time: now.AddDate(-1, 0, 0)},
	}
	tests := []struct {
		name   string
		mode   string
		amount int
		want   []string
	}{
		{
			name:   "keep newest by count",
			mode:   "last",
			amount: 2,
			want:   []string{"33333333", "44444444", "55555555"},
		},
		{
			name:   "strictly older than day cutoff",
			mode:   "days",
			amount: 10,
			want:   []string{"33333333", "44444444", "55555555"},
		},
		{
			name:   "older than two weeks",
			mode:   "weeks",
			amount: 2,
			want:   []string{"44444444", "55555555"},
		},
		{
			name:   "older than one month",
			mode:   "months",
			amount: 1,
			want:   []string{"55555555"},
		},
		{
			name:   "older than one year",
			mode:   "years",
			amount: 1,
			want:   []string{},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			selected, err := selectCleanupSnapshots(snapshots, test.mode, test.amount, now)
			if err != nil {
				t.Fatal(err)
			}
			got := make([]string, 0, len(selected))
			for _, snapshot := range selected {
				got = append(got, snapshot.ID)
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("selected IDs = %v, want %v", got, test.want)
			}
		})
	}
}

func TestStoreListsRepositoriesAndTasksNewestFirst(t *testing.T) {
	now := time.Now().UTC()
	s := &store{
		config: persistedConfig{
			Repositories: []repositoryRecord{
				{ID: "older-repository", CreatedAt: now.Add(-time.Hour)},
				{ID: "newer-repository", CreatedAt: now},
			},
			Tasks: []backupTaskRecord{
				{
					ID:           "older-task",
					RepositoryID: "newer-repository",
					CreatedAt:    now.Add(-time.Hour),
				},
				{
					ID:           "newer-task",
					RepositoryID: "newer-repository",
					CreatedAt:    now,
				},
			},
		},
	}

	repositories := s.listRepositories()
	if len(repositories) != 2 || repositories[0].ID != "newer-repository" {
		t.Fatalf("repositories are not newest first: %+v", repositories)
	}

	tasks, err := s.listTasks("newer-repository")
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 2 || tasks[0].ID != "newer-task" {
		t.Fatalf("tasks are not newest first: %+v", tasks)
	}
}

func newTestApp(t *testing.T) (*service, http.Handler, *httptest.Server) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return newTestAppWithRestic(t, executable)
}

func newTestAppWithRestic(t *testing.T, resticPath string) (*service, http.Handler, *httptest.Server) {
	t.Helper()
	dataDir := t.TempDir()
	publicDir := filepath.Join(t.TempDir(), "public")
	if err := os.MkdirAll(filepath.Join(publicDir, "assets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(publicDir, "index.html"), []byte("<!doctype html><title>Restic Backup</title>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(publicDir, "assets", "app.js"), []byte("console.log('app')"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := openStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := newJobManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	svc := &service{
		version:       "test",
		resticPath:    resticPath,
		resticVersion: "restic test",
		dataDir:       dataDir,
		store:         store,
		jobs:          jobs,
		restic:        &resticClient{path: resticPath, cacheRoot: filepath.Join(dataDir, "cache")},
		httpClient:    &http.Client{Timeout: 5 * time.Second},
		healthCache:   map[string]healthCheckCache{},
	}
	handler, err := newHandler(publicDir, "/apps/mdesk.backup.restic", svc)
	if err != nil {
		t.Fatal(err)
	}
	return svc, handler, httptest.NewServer(handler)
}

func doJSON[T any](t *testing.T, method, url string, body any, expectedStatus int) T {
	t.Helper()
	var reader *bytes.Reader
	if body == nil {
		reader = bytes.NewReader(nil)
	} else {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(data)
	}
	request, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != expectedStatus {
		var failure map[string]any
		_ = json.NewDecoder(response.Body).Decode(&failure)
		t.Fatalf("%s %s status = %d, body = %v", method, url, response.StatusCode, failure)
	}
	var result T
	if response.StatusCode != http.StatusNoContent {
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
	}
	return result
}

func waitForJob(t *testing.T, baseURL, id, status string) jobView {
	t.Helper()
	return waitForJobAtURL(t, baseURL, id, status, 8*time.Second)
}

func waitForJobLong(t *testing.T, baseURL, id, status string, timeout time.Duration) jobView {
	t.Helper()
	return waitForJobAtURL(t, baseURL, id, status, timeout)
}

func waitForJobAtURL(t *testing.T, baseURL, id, status string, timeout time.Duration) jobView {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		job := doJSON[jobView](t, http.MethodGet, baseURL+"/api/jobs/"+id, nil, http.StatusOK)
		if job.Status == status {
			return job
		}
		if job.Status == jobFailed || job.Status == jobCancelled || job.Status == jobPartial {
			t.Fatalf("job ended as %s: %+v", job.Status, job)
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("job %s did not reach %s", id, status)
	return jobView{}
}

func waitForJobInManager(t *testing.T, manager *jobManager, id string) jobView {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		job, err := manager.get(id)
		if err != nil {
			t.Fatal(err)
		}
		if isTerminalJobStatus(job.Status) {
			return job
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("job %s did not finish", id)
	return jobView{}
}

func waitForTaskStatus(
	t *testing.T,
	baseURL,
	repositoryID,
	taskID,
	status string,
	previousRunAt *time.Time,
) backupTaskRecord {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		tasks := doJSON[struct {
			Tasks []backupTaskRecord `json:"tasks"`
		}](
			t,
			http.MethodGet,
			baseURL+"/api/repositories/"+repositoryID+"/tasks",
			nil,
			http.StatusOK,
		).Tasks
		for _, task := range tasks {
			if task.ID != taskID || task.LastStatus != status {
				continue
			}
			if previousRunAt == nil ||
				(task.LastRunAt != nil && task.LastRunAt.After(*previousRunAt)) {
				return task
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("task %s did not reach status %s", taskID, status)
	return backupTaskRecord{}
}

func makeTaskDue(
	t *testing.T,
	store *store,
	repositoryID,
	taskID string,
	due time.Time,
) {
	t.Helper()
	store.mu.Lock()
	defer store.mu.Unlock()
	for index := range store.config.Tasks {
		task := &store.config.Tasks[index]
		if task.ID != taskID || task.RepositoryID != repositoryID {
			continue
		}
		utc := due.UTC()
		task.NextRunAt = &utc
		if err := store.saveConfigLocked(); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatalf("task %s was not found", taskID)
}

func jobsForTask(manager *jobManager, taskID string) []jobView {
	result := make([]jobView, 0)
	for _, job := range manager.list() {
		if job.TaskID == taskID {
			result = append(result, job)
		}
	}
	return result
}

func waitForTaskJob(t *testing.T, manager *jobManager, taskID string) jobView {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		for _, job := range jobsForTask(manager, taskID) {
			if isTerminalJobStatus(job.Status) {
				return job
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("task %s did not start a job", taskID)
	return jobView{}
}

func isTerminalJobStatus(status string) bool {
	return status == jobSuccess ||
		status == jobPartial ||
		status == jobFailed ||
		status == jobCancelled
}

func waitForPath(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fileExists(path) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", path)
}

func boolPointer(value bool) *bool {
	return &value
}

func isFakeResticInvocation(args []string) bool {
	commands := map[string]struct{}{
		"version": {}, "init": {}, "backup": {}, "snapshots": {},
		"stats": {}, "restore": {}, "check": {}, "forget": {}, "prune": {},
		"cat": {}, "ls": {}, "dump": {}, "unlock": {},
	}
	for _, arg := range args {
		if _, ok := commands[arg]; ok {
			return true
		}
	}
	return false
}

func runFakeRestic(args []string) int {
	command := ""
	for _, arg := range args {
		switch arg {
		case "version", "init", "backup", "snapshots", "stats", "restore", "check", "forget", "prune", "cat", "ls", "dump", "unlock":
			command = arg
		}
		if command != "" {
			break
		}
	}
	if command == "version" {
		fmt.Println("restic 0.19.1 compiled with go1.25")
		return 0
	}
	repository := flagValue(args, "--repo")
	if repository == "" {
		fmt.Fprintln(os.Stderr, "fake restic: missing repository")
		return 2
	}
	passwordless := hasFlag(args, "--insecure-no-password")
	passwordFile := flagValue(args, "--password-file")
	if passwordless && passwordFile != "" {
		fmt.Fprintln(os.Stderr, "fake restic: passwordless repository received a password file")
		return 2
	}
	if !passwordless && passwordFile == "" {
		fmt.Fprintln(os.Stderr, "fake restic: protected repository is missing a password file")
		return 2
	}
	if fileExists(filepath.Join(repository, ".fake-capture-invocation")) {
		workingDir, _ := os.Getwd()
		payload := map[string]any{
			"workingDir": workingDir,
			"args":       append([]string(nil), args...),
			"paths":      fakeBackupPaths(args),
		}
		data, err := json.Marshal(payload)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		if err := os.WriteFile(
			filepath.Join(repository, ".fake-invocation.json"),
			data,
			0o600,
		); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
	}
	if fileExists(filepath.Join(repository, ".fake-concurrency-test")) {
		started := filepath.Join(repository, ".fake-"+command+"-started")
		if err := os.WriteFile(started, []byte("1"), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		if command == "forget" {
			release := filepath.Join(repository, ".fake-release-forget")
			deadline := time.Now().Add(5 * time.Second)
			for !fileExists(release) && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			if !fileExists(release) {
				fmt.Fprintln(os.Stderr, "fake restic: forget release timed out")
				return 2
			}
		}
	}
	if command == "init" {
		if fileExists(filepath.Join(repository, ".fake-fail-init")) {
			fmt.Fprintln(os.Stderr, "Fatal: could not create repository")
			return 1
		}
		if err := os.MkdirAll(repository, 0o700); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		if err := os.WriteFile(filepath.Join(repository, ".fake-init-called"), []byte("1"), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		_ = os.Remove(filepath.Join(repository, ".fake-uninitialized"))
		if err := os.WriteFile(filepath.Join(repository, ".fake-initialized"), []byte("1"), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		fmt.Println("created restic repository")
		return 0
	}
	if command == "unlock" {
		if err := os.WriteFile(filepath.Join(repository, ".fake-unlock-called"), []byte("1"), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		fmt.Println("removed stale locks")
		return 0
	}
	if fileExists(filepath.Join(repository, ".fake-sleep")) {
		time.Sleep(60 * time.Second)
	}
	switch command {
	case "backup":
		snapshotID := "abcdef1234567890"
		if !strings.HasPrefix(repository, "sftp:") {
			snapshots := readFakeSnapshots(repository)
			snapshotID = fmt.Sprintf("%016x", uint64(0xabcdef1200000000)+uint64(len(snapshots)+1))
			snapshot := map[string]any{
				"id":       snapshotID,
				"short_id": snapshotID[:8],
				"time": time.Date(2026, 11, 17, 12, 0, len(snapshots), 0, time.UTC).
					Format(time.RFC3339),
				"hostname": flagValue(args, "--host"),
				"paths":    fakeBackupAbsolutePaths(args),
				"tags":     flagValues(args, "--tag"),
			}
			snapshots = append(snapshots, snapshot)
			if err := writeFakeSnapshots(repository, snapshots); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 2
			}
		}
		fmt.Println(`{"message_type":"status","percent_done":0.1,"bytes_done":10,"total_bytes":100,"files_done":1,"total_files":3,"seconds_elapsed":0.1}`)
		fmt.Println(`{"message_type":"status","percent_done":0.75,"bytes_done":75,"total_bytes":100,"files_done":2,"total_files":3,"seconds_elapsed":0.5}`)
		fmt.Printf(
			"{\"message_type\":\"summary\",\"snapshot_id\":%q,\"files_new\":3,\"data_added\":100}\n",
			snapshotID,
		)
	case "snapshots":
		fmt.Fprintln(os.Stderr, "subprocess ssh: warning emitted before JSON output")
		snapshots := readFakeSnapshots(repository)
		selector := fakeSnapshotSelector(args)
		if len(snapshots) == 0 {
			snapshots = []map[string]any{{
				"id":       "abcdef1234567890",
				"short_id": "abcdef12",
				"time":     "2026-11-15T12:00:00Z",
				"hostname": "mdesk-test",
				"paths":    []any{"/tmp/source"},
				"tags":     []any{"e2e"},
			}}
		}
		requiredTags := flagValues(args, "--tag")
		filtered := make([]map[string]any, 0, len(snapshots))
		for _, snapshot := range snapshots {
			if fakeSnapshotMatchesSelector(snapshot, selector) &&
				fakeSnapshotHasTags(snapshot, requiredTags) {
				filtered = append(filtered, snapshot)
			}
		}
		if err := json.NewEncoder(os.Stdout).Encode(filtered); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
	case "ls":
		output, err := os.ReadFile(filepath.Join(repository, ".fake-ls-nodes.jsonl"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		if len(output) > 0 {
			if _, err := os.Stdout.Write(output); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 2
			}
			if !bytes.HasSuffix(output, []byte("\n")) {
				fmt.Fprintln(os.Stdout)
			}
		}
		if fileExists(filepath.Join(repository, ".fake-ls-malformed")) {
			fmt.Println("this is not valid JSON")
		}
	case "dump":
		if len(args) == 0 {
			fmt.Fprintln(os.Stderr, "fake restic: missing dump path")
			return 1
		}
		switch args[len(args)-1] {
		case "/vol1/1000/alpha file.txt":
			fmt.Print("downloaded snapshot file\n")
		default:
			fmt.Fprintln(os.Stderr, "fake restic: dump path not found")
			return 1
		}
	case "stats":
		fmt.Fprintln(os.Stderr, "subprocess ssh: warning emitted before JSON output")
		fmt.Print(`{
  "total_size": 4096,
  "total_file_count": 3,
  "snapshots_count": 1
}`)
	case "restore":
		target := flagValue(args, "--target")
		fmt.Println(`{"message_type":"status","percent_done":1,"bytes_done":100,"total_bytes":100,"files_done":3,"total_files":3}`)
		fmt.Println(`{"message_type":"summary","files_restored":3,"bytes_restored":100,"files_failed":0}`)
		if target != "" {
			_ = os.MkdirAll(target, 0o700)
		}
	case "check":
		fmt.Println("no errors were found")
	case "forget":
		if fileExists(filepath.Join(repository, ".fake-lock-once")) {
			_ = os.Remove(filepath.Join(repository, ".fake-lock-once"))
			fmt.Fprintln(os.Stderr, "repo already locked, waiting up to 0s for the lock")
			return 11
		}
		remove := map[string]struct{}{}
		for _, arg := range args {
			if validateSnapshotID(arg) == nil {
				remove[arg] = struct{}{}
			}
		}
		if len(remove) > 0 {
			snapshots := readFakeSnapshots(repository)
			kept := make([]map[string]any, 0, len(snapshots))
			for _, snapshot := range snapshots {
				if _, found := remove[stringValue(snapshot["id"])]; !found {
					kept = append(kept, snapshot)
				}
			}
			if err := writeFakeSnapshots(repository, kept); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 2
			}
		}
		fmt.Println("removed snapshots according to policy")
	case "prune":
		fmt.Println("repository prune complete")
	case "cat":
		if fileExists(filepath.Join(repository, ".fake-connection-error")) {
			fmt.Fprintln(os.Stderr, "ssh: connect to host 192.0.2.1 port 22: Connection refused")
			return 1
		}
		if fileExists(filepath.Join(repository, ".fake-wrong-password")) {
			fmt.Fprintln(os.Stderr, "Fatal: wrong password or no key found")
			return 1
		}
		if fileExists(filepath.Join(repository, ".fake-initialized")) ||
			strings.HasPrefix(repository, "sftp:") {
			fmt.Println(`{"version":2,"id":"0123456789abcdef","chunker_polynomial":"25b468838dcb75"}`)
			return 0
		}
		fmt.Fprintln(os.Stderr, "Fatal: repository does not exist: unable to open config file: Lstat config: file does not exist")
		return 10
	default:
		fmt.Fprintf(os.Stderr, "unknown fake command %q\n", command)
		return 2
	}
	if fileExists(filepath.Join(repository, ".fake-partial")) && command == "backup" {
		fmt.Fprintln(os.Stderr, "warning: one file could not be read")
		return 3
	}
	return 0
}

func flagValue(args []string, flag string) string {
	for index, arg := range args {
		if arg == flag && index+1 < len(args) {
			return args[index+1]
		}
		if strings.HasPrefix(arg, flag+"=") {
			return strings.TrimPrefix(arg, flag+"=")
		}
	}
	return ""
}

func hasFlag(args []string, flag string) bool {
	for _, arg := range args {
		if arg == flag {
			return true
		}
	}
	return false
}

func flagValues(args []string, flag string) []string {
	values := make([]string, 0)
	for index, arg := range args {
		if arg == flag && index+1 < len(args) {
			values = append(values, args[index+1])
			continue
		}
		if strings.HasPrefix(arg, flag+"=") {
			values = append(values, strings.TrimPrefix(arg, flag+"="))
		}
	}
	return values
}

func fakeBackupPaths(args []string) []string {
	for index, arg := range args {
		if arg == "--" && index+1 < len(args) {
			return append([]string(nil), args[index+1:]...)
		}
	}
	return []string{}
}

func fakeBackupAbsolutePaths(args []string) []string {
	paths := fakeBackupPaths(args)
	workingDir, err := os.Getwd()
	if err != nil {
		return paths
	}
	absolute := make([]string, 0, len(paths))
	for _, path := range paths {
		if filepath.IsAbs(path) {
			absolute = append(absolute, filepath.Clean(path))
			continue
		}
		absolute = append(absolute, filepath.Join(workingDir, path))
	}
	return absolute
}

func fakeSnapshotPath(repository string) string {
	return filepath.Join(repository, ".fake-snapshots.jsonl")
}

func readFakeSnapshots(repository string) []map[string]any {
	if strings.HasPrefix(repository, "sftp:") {
		return nil
	}
	data, err := os.ReadFile(fakeSnapshotPath(repository))
	if err != nil {
		return nil
	}
	snapshots := make([]map[string]any, 0)
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var snapshot map[string]any
		if json.Unmarshal([]byte(line), &snapshot) == nil {
			snapshots = append(snapshots, snapshot)
		}
	}
	return snapshots
}

func writeFakeSnapshots(repository string, snapshots []map[string]any) error {
	var content strings.Builder
	for _, snapshot := range snapshots {
		data, err := json.Marshal(snapshot)
		if err != nil {
			return err
		}
		content.Write(data)
		content.WriteByte('\n')
	}
	return os.WriteFile(fakeSnapshotPath(repository), []byte(content.String()), 0o600)
}

func fakeSnapshotHasTags(snapshot map[string]any, requiredTags []string) bool {
	if len(requiredTags) == 0 {
		return true
	}
	available := map[string]struct{}{}
	rawTags, _ := snapshot["tags"].([]any)
	for _, rawTag := range rawTags {
		available[stringValue(rawTag)] = struct{}{}
	}
	for _, tag := range requiredTags {
		if _, found := available[tag]; !found {
			return false
		}
	}
	return true
}

func fakeSnapshotSelector(args []string) string {
	commandIndex := -1
	for index, arg := range args {
		if arg == "snapshots" {
			commandIndex = index
			break
		}
	}
	if commandIndex < 0 {
		return ""
	}
	flagsWithValues := map[string]struct{}{
		"--host": {}, "--path": {}, "--tag": {}, "--snapshot": {},
	}
	for index := commandIndex + 1; index < len(args); index++ {
		arg := args[index]
		if strings.HasPrefix(arg, "-") {
			if _, hasValue := flagsWithValues[arg]; hasValue {
				index++
			}
			continue
		}
		return arg
	}
	return ""
}

func fakeSnapshotMatchesSelector(snapshot map[string]any, selector string) bool {
	if selector == "" {
		return true
	}
	id := stringValue(snapshot["id"])
	shortID := stringValue(snapshot["short_id"])
	return strings.HasPrefix(id, selector) || strings.HasPrefix(shortID, selector)
}
