package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestRealResticMatchingBackupAndRelativeRestore(t *testing.T) {
	resticPath := findIntegrationRestic(t)
	root := t.TempDir()
	source := filepath.Join(root, "source")
	repositoryDir := filepath.Join(root, "repository")
	restoreTarget := filepath.Join(root, "restore")
	cacheDir := filepath.Join(root, "cache")

	writeTestBackupFile(t, filepath.Join(source, "a.txt"), "a")
	writeTestBackupFile(t, filepath.Join(source, "b.log"), "b")
	writeTestBackupFile(t, filepath.Join(source, "nested", "c.TXT"), "c")
	writeTestBackupFile(t, filepath.Join(source, "nested", "sub", "d.txt"), "d")
	writeTestBackupFile(t, filepath.Join(source, "nested", "sub", "e.log"), "e")
	writeTestBackupFile(t, filepath.Join(source, "nested", "中文 文件.txt"), "unicode")

	selection, err := selectMatchingBackupFiles(
		[]string{source},
		[]string{"*.txt"},
		true,
		[]string{"d.txt"},
	)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := writeBackupFileManifest(t.TempDir(), selection.RelativeFiles)
	if err != nil {
		t.Fatal(err)
	}

	runResticTestCommand(t, resticPath, cacheDir, filepath.Dir(repositoryDir), "-r", repositoryDir, "init")
	runResticTestCommand(
		t,
		resticPath,
		cacheDir,
		selection.WorkingDir,
		"-r",
		repositoryDir,
		"backup",
		"--json",
		"--tag",
		relativeLayoutTag,
		"--exclude",
		"d.txt",
		"--files-from-verbatim",
		manifest,
	)

	snapshotOutput := runResticTestCommand(
		t,
		resticPath,
		cacheDir,
		selection.WorkingDir,
		"-r",
		repositoryDir,
		"snapshots",
		"latest",
		"--json",
	)
	snapshotMeta, err := snapshotMetadataFromJSON([]string{string(snapshotOutput)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := snapshotPaths(snapshotMeta); err != nil {
		t.Fatal(err)
	}
	if err := ensureRestoreDirectory(restoreTarget); err != nil {
		t.Fatal(err)
	}

	runResticTestCommand(
		t,
		resticPath,
		cacheDir,
		selection.WorkingDir,
		"-r",
		repositoryDir,
		"restore",
		"latest",
		"--target",
		restoreTarget,
	)

	restored := listFiles(t, restoreTarget)
	assertRestoredFile(t, restored, "a.txt", true)
	assertRestoredFile(t, restored, "c.TXT", true)
	assertRestoredFile(t, restored, "中文 文件.txt", true)
	assertRestoredFile(t, restored, "b.log", false)
	assertRestoredFile(t, restored, "d.txt", false)
	assertRestoredFile(t, restored, "e.log", false)

	cPath := findRestoredFile(t, restored, "c.TXT")
	wantCPath := filepath.ToSlash(filepath.Join("source", "nested", "c.TXT"))
	if cPath != wantCPath {
		t.Fatalf("restored nested file layout = %q, want %q", cPath, wantCPath)
	}
}

func findIntegrationRestic(t *testing.T) string {
	t.Helper()
	if configured := strings.TrimSpace(os.Getenv("RESTIC_TEST_BINARY")); configured != "" {
		if info, err := os.Stat(configured); err == nil && !info.IsDir() {
			return configured
		}
		t.Fatalf("RESTIC_TEST_BINARY does not point to a file: %s", configured)
	}
	candidates := []string{
		filepath.Join("..", ".test-tools", "restic.exe"),
		filepath.Join("..", ".test-tools", "restic"),
	}
	if runtime.GOOS == "windows" {
		candidates = append(candidates, filepath.Join("..", ".test-tools", "restic.exe"))
	}
	for _, candidate := range candidates {
		absolute, err := filepath.Abs(candidate)
		if err != nil {
			continue
		}
		if info, err := os.Stat(absolute); err == nil && !info.IsDir() {
			return absolute
		}
	}
	if path, err := exec.LookPath("restic"); err == nil {
		return path
	}
	t.Skip("real restic binary is not available for integration testing")
	return ""
}

func runResticTestCommand(
	t *testing.T,
	resticPath string,
	cacheDir string,
	workingDir string,
	args ...string,
) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, resticPath, args...)
	command.Dir = workingDir
	command.Env = resticIntegrationEnvironment(cacheDir)
	output, err := command.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("restic command timed out: %s", strings.Join(args, " "))
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			t.Fatalf(
				"restic command failed with exit code %d: %s\n%s",
				exitErr.ExitCode(),
				strings.Join(args, " "),
				string(output),
			)
		}
		t.Fatalf("run restic: %v", err)
	}
	return output
}

func resticIntegrationEnvironment(cacheDir string) []string {
	environment := make([]string, 0, len(os.Environ())+2)
	for _, value := range os.Environ() {
		key := strings.ToUpper(strings.SplitN(value, "=", 2)[0])
		if key == "RESTIC_PASSWORD" || key == "RESTIC_CACHE_DIR" {
			continue
		}
		environment = append(environment, value)
	}
	environment = append(
		environment,
		"RESTIC_PASSWORD=restic-backup-integration-test-only",
		"RESTIC_CACHE_DIR="+cacheDir,
	)
	return environment
}

func listFiles(t *testing.T, root string) []string {
	t.Helper()
	result := make([]string, 0)
	err := filepath.WalkDir(root, func(currentPath string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() {
			relative, err := filepath.Rel(root, currentPath)
			if err != nil {
				return err
			}
			result = append(result, filepath.ToSlash(relative))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func assertRestoredFile(t *testing.T, files []string, baseName string, want bool) {
	t.Helper()
	found := false
	for _, file := range files {
		if filepath.Base(file) == baseName {
			found = true
			break
		}
	}
	if found != want {
		t.Fatalf(
			"restored file %q presence = %t, want %t; files=%v",
			baseName,
			found,
			want,
			files,
		)
	}
}

func findRestoredFile(t *testing.T, files []string, baseName string) string {
	t.Helper()
	for _, file := range files {
		if filepath.Base(file) == baseName {
			return file
		}
	}
	t.Fatalf("restored file %q was not found; files=%v", baseName, files)
	return ""
}

func TestRealResticSnapshotMetadataJSONShape(t *testing.T) {
	resticPath := findIntegrationRestic(t)
	root := t.TempDir()
	repositoryDir := filepath.Join(root, "repository")
	cacheDir := filepath.Join(root, "cache")
	runResticTestCommand(t, resticPath, cacheDir, root, "-r", repositoryDir, "init")
	output := runResticTestCommand(
		t,
		resticPath,
		cacheDir,
		root,
		"-r",
		repositoryDir,
		"snapshots",
		"--json",
	)
	var value any
	if err := json.Unmarshal(output, &value); err != nil {
		t.Fatalf("unexpected snapshots JSON: %v\n%s", err, output)
	}
	if _, ok := value.([]any); !ok {
		t.Fatalf("snapshots JSON is %T, want an array", value)
	}
}
