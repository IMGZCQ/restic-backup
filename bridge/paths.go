package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var safeIDPattern = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,96}$`)

func cleanBasePath(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || value == "/" {
		return ""
	}
	if !strings.HasPrefix(value, "/") {
		value = "/" + value
	}
	return strings.TrimRight(value, "/")
}

func resolveRestic(flagValue string) (string, error) {
	candidates := make([]string, 0, 5)
	if value := strings.TrimSpace(flagValue); value != "" {
		candidates = append(candidates, value)
	}
	if value := strings.TrimSpace(os.Getenv("RESTIC_BIN")); value != "" {
		candidates = append(candidates, value)
	}
	if executable, err := os.Executable(); err == nil {
		dir := filepath.Dir(executable)
		candidates = append(candidates,
			filepath.Join(dir, "restic"),
			filepath.Join(dir, "restic.exe"),
			filepath.Join(dir, "bin", "restic"),
			filepath.Join(dir, "bin", "restic.exe"),
		)
	}
	for _, candidate := range candidates {
		path, err := filepath.Abs(candidate)
		if err != nil {
			continue
		}
		info, err := os.Stat(path)
		if err == nil && !info.IsDir() {
			return path, nil
		}
	}
	if path, err := exec.LookPath("restic"); err == nil {
		return path, nil
	}
	return "", errors.New("restic was not found; place it at bin/restic or set RESTIC_BIN")
}

func atomicWrite(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".restic-write-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(mode); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := replaceFileAtomic(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func validateID(id string) error {
	if !safeIDPattern.MatchString(id) || id == "." || id == ".." || strings.Contains(id, "..") {
		return fmt.Errorf("invalid identifier")
	}
	return nil
}

func ensureAbsolutePath(value string) error {
	if strings.TrimSpace(value) == "" {
		return errors.New("path is required")
	}
	if strings.ContainsAny(value, "\x00\r\n") {
		return errors.New("path contains invalid characters")
	}
	if !filepath.IsAbs(value) {
		return errors.New("path must be absolute")
	}
	return nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
