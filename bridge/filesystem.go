package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const maxFilesystemEntries = 1000

type filesystemEntry struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Kind     string `json:"kind"`
	Size     int64  `json:"size"`
	Modified string `json:"modified,omitempty"`
	Symlink  bool   `json:"symlink,omitempty"`
}

type filesystemListing struct {
	Path      string            `json:"path"`
	Parent    string            `json:"parent,omitempty"`
	Entries   []filesystemEntry `json:"entries"`
	Truncated bool              `json:"truncated"`
}

type createFilesystemDirectoryRequest struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

func listFilesystem(requestedPath string) (filesystemListing, error) {
	requestedPath = strings.TrimSpace(requestedPath)
	if requestedPath == "" {
		return filesystemListing{}, errors.New("filesystem path is required")
	}
	if strings.ContainsRune(requestedPath, '\x00') || !filepath.IsAbs(requestedPath) {
		return filesystemListing{}, errors.New("filesystem path must be absolute")
	}

	currentPath := filepath.Clean(requestedPath)
	info, err := os.Stat(currentPath)
	if err != nil {
		return filesystemListing{}, err
	}
	if !info.IsDir() {
		return filesystemListing{}, errors.New("filesystem path is not a directory")
	}

	directoryEntries, err := os.ReadDir(currentPath)
	if err != nil {
		return filesystemListing{}, err
	}

	truncated := len(directoryEntries) > maxFilesystemEntries
	if truncated {
		directoryEntries = directoryEntries[:maxFilesystemEntries]
	}

	entries := make([]filesystemEntry, 0, len(directoryEntries))
	for _, directoryEntry := range directoryEntries {
		entryPath := filepath.Join(currentPath, directoryEntry.Name())
		entryInfo, infoErr := directoryEntry.Info()
		if infoErr != nil {
			continue
		}
		isSymlink := directoryEntry.Type()&os.ModeSymlink != 0
		if isSymlink {
			linkInfo, linkErr := os.Stat(entryPath)
			if linkErr != nil {
				entries = append(entries, filesystemEntry{
					Name:    directoryEntry.Name(),
					Path:    entryPath,
					Kind:    "other",
					Symlink: true,
				})
				continue
			}
			entryInfo = linkInfo
		}

		kind := "file"
		size := entryInfo.Size()
		if entryInfo.IsDir() {
			kind = "directory"
			size = 0
		} else if !entryInfo.Mode().IsRegular() {
			kind = "other"
			size = 0
		}
		entries = append(entries, filesystemEntry{
			Name:     directoryEntry.Name(),
			Path:     entryPath,
			Kind:     kind,
			Size:     size,
			Modified: entryInfo.ModTime().UTC().Format(time.RFC3339),
			Symlink:  isSymlink,
		})
	}

	sort.SliceStable(entries, func(i, j int) bool {
		leftDirectory := entries[i].Kind == "directory"
		rightDirectory := entries[j].Kind == "directory"
		if leftDirectory != rightDirectory {
			return leftDirectory
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	parentPath := filepath.Dir(currentPath)
	if parentPath == currentPath {
		parentPath = ""
	}
	return filesystemListing{
		Path:      currentPath,
		Parent:    parentPath,
		Entries:   entries,
		Truncated: truncated,
	}, nil
}

func createFilesystemDirectory(parentPath, name string) (string, error) {
	parentPath = strings.TrimSpace(parentPath)
	if parentPath == "" {
		return "", errors.New("filesystem path is required")
	}
	if strings.ContainsRune(parentPath, '\x00') || !filepath.IsAbs(parentPath) {
		return "", errors.New("filesystem path must be absolute")
	}

	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("directory name is required")
	}
	if name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00\r\n") || len([]byte(name)) > 255 {
		return "", errors.New("directory name is invalid")
	}

	parentPath = filepath.Clean(parentPath)
	parentInfo, err := os.Stat(parentPath)
	if err != nil {
		return "", err
	}
	if !parentInfo.IsDir() {
		return "", errors.New("filesystem path is not a directory")
	}

	createdPath := filepath.Join(parentPath, name)
	if err := os.Mkdir(createdPath, 0o700); err != nil {
		return "", err
	}
	return createdPath, nil
}

func (h *appHandler) handleFilesystem(w http.ResponseWriter, r *http.Request, segments []string) {
	if len(segments) == 2 && segments[1] == "directory" {
		h.handleCreateFilesystemDirectory(w, r)
		return
	}
	if len(segments) != 1 {
		writeError(w, http.StatusNotFound, "API endpoint not found")
		return
	}
	if h.service.runtimeMode == "package" {
		writeError(w, http.StatusForbidden, "filesystem browsing is unavailable in package mode")
		return
	}
	if !requireMethod(w, r, http.MethodGet) {
		return
	}

	listing, err := listFilesystem(r.URL.Query().Get("path"))
	if err == nil {
		writeJSON(w, http.StatusOK, listing)
		return
	}

	switch {
	case errors.Is(err, os.ErrNotExist):
		writeError(w, http.StatusNotFound, "filesystem path not found")
	case errors.Is(err, os.ErrPermission):
		writeError(w, http.StatusForbidden, "filesystem path is not accessible")
	case strings.Contains(err.Error(), "filesystem path"):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("list filesystem path: %v", safeJobText(err.Error())))
	}
}

func (h *appHandler) handleCreateFilesystemDirectory(w http.ResponseWriter, r *http.Request) {
	if h.service.runtimeMode == "package" {
		writeError(w, http.StatusForbidden, "filesystem browsing is unavailable in package mode")
		return
	}
	if !requireMethod(w, r, http.MethodPost) {
		return
	}

	var request createFilesystemDirectoryRequest
	if err := readJSON(w, r, &request); err != nil {
		return
	}

	createdPath, err := createFilesystemDirectory(request.Path, request.Name)
	if err == nil {
		writeJSON(w, http.StatusCreated, map[string]string{"path": createdPath})
		return
	}

	switch {
	case errors.Is(err, os.ErrNotExist):
		writeError(w, http.StatusNotFound, "filesystem path not found")
	case errors.Is(err, os.ErrPermission):
		writeError(w, http.StatusForbidden, "filesystem directory is not writable")
	case errors.Is(err, os.ErrExist):
		writeError(w, http.StatusConflict, "directory already exists")
	case strings.Contains(err.Error(), "filesystem path"),
		strings.Contains(err.Error(), "directory name"):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("create filesystem directory: %v", safeJobText(err.Error())))
	}
}
