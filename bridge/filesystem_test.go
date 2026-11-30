package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestListFilesystemSortsDirectoriesFirstAndIncludesMetadata(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "zeta"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "alpha"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "readme.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	listing, err := listFilesystem(root)
	if err != nil {
		t.Fatalf("listFilesystem: %v", err)
	}
	if listing.Path != filepath.Clean(root) {
		t.Fatalf("path = %q, want %q", listing.Path, filepath.Clean(root))
	}
	if listing.Parent != filepath.Dir(filepath.Clean(root)) {
		t.Fatalf("parent = %q, want %q", listing.Parent, filepath.Dir(filepath.Clean(root)))
	}
	if listing.Truncated {
		t.Fatal("small directory unexpectedly marked as truncated")
	}
	if len(listing.Entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(listing.Entries))
	}
	if listing.Entries[0].Name != "alpha" || listing.Entries[0].Kind != "directory" {
		t.Fatalf("first entry = %+v, want alpha directory", listing.Entries[0])
	}
	if listing.Entries[1].Name != "zeta" || listing.Entries[1].Kind != "directory" {
		t.Fatalf("second entry = %+v, want zeta directory", listing.Entries[1])
	}
	if listing.Entries[2].Name != "readme.txt" || listing.Entries[2].Kind != "file" {
		t.Fatalf("third entry = %+v, want readme file", listing.Entries[2])
	}
	if listing.Entries[2].Size != 5 {
		t.Fatalf("file size = %d, want 5", listing.Entries[2].Size)
	}
	if listing.Entries[2].Modified == "" {
		t.Fatal("file modified time is empty")
	}
}

func TestListFilesystemRejectsInvalidPaths(t *testing.T) {
	if _, err := listFilesystem(""); err == nil || !strings.Contains(err.Error(), "required") {
		t.Fatalf("empty path error = %v, want required error", err)
	}
	if _, err := listFilesystem("relative/path"); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("relative path error = %v, want absolute error", err)
	}
	if _, err := listFilesystem(filepath.Join(t.TempDir(), "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing path error = %v, want os.ErrNotExist", err)
	}

	filePath := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(filePath, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := listFilesystem(filePath); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("file path error = %v, want not a directory error", err)
	}
}

func TestListFilesystemCapsEntries(t *testing.T) {
	root := t.TempDir()
	for index := 0; index <= maxFilesystemEntries; index++ {
		name := filepath.Join(root, fmt.Sprintf("entry-%04d", index))
		if err := os.WriteFile(name, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	listing, err := listFilesystem(root)
	if err != nil {
		t.Fatalf("listFilesystem: %v", err)
	}
	if !listing.Truncated {
		t.Fatal("large directory was not marked as truncated")
	}
	if len(listing.Entries) != maxFilesystemEntries {
		t.Fatalf("entries = %d, want cap %d", len(listing.Entries), maxFilesystemEntries)
	}
}

func TestCreateFilesystemDirectory(t *testing.T) {
	root := t.TempDir()

	createdPath, err := createFilesystemDirectory(root, " new-folder ")
	if err != nil {
		t.Fatalf("createFilesystemDirectory: %v", err)
	}
	if createdPath != filepath.Join(root, "new-folder") {
		t.Fatalf("created path = %q, want %q", createdPath, filepath.Join(root, "new-folder"))
	}
	info, err := os.Stat(createdPath)
	if err != nil {
		t.Fatalf("stat created directory: %v", err)
	}
	if !info.IsDir() {
		t.Fatal("created path is not a directory")
	}

	if _, err := createFilesystemDirectory(root, "new-folder"); !errors.Is(err, os.ErrExist) {
		t.Fatalf("duplicate directory error = %v, want os.ErrExist", err)
	}
	if _, err := createFilesystemDirectory(root, "../outside"); err == nil || !strings.Contains(err.Error(), "directory name is invalid") {
		t.Fatalf("invalid directory name error = %v, want invalid name", err)
	}
	if _, err := createFilesystemDirectory(root, "."); err == nil || !strings.Contains(err.Error(), "directory name is invalid") {
		t.Fatalf("dot directory name error = %v, want invalid name", err)
	}
	if _, err := createFilesystemDirectory(filepath.Join(root, "missing"), "child"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing parent error = %v, want os.ErrNotExist", err)
	}
}

func TestFilesystemAPIValidationAndSuccess(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	publicDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(publicDir, "index.html"), []byte("<!doctype html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	handler, err := newHandler(publicDir, "", &service{version: "test"})
	if err != nil {
		t.Fatalf("newHandler: %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, "/api/filesystem?path="+root, nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET filesystem = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var listing filesystemListing
	if err := json.Unmarshal(recorder.Body.Bytes(), &listing); err != nil {
		t.Fatalf("decode filesystem response: %v", err)
	}
	if listing.Path != filepath.Clean(root) || len(listing.Entries) != 1 {
		t.Fatalf("unexpected filesystem response: %+v", listing)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/filesystem?path="+root, nil)
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST filesystem = %d, want %d", recorder.Code, http.StatusMethodNotAllowed)
	}

	request = httptest.NewRequest(http.MethodGet, "/api/filesystem?path=relative", nil)
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("relative filesystem path = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}

func TestCreateFilesystemDirectoryAPI(t *testing.T) {
	root := t.TempDir()
	publicDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(publicDir, "index.html"), []byte("<!doctype html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	handler, err := newHandler(publicDir, "", &service{version: "test"})
	if err != nil {
		t.Fatalf("newHandler: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/filesystem/directory", strings.NewReader(
		`{"path":`+strconv.Quote(root)+`,"name":"created"}`,
	))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("POST filesystem directory = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var response map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode create directory response: %v", err)
	}
	if response["path"] != filepath.Join(root, "created") {
		t.Fatalf("created path = %q, want %q", response["path"], filepath.Join(root, "created"))
	}

	request = httptest.NewRequest(http.MethodPost, "/api/filesystem/directory", strings.NewReader(
		`{"path":`+strconv.Quote(root)+`,"name":"created"}`,
	))
	request.Header.Set("Content-Type", "application/json")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("duplicate filesystem directory = %d, want %d", recorder.Code, http.StatusConflict)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/filesystem/directory", strings.NewReader(
		`{"path":`+strconv.Quote(root)+`,"name":"../outside"}`,
	))
	request.Header.Set("Content-Type", "application/json")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid filesystem directory name = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}

func TestFilesystemAPIIsForbiddenInPackageMode(t *testing.T) {
	publicDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(publicDir, "index.html"), []byte("<!doctype html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	handler, err := newHandler(publicDir, "", &service{
		version:     "test",
		runtimeMode: "package",
	})
	if err != nil {
		t.Fatalf("newHandler: %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, "/api/filesystem?path=/", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("GET filesystem in package mode = %d, want %d", recorder.Code, http.StatusForbidden)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/filesystem/directory", strings.NewReader(
		`{"path":"/","name":"test"}`,
	))
	request.Header.Set("Content-Type", "application/json")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("POST filesystem directory in package mode = %d, want %d", recorder.Code, http.StatusForbidden)
	}
}
