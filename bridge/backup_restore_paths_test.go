package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestPrepareBackupInvocationUsesCommonParentAndRelativePaths(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "first", "source")
	second := filepath.Join(root, "second", "file.txt")
	if err := os.MkdirAll(first, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(second), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte("backup"), 0o600); err != nil {
		t.Fatal(err)
	}

	workingDir, paths, err := prepareBackupInvocation([]string{first, second})
	if err != nil {
		t.Fatal(err)
	}
	if workingDir != root {
		t.Fatalf("working directory = %q, want %q", workingDir, root)
	}
	want := []string{
		filepath.Join("first", "source"),
		filepath.Join("second", "file.txt"),
	}
	if len(paths) != len(want) || paths[0] != want[0] || paths[1] != want[1] {
		t.Fatalf("relative backup paths = %v, want %v", paths, want)
	}
	for _, path := range paths {
		if filepath.IsAbs(path) {
			t.Fatalf("backup path passed to restic must be relative: %q", path)
		}
	}
}

func TestPrepareBackupInvocationDoesNotRequireListingTheCommonParent(t *testing.T) {
	parent := t.TempDir()
	source := filepath.Join(parent, "authorized-source")
	if err := os.Mkdir(source, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "backup.txt"), []byte("backup"), 0o600); err != nil {
		t.Fatal(err)
	}

	if runtime.GOOS != "windows" {
		// fnOS grants the package user access to the selected child while the
		// shared parent may be execute-only. Listing that parent must not be a
		// prerequisite for using it as restic's working directory.
		if err := os.Chmod(parent, 0o111); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = os.Chmod(parent, 0o700)
		})
	}

	workingDir, paths, err := prepareBackupInvocation([]string{source})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(workingDir) != filepath.Clean(parent) {
		t.Fatalf("working directory = %q, want %q", workingDir, parent)
	}
	if len(paths) != 1 || paths[0] != filepath.Base(source) {
		t.Fatalf("relative backup paths = %v, want [%s]", paths, filepath.Base(source))
	}
}

func TestResticRunInDirUsesRequestedWorkingDirectory(t *testing.T) {
	dataDir := t.TempDir()
	workDir := filepath.Join(t.TempDir(), "source-parent")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	repositoryDir := filepath.Join(t.TempDir(), "repository")
	if err := os.MkdirAll(repositoryDir, 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := openStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := store.createRepository(
		"Working directory",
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
	if err := os.WriteFile(
		filepath.Join(repositoryDir, ".fake-capture-invocation"),
		[]byte("1"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	client := &resticClient{
		path:      executable,
		cacheRoot: filepath.Join(dataDir, "cache"),
	}
	if _, err := client.runInDir(
		context.Background(),
		workDir,
		repo,
		nil,
		"backup",
		"--json",
		"--",
		"source",
	); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(filepath.Join(repositoryDir, ".fake-invocation.json"))
	if err != nil {
		t.Fatal(err)
	}
	var captured struct {
		WorkingDir string   `json:"workingDir"`
		Paths      []string `json:"paths"`
	}
	if err := json.Unmarshal(data, &captured); err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(captured.WorkingDir) != filepath.Clean(workDir) {
		t.Fatalf("captured working directory = %q, want %q", captured.WorkingDir, workDir)
	}
	if len(captured.Paths) != 1 || captured.Paths[0] != "source" {
		t.Fatalf("captured backup paths = %v, want [source]", captured.Paths)
	}
}

func TestEnsureRestoreParentDirectoriesCreatesLayoutAndRepairsOwnerAccess(t *testing.T) {
	parent := t.TempDir()
	target := filepath.Join(parent, "restore")
	root := filepath.Join(
		filepath.VolumeName(parent)+string(filepath.Separator),
		"vol1",
		"1000",
		"456",
		"latest.json",
	)

	if err := ensureRestoreParentDirectories(target, []string{root}); err != nil {
		t.Fatal(err)
	}
	layoutParent := filepath.Join(target, "vol1", "1000", "456")
	info, err := os.Stat(layoutParent)
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() {
		t.Fatalf("restore layout parent is not a directory: %s", layoutParent)
	}

	if runtime.GOOS != "windows" {
		if err := os.Chmod(layoutParent, 0); err != nil {
			t.Fatal(err)
		}
		if err := ensureRestoreParentDirectories(target, []string{root}); err != nil {
			t.Fatal(err)
		}
		info, err = os.Stat(layoutParent)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o700 != 0o700 {
			t.Fatalf("restore layout parent mode = %04o, want owner rwx", info.Mode().Perm())
		}
	}
}

func TestSnapshotPathsFromJSON(t *testing.T) {
	source := filepath.Join(t.TempDir(), "source")
	lines := []string{
		`[{"id":"abcdef12","paths":[` + strconv.Quote(source) + `],"tags":["__mdesk_layout:relative-v1"]}]`,
	}
	paths, err := snapshotPathsFromJSON(lines)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 || paths[0] != filepath.Clean(source) {
		t.Fatalf("snapshot paths = %v", paths)
	}

	if _, err := snapshotPathsFromJSON([]string{"not-json"}); err == nil ||
		!strings.Contains(err.Error(), "snapshot metadata") {
		t.Fatalf("expected invalid snapshot metadata error, got %v", err)
	}
}

func TestSnapshotMetadataDetectsRelativeLayout(t *testing.T) {
	snapshot, err := snapshotMetadataFromJSON([]string{
		`[{"id":"abcdef12","paths":["/vol1/1000/456"],"tags":["documents","__mdesk_layout:relative-v1"]}]`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !snapshotHasTag(snapshot, relativeLayoutTag) {
		t.Fatal("relative layout tag was not detected")
	}
	if !isInternalSnapshotTag(relativeLayoutTag) || !isInternalSnapshotTag(taskOwnershipTag("task")) {
		t.Fatal("internal snapshot tags were not recognized")
	}
}

func TestRelativeRestorePlanDropsAbsolutePrefixAndConvertsIncludes(t *testing.T) {
	parent := t.TempDir()
	base := filepath.Join(parent, "vol1", "1000")
	source := filepath.Join(base, "456")
	include := filepath.Join(source, "latest.json")
	target := filepath.Join(parent, "restore")

	if err := ensureRestoreDirectory(target); err != nil {
		t.Fatal(err)
	}

	relativeInclude, err := relativeRestorePattern(base, include, "include path")
	if err != nil {
		t.Fatal(err)
	}
	wantInclude := filepath.ToSlash(filepath.Join("456", "latest.json"))
	if relativeInclude != wantInclude {
		t.Fatalf("relative include = %q, want %q", relativeInclude, wantInclude)
	}
	if err := ensureRelativeRestoreParents(target, []string{relativeInclude}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(target, "456")); err != nil || !info.IsDir() {
		t.Fatalf("relative include parent was not created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "vol1")); !os.IsNotExist(err) {
		t.Fatalf("absolute source prefix should not be recreated below target: %v", err)
	}
}

func TestRelativeSnapshotRestorePatternMapsLogicalAndLocalPaths(t *testing.T) {
	base := filepath.Join(t.TempDir(), "snapshot-root")
	want := filepath.ToSlash(filepath.Join("source", "nested", "data.txt"))

	for _, value := range []string{
		"/source/nested/data.txt",
		"source/nested/data.txt",
		filepath.Join(base, "source", "nested", "data.txt"),
	} {
		got, err := relativeSnapshotRestorePattern(base, value, "include path")
		if err != nil {
			t.Fatalf("map %q: %v", value, err)
		}
		if got != want {
			t.Fatalf("mapped %q = %q, want %q", value, got, want)
		}
	}
}

func TestRelativeSnapshotRestorePatternRejectsEscapes(t *testing.T) {
	base := filepath.Join(t.TempDir(), "snapshot-root")
	for _, value := range []string{
		"/../outside.txt",
		"/source/../../outside.txt",
		`/source\..\..\outside.txt`,
		"source/../../outside.txt",
	} {
		if got, err := relativeSnapshotRestorePattern(base, value, "include path"); err == nil {
			t.Fatalf("expected %q to be rejected, got %q", value, got)
		}
	}
}

func TestCommonSnapshotBaseUsesSourceParent(t *testing.T) {
	root := filepath.Join(t.TempDir(), "snapshot")
	first := filepath.Join(root, "documents")
	second := filepath.Join(root, "photos", "image.jpg")
	base, err := commonSnapshotBase([]string{first, second})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(base) != filepath.Clean(root) {
		t.Fatalf("snapshot base = %q, want %q", base, root)
	}
	if _, err := relativeRestorePattern(base, filepath.Join(t.TempDir(), "outside"), "include path"); err == nil {
		t.Fatal("expected an include outside the snapshot base to be rejected")
	}
}

func TestRelativeRestoreTargetAvoidsDuplicatingOriginalSource(t *testing.T) {
	parent := t.TempDir()
	source := filepath.Join(parent, "vol1", "1000", "456")
	want := filepath.Dir(source)

	if got := relativeRestoreTarget(source, []string{source}); filepath.Clean(got) != filepath.Clean(want) {
		t.Fatalf("restore target = %q, want source parent %q", got, want)
	}

	alternate := filepath.Join(parent, "restore")
	if got := relativeRestoreTarget(alternate, []string{source}); filepath.Clean(got) != filepath.Clean(alternate) {
		t.Fatalf("independent restore target changed from %q to %q", alternate, got)
	}
}
