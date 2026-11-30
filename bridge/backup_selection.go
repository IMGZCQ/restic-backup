package main

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

type matchingBackupSelection struct {
	WorkingDir    string
	RelativeFiles []string
}

func validateMatchPattern(pattern string) error {
	pattern = filepath.ToSlash(strings.TrimSpace(pattern))
	if pattern == "" {
		return nil
	}
	if _, err := path.Match(pattern, ""); err != nil {
		return fmt.Errorf("invalid match pattern %q: %w", pattern, err)
	}
	return nil
}

func selectMatchingBackupFiles(
	paths []string,
	patterns []string,
	caseInsensitive bool,
	excludes []string,
) (matchingBackupSelection, error) {
	if len(patterns) == 0 {
		return matchingBackupSelection{}, errors.New("provide at least one match pattern")
	}
	workingDir, relativeRoots, err := prepareBackupInvocation(paths)
	if err != nil {
		return matchingBackupSelection{}, err
	}
	normalizedPatterns := make([]string, 0, len(patterns))
	for _, pattern := range patterns {
		pattern = filepath.ToSlash(strings.TrimSpace(pattern))
		if pattern == "" {
			continue
		}
		if caseInsensitive {
			pattern = strings.ToLower(pattern)
		}
		normalizedPatterns = append(normalizedPatterns, pattern)
	}
	if len(normalizedPatterns) == 0 {
		return matchingBackupSelection{}, errors.New("provide at least one match pattern")
	}

	selected := make(map[string]struct{})
	for index, sourcePath := range paths {
		sourcePath = filepath.Clean(sourcePath)
		relativeRoot := relativeRoots[index]
		info, err := os.Stat(sourcePath)
		if err != nil {
			return matchingBackupSelection{}, fmt.Errorf("inspect backup source %s: %w", sourcePath, err)
		}
		if !info.IsDir() {
			if backupFileMatches(
				filepath.Base(sourcePath),
				filepath.Base(sourcePath),
				relativeRoot,
				normalizedPatterns,
				caseInsensitive,
			) && !backupFileExcluded(
				filepath.Base(sourcePath),
				filepath.Base(sourcePath),
				relativeRoot,
				excludes,
			) {
				selected[sourcePath] = struct{}{}
			}
			continue
		}

		walkErr := filepath.WalkDir(sourcePath, func(currentPath string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return fmt.Errorf("scan backup source %s: %w", currentPath, walkErr)
			}
			if entry.IsDir() {
				return nil
			}
			relativeToSource, err := filepath.Rel(sourcePath, currentPath)
			if err != nil {
				return fmt.Errorf("resolve source-relative path for %s: %w", currentPath, err)
			}
			relativeToWorkingDir, err := filepath.Rel(workingDir, currentPath)
			if err != nil {
				return fmt.Errorf("resolve backup-relative path for %s: %w", currentPath, err)
			}
			if backupFileMatches(
				entry.Name(),
				relativeToSource,
				relativeToWorkingDir,
				normalizedPatterns,
				caseInsensitive,
			) && !backupFileExcluded(
				entry.Name(),
				relativeToSource,
				relativeToWorkingDir,
				excludes,
			) {
				selected[currentPath] = struct{}{}
			}
			return nil
		})
		if walkErr != nil {
			return matchingBackupSelection{}, walkErr
		}
	}

	absoluteFiles := make([]string, 0, len(selected))
	for file := range selected {
		absoluteFiles = append(absoluteFiles, file)
	}
	sort.Slice(absoluteFiles, func(i, j int) bool {
		return filepath.ToSlash(absoluteFiles[i]) < filepath.ToSlash(absoluteFiles[j])
	})
	if len(absoluteFiles) == 0 {
		return matchingBackupSelection{}, errors.New(
			"no files matched the configured patterns after applying exclusions",
		)
	}

	relativeFiles := make([]string, 0, len(absoluteFiles))
	for _, file := range absoluteFiles {
		if strings.ContainsAny(file, "\r\n") {
			return matchingBackupSelection{}, fmt.Errorf(
				"matched file name contains a newline and cannot be selected: %s",
				file,
			)
		}
		relative, err := filepath.Rel(workingDir, file)
		if err != nil || filepath.IsAbs(relative) ||
			relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return matchingBackupSelection{}, fmt.Errorf(
				"matched file is outside the backup working directory: %s",
				file,
			)
		}
		relativeFiles = append(relativeFiles, filepath.ToSlash(relative))
	}
	return matchingBackupSelection{
		WorkingDir:    workingDir,
		RelativeFiles: relativeFiles,
	}, nil
}

func backupFileMatches(
	baseName string,
	relativeToSource string,
	relativeToWorkingDir string,
	patterns []string,
	caseInsensitive bool,
) bool {
	baseName = filepath.ToSlash(baseName)
	pathCandidates := make([]string, 0, 2)
	for _, value := range []string{relativeToSource, relativeToWorkingDir} {
		value = filepath.ToSlash(value)
		if value != "" && value != "." {
			pathCandidates = append(pathCandidates, value)
		}
	}
	if caseInsensitive {
		baseName = strings.ToLower(baseName)
		for index := range pathCandidates {
			pathCandidates[index] = strings.ToLower(pathCandidates[index])
		}
	}

	for _, pattern := range patterns {
		if strings.Contains(pattern, "/") {
			for _, candidate := range pathCandidates {
				if matched, _ := path.Match(pattern, candidate); matched {
					return true
				}
			}
			continue
		}
		if matched, _ := path.Match(pattern, baseName); matched {
			return true
		}
	}
	return false
}

func backupFileExcluded(
	baseName string,
	relativeToSource string,
	relativeToWorkingDir string,
	patterns []string,
) bool {
	baseName = filepath.ToSlash(baseName)
	pathCandidates := make([]string, 0, 2)
	for _, value := range []string{relativeToSource, relativeToWorkingDir} {
		value = filepath.ToSlash(value)
		if value != "" && value != "." {
			pathCandidates = append(pathCandidates, value)
		}
	}

	excluded := false
	for _, rawPattern := range patterns {
		pattern := filepath.ToSlash(strings.TrimSpace(rawPattern))
		if pattern == "" {
			continue
		}
		include := strings.HasPrefix(pattern, "!")
		if include {
			pattern = strings.TrimPrefix(pattern, "!")
			if pattern == "" {
				continue
			}
		}
		matched := false
		if strings.Contains(pattern, "/") {
			for _, candidate := range pathCandidates {
				if pathOrParentMatches(pattern, candidate) {
					matched = true
					break
				}
			}
		} else {
			if matched, _ = path.Match(pattern, baseName); !matched {
				for _, candidate := range pathCandidates {
					for _, component := range strings.Split(candidate, "/") {
						if matched, _ = path.Match(pattern, component); matched {
							break
						}
					}
					if matched {
						break
					}
				}
			}
		}
		if matched {
			excluded = !include
		}
	}
	return excluded
}

func pathOrParentMatches(pattern, candidate string) bool {
	candidate = strings.Trim(filepath.ToSlash(candidate), "/")
	for candidate != "" && candidate != "." {
		if matched, _ := path.Match(pattern, candidate); matched {
			return true
		}
		parent := path.Dir(candidate)
		if parent == "." || parent == candidate {
			return false
		}
		candidate = parent
	}
	return false
}

func writeBackupFileManifest(directory string, files []string) (string, error) {
	if len(files) == 0 {
		return "", errors.New("cannot write an empty backup file manifest")
	}
	file, err := os.CreateTemp(directory, ".restic-backup-match-*.manifest")
	if err != nil {
		return "", fmt.Errorf("create backup file manifest: %w", err)
	}
	name := file.Name()
	cleanup := func() {
		_ = file.Close()
		_ = os.Remove(name)
	}
	if err := file.Chmod(0o600); err != nil {
		cleanup()
		return "", fmt.Errorf("protect backup file manifest: %w", err)
	}
	writer := bufio.NewWriter(file)
	for _, path := range files {
		if strings.ContainsAny(path, "\r\n") {
			cleanup()
			return "", fmt.Errorf("backup file manifest path contains a newline: %s", path)
		}
		if _, err := writer.WriteString(path + "\n"); err != nil {
			cleanup()
			return "", fmt.Errorf("write backup file manifest: %w", err)
		}
	}
	if err := writer.Flush(); err != nil {
		cleanup()
		return "", fmt.Errorf("flush backup file manifest: %w", err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(name)
		return "", fmt.Errorf("close backup file manifest: %w", err)
	}
	return name, nil
}

func backupExcludeArgs(excludes []string) []string {
	args := make([]string, 0, len(excludes)*2)
	for _, pattern := range excludes {
		args = append(args, "--exclude", pattern)
	}
	return args
}
