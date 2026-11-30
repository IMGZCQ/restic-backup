package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSelectMatchingBackupFilesRecursesWithSourceLayout(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	writeTestBackupFile(t, filepath.Join(source, "a.txt"), "a")
	writeTestBackupFile(t, filepath.Join(source, "b.log"), "b")
	writeTestBackupFile(t, filepath.Join(source, "nested", "c.TXT"), "c")
	writeTestBackupFile(t, filepath.Join(source, "nested", "sub", "d.txt"), "d")
	writeTestBackupFile(t, filepath.Join(source, "nested", "sub", "e.log"), "e")

	selection, err := selectMatchingBackupFiles(
		[]string{source},
		[]string{"*.txt"},
		false,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		filepath.ToSlash(filepath.Join("source", "a.txt")),
		filepath.ToSlash(filepath.Join("source", "nested", "sub", "d.txt")),
	}
	if strings.Join(selection.RelativeFiles, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("matched files = %#v, want %#v", selection.RelativeFiles, want)
	}
	if filepath.Clean(selection.WorkingDir) != filepath.Clean(root) {
		t.Fatalf("working directory = %q, want %q", selection.WorkingDir, root)
	}
}

func TestSelectMatchingBackupFilesCaseInsensitive(t *testing.T) {
	source := t.TempDir()
	writeTestBackupFile(t, filepath.Join(source, "nested", "report.TXT"), "report")
	writeTestBackupFile(t, filepath.Join(source, "nested", "notes.md"), "notes")

	selection, err := selectMatchingBackupFiles(
		[]string{source},
		[]string{"*.txt"},
		true,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.ToSlash(filepath.Join(filepath.Base(source), "nested", "report.TXT"))
	if len(selection.RelativeFiles) != 1 || selection.RelativeFiles[0] != want {
		t.Fatalf("matched files = %#v, want [%s]", selection.RelativeFiles, want)
	}
}

func TestSelectMatchingBackupFilesSupportsRelativeDirectoryGlob(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	writeTestBackupFile(t, filepath.Join(source, "documents", "a.txt"), "a")
	writeTestBackupFile(t, filepath.Join(source, "documents", "nested", "b.txt"), "b")
	writeTestBackupFile(t, filepath.Join(source, "downloads", "c.txt"), "c")

	selection, err := selectMatchingBackupFiles(
		[]string{source},
		[]string{"documents/*.txt"},
		false,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.ToSlash(filepath.Join("source", "documents", "a.txt"))
	if len(selection.RelativeFiles) != 1 || selection.RelativeFiles[0] != want {
		t.Fatalf("matched files = %#v, want [%s]", selection.RelativeFiles, want)
	}
}

func TestSelectMatchingBackupFilesSupportsFileSource(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "notes.txt")
	writeTestBackupFile(t, source, "notes")

	selection, err := selectMatchingBackupFiles(
		[]string{source},
		[]string{"*.txt"},
		false,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(selection.RelativeFiles) != 1 || selection.RelativeFiles[0] != "notes.txt" {
		t.Fatalf("matched files = %#v, want [notes.txt]", selection.RelativeFiles)
	}
}

func TestSelectMatchingBackupFilesRejectsNoMatches(t *testing.T) {
	source := t.TempDir()
	writeTestBackupFile(t, filepath.Join(source, "notes.md"), "notes")
	_, err := selectMatchingBackupFiles([]string{source}, []string{"*.txt"}, false, nil)
	if err == nil || !strings.Contains(err.Error(), "no files matched") {
		t.Fatalf("expected no-match error, got %v", err)
	}
}

func TestSelectMatchingBackupFilesHandlesUnicodeAndSpaces(t *testing.T) {
	source := t.TempDir()
	name := "中文 文件.txt"
	writeTestBackupFile(t, filepath.Join(source, "子目录", name), "content")
	selection, err := selectMatchingBackupFiles(
		[]string{source},
		[]string{"*.txt"},
		false,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.ToSlash(filepath.Join(filepath.Base(source), "子目录", name))
	if len(selection.RelativeFiles) != 1 || selection.RelativeFiles[0] != want {
		t.Fatalf("matched files = %#v, want [%s]", selection.RelativeFiles, want)
	}
}

func TestSelectMatchingBackupFilesAppliesExclusionsAfterMatches(t *testing.T) {
	source := t.TempDir()
	writeTestBackupFile(t, filepath.Join(source, "keep.txt"), "keep")
	writeTestBackupFile(t, filepath.Join(source, "private.txt"), "private")
	writeTestBackupFile(t, filepath.Join(source, "node_modules", "nested.txt"), "nested")

	selection, err := selectMatchingBackupFiles(
		[]string{source},
		[]string{"*.txt"},
		false,
		[]string{"private.txt", "node_modules"},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.ToSlash(filepath.Join(filepath.Base(source), "keep.txt"))
	if len(selection.RelativeFiles) != 1 || selection.RelativeFiles[0] != want {
		t.Fatalf("matched files = %#v, want [%s]", selection.RelativeFiles, want)
	}
}

func TestSelectMatchingBackupFilesSupportsExclusionNegation(t *testing.T) {
	source := t.TempDir()
	writeTestBackupFile(t, filepath.Join(source, "keep.txt"), "keep")
	writeTestBackupFile(t, filepath.Join(source, "notes.txt"), "notes")

	selection, err := selectMatchingBackupFiles(
		[]string{source},
		[]string{"*.txt"},
		false,
		[]string{"*.txt", "!keep.txt"},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.ToSlash(filepath.Join(filepath.Base(source), "keep.txt"))
	if len(selection.RelativeFiles) != 1 || selection.RelativeFiles[0] != want {
		t.Fatalf("matched files = %#v, want [%s]", selection.RelativeFiles, want)
	}
}

func TestWriteBackupFileManifestPersistsOneVerbatimPathPerLine(t *testing.T) {
	manifest, err := writeBackupFileManifest(
		t.TempDir(),
		[]string{"source/a.txt", "source/中文 文件.txt"},
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Remove(manifest)
	})
	data, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "source/a.txt\nsource/中文 文件.txt\n" {
		t.Fatalf("unexpected manifest: %q", string(data))
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(manifest)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("manifest mode = %04o, want 0600", info.Mode().Perm())
		}
	}
}

func writeTestBackupFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
