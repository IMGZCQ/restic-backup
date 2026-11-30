package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type resticClient struct {
	path           string
	sshPath        string
	cacheRoot      string
	knownHostsPath string
	repoLocksMu    sync.Mutex
	repoLocks      map[string]chan struct{}
}

type resticRun struct {
	Lines    []string
	Stdout   []string
	Stderr   []string
	Partial  bool
	Stopped  bool
	Streamed bool
	ExitCode int
}

type resticExecutionError struct {
	exitCode int
	message  string
}

var errStopResticOutput = errors.New("stop restic output")

const resticLockRetryDuration = "30s"

func (e *resticExecutionError) Error() string {
	if e.message != "" {
		return fmt.Sprintf("restic exited with code %d: %s", e.exitCode, e.message)
	}
	return fmt.Sprintf("restic exited with code %d", e.exitCode)
}

func detectResticVersion(path string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "version")
	configureProcess(cmd)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "unavailable"
	}
	line := strings.TrimSpace(string(output))
	if newline := strings.IndexByte(line, '\n'); newline >= 0 {
		line = line[:newline]
	}
	if len(line) > 300 {
		line = line[:300]
	}
	return line
}

func ensureResticExecutable(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return errors.New("restic path points to a directory")
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	if info.Mode().Perm()&0o111 != 0 {
		return nil
	}
	if err := os.Chmod(path, info.Mode().Perm()|0o111); err != nil {
		return fmt.Errorf("add execute permission to bundled restic: %w", err)
	}
	return nil
}

func (c *resticClient) run(
	ctx context.Context,
	repo repository,
	onOutput func(stream, line string),
	args ...string,
) (resticRun, error) {
	return c.runInDir(ctx, "", repo, onOutput, args...)
}

func (c *resticClient) runInDir(
	ctx context.Context,
	workingDir string,
	repo repository,
	onOutput func(stream, line string),
	args ...string,
) (resticRun, error) {
	release, err := c.lockRepository(ctx, repo)
	if err != nil {
		return resticRun{}, err
	}
	defer release()

	if err := c.prepareKnownHosts(); err != nil {
		return resticRun{}, err
	}
	cacheDir := filepath.Join(c.cacheRoot, repo.ID)
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return resticRun{}, fmt.Errorf("create restic cache directory: %w", err)
	}

	result, err := c.runOnce(ctx, workingDir, repo, cacheDir, onOutput, args...)
	if !isRepositoryLockRecoveryCandidate(err) || len(args) == 0 || args[0] == "unlock" {
		return result, err
	}

	if onOutput != nil {
		onOutput("stderr", "stale repository lock detected; running safe restic unlock and retrying once")
	}
	unlockResult, unlockErr := c.runOnce(ctx, "", repo, cacheDir, nil, "unlock")
	if unlockErr != nil {
		return unlockResult, repositoryCommandError(
			repo,
			fmt.Errorf("clear stale restic lock: %w", unlockErr),
		)
	}
	return c.runOnce(ctx, workingDir, repo, cacheDir, onOutput, args...)
}

func (c *resticClient) runLines(
	ctx context.Context,
	workingDir string,
	repo repository,
	onLine func(string) error,
	args ...string,
) (resticRun, error) {
	release, err := c.lockRepository(ctx, repo)
	if err != nil {
		return resticRun{}, err
	}
	defer release()

	if err := c.prepareKnownHosts(); err != nil {
		return resticRun{}, err
	}
	cacheDir := filepath.Join(c.cacheRoot, repo.ID)
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return resticRun{}, fmt.Errorf("create restic cache directory: %w", err)
	}

	result, err := c.runOnceLines(ctx, workingDir, repo, cacheDir, onLine, args...)
	if !isRepositoryLockRecoveryCandidate(err) || len(args) == 0 || args[0] == "unlock" {
		return result, err
	}

	unlockResult, unlockErr := c.runOnce(ctx, "", repo, cacheDir, nil, "unlock")
	if unlockErr != nil {
		return unlockResult, repositoryCommandError(
			repo,
			fmt.Errorf("clear stale restic lock: %w", unlockErr),
		)
	}
	return c.runOnceLines(ctx, workingDir, repo, cacheDir, onLine, args...)
}

func (c *resticClient) stream(
	ctx context.Context,
	repo repository,
	dst io.Writer,
	args ...string,
) (resticRun, error) {
	release, err := c.lockRepository(ctx, repo)
	if err != nil {
		return resticRun{}, err
	}
	defer release()

	if err := c.prepareKnownHosts(); err != nil {
		return resticRun{}, err
	}
	cacheDir := filepath.Join(c.cacheRoot, repo.ID)
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return resticRun{}, fmt.Errorf("create restic cache directory: %w", err)
	}

	result, err := c.runOnceStream(ctx, repo, cacheDir, dst, args...)
	if result.Streamed || !isRepositoryLockRecoveryCandidate(err) ||
		len(args) == 0 || args[0] == "unlock" {
		return result, err
	}

	unlockResult, unlockErr := c.runOnce(ctx, "", repo, cacheDir, nil, "unlock")
	if unlockErr != nil {
		return unlockResult, repositoryCommandError(
			repo,
			fmt.Errorf("clear stale restic lock: %w", unlockErr),
		)
	}
	return c.runOnceStream(ctx, repo, cacheDir, dst, args...)
}

func (c *resticClient) lockRepository(ctx context.Context, repo repository) (func(), error) {
	key := repositoryLockKey(repo)

	c.repoLocksMu.Lock()
	if c.repoLocks == nil {
		c.repoLocks = map[string]chan struct{}{}
	}
	gate := c.repoLocks[key]
	if gate == nil {
		gate = make(chan struct{}, 1)
		c.repoLocks[key] = gate
	}
	c.repoLocksMu.Unlock()

	select {
	case gate <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-gate
			return nil, repositoryCommandError(repo, err)
		}
		return func() { <-gate }, nil
	case <-ctx.Done():
		return nil, repositoryCommandError(repo, ctx.Err())
	}
}

func repositoryLockKey(repo repository) string {
	location := strings.TrimSpace(repo.Location)
	if location == "" {
		return "_default"
	}
	if filepath.IsAbs(location) {
		return "local:" + filepath.Clean(location)
	}
	if strings.HasPrefix(location, "sftp:") {
		username, host, remotePath := parseSFTPTarget(location)
		if username != "" && host != "" {
			host = strings.ToLower(strings.TrimSpace(host))
			if remotePath == "" {
				remotePath = "/"
			}
			return fmt.Sprintf(
				"sftp:%s@%s:%d:%s",
				username,
				host,
				effectiveSFTPPort(repo.SFTP),
				path.Clean(remotePath),
			)
		}
	}
	return "remote:" + location
}

func (c *resticClient) runOnce(
	ctx context.Context,
	workingDir string,
	repo repository,
	cacheDir string,
	onOutput func(stream, line string),
	args ...string,
) (resticRun, error) {
	result := resticRun{}
	commandArgs := repositoryCommandArgs(repo, c.knownHostsPath)
	commandArgs = append(commandArgs, "--cache-dir", cacheDir)
	commandArgs = append(commandArgs, args...)
	extraEnv, cleanup, err := prepareSSHAskpass(repo)
	if err != nil {
		return result, err
	}
	defer cleanup()
	executable := c.path
	if workingDir != "" && !filepath.IsAbs(executable) {
		absolute, absErr := filepath.Abs(executable)
		if absErr != nil {
			return result, fmt.Errorf("resolve restic executable path: %w", absErr)
		}
		executable = absolute
	}
	cmd := exec.CommandContext(ctx, executable, commandArgs...)
	configureProcess(cmd)
	if workingDir != "" {
		cmd.Dir = workingDir
	}
	cmd.Env = resticEnvironment(repo.BackendEnv, extraEnv)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return result, fmt.Errorf("open restic stdout: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return result, fmt.Errorf("open restic stderr: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return result, repositoryCommandError(repo, fmt.Errorf("start restic: %w", err))
	}

	var (
		mu        sync.Mutex
		scannerWG sync.WaitGroup
	)
	readStream := func(stream string, pipe interface{ Read([]byte) (int, error) }) {
		defer scannerWG.Done()
		scanner := bufio.NewScanner(pipe)
		scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
		for scanner.Scan() {
			line := safeJobText(scanner.Text())
			if line == "" {
				continue
			}
			mu.Lock()
			result.Lines = append(result.Lines, line)
			if stream == "stdout" {
				result.Stdout = append(result.Stdout, line)
			} else {
				result.Stderr = append(result.Stderr, line)
			}
			if len(result.Lines) > 200 {
				result.Lines = append([]string(nil), result.Lines[len(result.Lines)-200:]...)
			}
			mu.Unlock()
			if onOutput != nil {
				onOutput(stream, line)
			}
		}
	}
	scannerWG.Add(2)
	go readStream("stdout", stdout)
	go readStream("stderr", stderr)

	scannerWG.Wait()
	waitErr := cmd.Wait()

	if ctxErr := ctx.Err(); ctxErr != nil {
		return result, repositoryCommandError(repo, ctxErr)
	}
	if waitErr == nil {
		return result, nil
	}
	var exitErr *exec.ExitError
	if !errors.As(waitErr, &exitErr) {
		return result, fmt.Errorf("run restic: %w", waitErr)
	}
	result.ExitCode = exitErr.ExitCode()
	if result.ExitCode == 3 {
		result.Partial = true
		return result, nil
	}
	return result, repositoryCommandError(repo, &resticExecutionError{
		exitCode: result.ExitCode,
		message:  lastResticLines(result.Lines, 8),
	})
}

func (c *resticClient) runOnceLines(
	ctx context.Context,
	workingDir string,
	repo repository,
	cacheDir string,
	onLine func(string) error,
	args ...string,
) (resticRun, error) {
	result := resticRun{}
	commandArgs := repositoryCommandArgs(repo, c.knownHostsPath)
	commandArgs = append(commandArgs, "--cache-dir", cacheDir)
	commandArgs = append(commandArgs, args...)
	extraEnv, cleanup, err := prepareSSHAskpass(repo)
	if err != nil {
		return result, err
	}
	defer cleanup()
	executable := c.path
	if workingDir != "" && !filepath.IsAbs(executable) {
		absolute, absErr := filepath.Abs(executable)
		if absErr != nil {
			return result, fmt.Errorf("resolve restic executable path: %w", absErr)
		}
		executable = absolute
	}

	commandContext, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(commandContext, executable, commandArgs...)
	configureProcess(cmd)
	if workingDir != "" {
		cmd.Dir = workingDir
	}
	cmd.Env = resticEnvironment(repo.BackendEnv, extraEnv)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return result, fmt.Errorf("open restic stdout: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return result, fmt.Errorf("open restic stderr: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return result, repositoryCommandError(repo, fmt.Errorf("start restic: %w", err))
	}

	var (
		mu           sync.Mutex
		scannerWG    sync.WaitGroup
		callbackErr  error
		callbackStop bool
	)
	readStream := func(stream string, pipe interface{ Read([]byte) (int, error) }) {
		defer scannerWG.Done()
		scanner := bufio.NewScanner(pipe)
		scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
		for scanner.Scan() {
			rawLine := scanner.Text()
			if strings.TrimSpace(rawLine) == "" {
				continue
			}
			if stream == "stdout" && onLine != nil {
				if lineErr := onLine(rawLine); lineErr != nil {
					mu.Lock()
					callbackErr = lineErr
					callbackStop = errors.Is(lineErr, errStopResticOutput)
					mu.Unlock()
					cancel()
					break
				}
			}
			line := safeJobText(rawLine)
			if line == "" {
				continue
			}
			mu.Lock()
			result.Lines = append(result.Lines, line)
			if stream == "stderr" {
				result.Stderr = append(result.Stderr, line)
			}
			if len(result.Lines) > 200 {
				result.Lines = append([]string(nil), result.Lines[len(result.Lines)-200:]...)
			}
			if len(result.Stderr) > 200 {
				result.Stderr = append([]string(nil), result.Stderr[len(result.Stderr)-200:]...)
			}
			mu.Unlock()
		}
		if scanErr := scanner.Err(); scanErr != nil {
			mu.Lock()
			if callbackErr == nil {
				callbackErr = scanErr
			}
			mu.Unlock()
			cancel()
		}
	}
	scannerWG.Add(2)
	go readStream("stdout", stdout)
	go readStream("stderr", stderr)

	scannerWG.Wait()
	waitErr := cmd.Wait()

	mu.Lock()
	lineErr := callbackErr
	stopped := callbackStop
	mu.Unlock()
	if lineErr != nil {
		if stopped {
			result.Stopped = true
			return result, nil
		}
		return result, lineErr
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return result, repositoryCommandError(repo, ctxErr)
	}
	if waitErr == nil {
		return result, nil
	}
	var exitErr *exec.ExitError
	if !errors.As(waitErr, &exitErr) {
		return result, fmt.Errorf("run restic: %w", waitErr)
	}
	result.ExitCode = exitErr.ExitCode()
	if result.ExitCode == 3 {
		result.Partial = true
		return result, nil
	}
	return result, repositoryCommandError(repo, &resticExecutionError{
		exitCode: result.ExitCode,
		message:  lastResticLines(result.Lines, 8),
	})
}

func (c *resticClient) runOnceStream(
	ctx context.Context,
	repo repository,
	cacheDir string,
	dst io.Writer,
	args ...string,
) (resticRun, error) {
	result := resticRun{}
	commandArgs := repositoryCommandArgs(repo, c.knownHostsPath)
	commandArgs = append(commandArgs, "--cache-dir", cacheDir)
	commandArgs = append(commandArgs, args...)
	extraEnv, cleanup, err := prepareSSHAskpass(repo)
	if err != nil {
		return result, err
	}
	defer cleanup()

	cmd := exec.CommandContext(ctx, c.path, commandArgs...)
	configureProcess(cmd)
	cmd.Env = resticEnvironment(repo.BackendEnv, extraEnv)
	trackedOutput := &trackedWriter{writer: dst}
	cmd.Stdout = trackedOutput
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return result, fmt.Errorf("open restic stderr: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return result, repositoryCommandError(repo, fmt.Errorf("start restic: %w", err))
	}

	var stderrWG sync.WaitGroup
	var stderrErr error
	stderrWG.Add(1)
	go func() {
		defer stderrWG.Done()
		scanner := bufio.NewScanner(stderr)
		scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
		for scanner.Scan() {
			line := safeJobText(scanner.Text())
			if line == "" {
				continue
			}
			result.Lines = append(result.Lines, line)
			result.Stderr = append(result.Stderr, line)
			if len(result.Lines) > 200 {
				result.Lines = append([]string(nil), result.Lines[len(result.Lines)-200:]...)
			}
			if len(result.Stderr) > 200 {
				result.Stderr = append([]string(nil), result.Stderr[len(result.Stderr)-200:]...)
			}
		}
		stderrErr = scanner.Err()
	}()

	waitErr := cmd.Wait()
	stderrWG.Wait()
	result.Streamed = trackedOutput.wrote
	if stderrErr != nil {
		return result, fmt.Errorf("read restic stderr: %w", stderrErr)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return result, repositoryCommandError(repo, ctxErr)
	}
	if waitErr == nil {
		return result, nil
	}
	var exitErr *exec.ExitError
	if !errors.As(waitErr, &exitErr) {
		return result, fmt.Errorf("run restic: %w", waitErr)
	}
	result.ExitCode = exitErr.ExitCode()
	return result, repositoryCommandError(repo, &resticExecutionError{
		exitCode: result.ExitCode,
		message:  lastResticLines(result.Lines, 8),
	})
}

type trackedWriter struct {
	writer io.Writer
	wrote  bool
}

func (w *trackedWriter) Write(data []byte) (int, error) {
	written, err := w.writer.Write(data)
	if written > 0 {
		w.wrote = true
	}
	return written, err
}

func isRepositoryLockRecoveryCandidate(err error) bool {
	var executionErr *resticExecutionError
	if !errors.As(err, &executionErr) {
		return false
	}
	// A signaled child has no shell-style exit status and is reported as -1
	// by os/exec. Treat it like restic's lock exit code so the next attempt
	// can first clear only stale locks and then retry once.
	return executionErr.exitCode == 11 || executionErr.exitCode == -1
}

func repositoryCommandArgs(repo repository, knownHostsPath string) []string {
	args := []string{"--repo", repo.Location, "--retry-lock", resticLockRetryDuration}
	if repo.Passwordless {
		args = append(args, "--insecure-no-password")
	} else {
		args = append(args, "--password-file", repo.PasswordPath)
	}
	if repo.SFTP != nil {
		sshArgs := sftpSSHOptionArgs(repo, knownHostsPath)
		for index := range sshArgs {
			sshArgs[index] = quoteSFTPArgument(sshArgs[index])
		}
		args = append(args, "--option", "sftp.args="+strings.Join(sshArgs, " "))
	}
	return args
}

func sftpSSHOptionArgs(repo repository, knownHostsPath string) []string {
	if repo.SFTP == nil {
		return nil
	}
	authMode := normalizeSFTPAuthMode(repo.SFTP.AuthMode, repo.SFTP.IdentityFile)
	sshArgs := []string{"-o", "ConnectTimeout=15"}
	if knownHostsPath != "" {
		sshArgs = append(sshArgs, "-o", "UserKnownHostsFile="+knownHostsPath)
	}
	if authMode == "password" {
		sshArgs = append(sshArgs,
			"-o", "BatchMode=no",
			"-o", "PreferredAuthentications=password",
			"-o", "NumberOfPasswordPrompts=1",
		)
	} else {
		sshArgs = append(sshArgs, "-o", "BatchMode=yes")
	}
	if repo.SFTP.AcceptNewHostKey {
		sshArgs = append(sshArgs, "-o", "StrictHostKeyChecking=accept-new")
	} else {
		sshArgs = append(sshArgs, "-o", "StrictHostKeyChecking=yes")
	}
	sshArgs = append(sshArgs, "-p", strconv.Itoa(effectiveSFTPPort(repo.SFTP)))
	if authMode == "key" && repo.SFTP.IdentityFile != "" {
		sshArgs = append(sshArgs, "-i", repo.SFTP.IdentityFile)
	}
	return sshArgs
}

func (c *resticClient) prepareKnownHosts() error {
	path := strings.TrimSpace(c.knownHostsPath)
	if path == "" {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create SSH known_hosts directory: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("protect SSH known_hosts directory: %w", err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("create SSH known_hosts file: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close SSH known_hosts file: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("protect SSH known_hosts file: %w", err)
	}
	return nil
}

func sftpEndpoint(repo repository) string {
	if repo.SFTP == nil {
		return ""
	}
	username, host, _ := parseSFTPTarget(repo.Location)
	if username == "" || host == "" {
		return ""
	}
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	return fmt.Sprintf("%s@%s:%d", username, host, effectiveSFTPPort(repo.SFTP))
}

func repositoryCommandError(repo repository, err error) error {
	if err == nil {
		return nil
	}
	endpoint := sftpEndpoint(repo)
	if endpoint == "" {
		return err
	}
	return fmt.Errorf("SSH %s: %w", endpoint, err)
}

func isRepositoryMissingError(err error) bool {
	var executionErr *resticExecutionError
	if !errors.As(err, &executionErr) || executionErr.exitCode != 10 {
		return false
	}
	message := strings.ToLower(executionErr.message)
	return strings.Contains(message, "repository does not exist") ||
		strings.Contains(message, "unable to open config file")
}

func isRepositoryPasswordError(err error) bool {
	var executionErr *resticExecutionError
	if !errors.As(err, &executionErr) {
		return false
	}
	message := strings.ToLower(executionErr.message)
	return strings.Contains(message, "wrong password") ||
		strings.Contains(message, "incorrect password") ||
		strings.Contains(message, "invalid password") ||
		strings.Contains(message, "no key found")
}

func quoteSFTPArgument(value string) string {
	if value != "" && !strings.ContainsAny(value, " \t\"'\\") {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func resticEnvironment(saved, extra map[string]string) []string {
	allowedOSEnvironment := map[string]struct{}{
		"PATH": {}, "HOME": {}, "USER": {}, "LOGNAME": {},
		"TMPDIR": {}, "TMP": {}, "TEMP": {},
		"LANG": {}, "LC_ALL": {}, "LC_CTYPE": {}, "TZ": {},
		"SSH_AUTH_SOCK": {},
		"SSL_CERT_FILE": {}, "SSL_CERT_DIR": {},
		"HTTP_PROXY": {}, "HTTPS_PROXY": {}, "NO_PROXY": {}, "ALL_PROXY": {},
		"XDG_CACHE_HOME": {},
		"SystemRoot":     {}, "WINDIR": {}, "ComSpec": {}, "PATHEXT": {},
	}
	values := map[string]string{}
	for _, item := range os.Environ() {
		key, value, ok := strings.Cut(item, "=")
		if !ok {
			continue
		}
		if _, allowed := allowedOSEnvironment[key]; allowed {
			values[key] = value
		}
	}
	for key, value := range saved {
		if _, allowed := allowedBackendEnv[key]; allowed && value != "" {
			values[key] = value
		}
	}
	for key, value := range extra {
		if value != "" {
			values[key] = value
		}
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]string, 0, len(keys))
	for _, key := range keys {
		result = append(result, key+"="+values[key])
	}
	return result
}

func lastResticLines(lines []string, limit int) string {
	if len(lines) == 0 {
		return ""
	}
	if limit <= 0 || limit > len(lines) {
		limit = len(lines)
	}
	selected := lines[len(lines)-limit:]
	value := strings.Join(selected, "\n")
	if len(value) > 4000 {
		value = value[len(value)-4000:]
	}
	return value
}

func parseResticProgress(line string) (jobProgress, bool) {
	var payload struct {
		MessageType    string  `json:"message_type"`
		PercentDone    float64 `json:"percent_done"`
		BytesDone      int64   `json:"bytes_done"`
		TotalBytes     int64   `json:"total_bytes"`
		FilesDone      int64   `json:"files_done"`
		TotalFiles     int64   `json:"total_files"`
		SecondsElapsed float64 `json:"seconds_elapsed"`
	}
	if err := json.Unmarshal([]byte(line), &payload); err != nil || payload.MessageType != "status" {
		return jobProgress{}, false
	}
	return jobProgress{
		PercentDone:    clampFloat(payload.PercentDone, 0, 1),
		BytesDone:      payload.BytesDone,
		TotalBytes:     payload.TotalBytes,
		FilesDone:      payload.FilesDone,
		TotalFiles:     payload.TotalFiles,
		SecondsElapsed: payload.SecondsElapsed,
	}, true
}

func parseBackupSummary(line string) (map[string]any, bool) {
	var payload map[string]any
	if err := json.Unmarshal([]byte(line), &payload); err != nil {
		return nil, false
	}
	if messageType, _ := payload["message_type"].(string); messageType != "summary" {
		return nil, false
	}
	return payload, true
}

func parseRestoreSummary(line string) (map[string]any, bool) {
	return parseBackupSummary(line)
}

func isResticErrorLine(line string) bool {
	var payload struct {
		MessageType string `json:"message_type"`
	}
	if err := json.Unmarshal([]byte(line), &payload); err != nil {
		return false
	}
	return payload.MessageType == "error"
}

func buildRestoreResult(
	target string,
	effectiveTarget string,
	conflictPolicy string,
	verify bool,
	selectedPaths int,
	summary map[string]any,
	errorLines int,
	runErr error,
) map[string]any {
	restored := intFromJSON(summary["files_restored"])
	bytesRestored := intFromJSON(summary["bytes_restored"])
	failed := intFromJSON(summary["files_failed"])
	if failed == 0 {
		failed = int64(errorLines)
	}
	if runErr != nil && failed == 0 {
		failed = 1
	}

	var skipped any
	skippedReported := false
	for _, key := range []string{"files_skipped", "skipped_files"} {
		if _, found := summary[key]; !found {
			continue
		}
		skipped = intFromJSON(summary[key])
		skippedReported = true
		break
	}

	verification := "not-requested"
	if verify {
		verification = "passed"
		if runErr != nil {
			verification = "failed"
		}
	}

	return map[string]any{
		"restored":        restored,
		"failed":          failed,
		"skipped":         skipped,
		"skippedReported": skippedReported,
		"bytesRestored":   bytesRestored,
		"selectedPaths":   selectedPaths,
		"target":          target,
		"effectiveTarget": effectiveTarget,
		"conflictPolicy":  conflictPolicy,
		"verification":    verification,
	}
}

func clampFloat(value, min, max float64) float64 {
	if value < min {
		return min
	}
	if value > max {
		return max
	}
	return value
}

func intFromJSON(value any) int64 {
	switch typed := value.(type) {
	case float64:
		return int64(typed)
	case json.Number:
		number, _ := typed.Int64()
		return number
	case int64:
		return typed
	case int:
		return int64(typed)
	case string:
		number, _ := strconv.ParseInt(typed, 10, 64)
		return number
	default:
		return 0
	}
}
