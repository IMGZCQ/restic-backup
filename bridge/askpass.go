package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	sshAskpassModeEnv = "MDESK_SSH_ASKPASS"
	sshAskpassFileEnv = "MDESK_SSH_ASKPASS_FILE"
)

func isSSHAskpassInvocation() bool {
	return os.Getenv(sshAskpassModeEnv) == "1"
}

func prepareSSHAskpass(repo repository) (map[string]string, func(), error) {
	noop := func() {}
	if repo.SFTP == nil ||
		normalizeSFTPAuthMode(repo.SFTP.AuthMode, repo.SFTP.IdentityFile) != "password" {
		return nil, noop, nil
	}
	if repo.SSHPassword == "" {
		return nil, noop, errors.New("SSH password is not configured; edit the repository to set it")
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, noop, fmt.Errorf("resolve SSH askpass executable: %w", err)
	}
	tempDir, err := os.MkdirTemp("", "mdesk-restic-askpass-")
	if err != nil {
		return nil, noop, fmt.Errorf("create SSH askpass directory: %w", err)
	}
	cleanup := func() {
		_ = os.RemoveAll(tempDir)
	}
	if err := os.Chmod(tempDir, 0o700); err != nil {
		cleanup()
		return nil, noop, fmt.Errorf("protect SSH askpass directory: %w", err)
	}
	secretPath := filepath.Join(tempDir, "password")
	if err := os.WriteFile(secretPath, []byte(repo.SSHPassword), 0o600); err != nil {
		cleanup()
		return nil, noop, fmt.Errorf("write temporary SSH password: %w", err)
	}
	if err := os.Chmod(secretPath, 0o600); err != nil {
		cleanup()
		return nil, noop, fmt.Errorf("protect temporary SSH password: %w", err)
	}
	return map[string]string{
		"SSH_ASKPASS":         executable,
		"SSH_ASKPASS_REQUIRE": "force",
		"DISPLAY":             "mdesk-restic:0",
		sshAskpassModeEnv:     "1",
		sshAskpassFileEnv:     secretPath,
	}, cleanup, nil
}

func runSSHAskpass() error {
	secretPath := strings.TrimSpace(os.Getenv(sshAskpassFileEnv))
	if secretPath == "" {
		return errors.New("SSH askpass secret path is missing")
	}
	info, err := os.Stat(secretPath)
	if err != nil {
		return errors.New("SSH askpass secret is unavailable")
	}
	if !info.Mode().IsRegular() {
		return errors.New("SSH askpass secret is not a regular file")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return errors.New("SSH askpass secret permissions are too broad")
	}
	if info.Size() > 4096 {
		return errors.New("SSH askpass secret is too large")
	}
	data, err := os.ReadFile(secretPath)
	if err != nil || len(data) == 0 {
		return errors.New("SSH askpass secret could not be read")
	}
	secret := string(data)
	if strings.ContainsAny(secret, "\x00\r\n") {
		return errors.New("SSH askpass secret contains unsupported characters")
	}
	_, err = fmt.Fprintln(os.Stdout, secret)
	return err
}
