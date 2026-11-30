package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRepositoryAnnotationContent(t *testing.T) {
	now := time.Date(2026, 11, 25, 9, 8, 7, 0, time.FixedZone("CST", 8*60*60))
	content := repositoryAnnotationContent(
		"米恋泥仓库",
		"0123456789abcdef",
		"0.2.12",
		"restic 0.18.0",
		now,
	)
	for _, expected := range []string{
		"本目录是由 Restic备份 创建的备份仓库",
		"说明文件版本：1",
		"仓库显示名称：米恋泥仓库",
		"Restic 仓库 ID：0123456789abcdef",
		"创建时间：2026-11-25 09:08:07 +08:00",
		"创建应用：Restic Backup 0.2.12",
		"Restic 版本：restic 0.18.0",
		"6. 迁移或复制仓库时，请完整复制整个仓库目录，不要只复制其中一部分。",
		"作  者：米恋泥",
		"企鹅群：1039270739",
	} {
		if !strings.Contains(content, expected) {
			t.Fatalf("repository description does not contain %q:\n%s", expected, content)
		}
	}
	for _, removed := range []string{
		"安全提示",
		"本说明文件由应用生成",
		"仓库显示名称只用于 Restic Backup 中标识仓库",
		"官方 restic 文档",
	} {
		if strings.Contains(content, removed) {
			t.Fatalf("repository description still contains removed text %q:\n%s", removed, content)
		}
	}
}

func TestInitWritesAndOverwritesRepositoryAnnotation(t *testing.T) {
	repositoryDir := filepath.Join(t.TempDir(), "repository")
	if err := os.MkdirAll(repositoryDir, 0o700); err != nil {
		t.Fatal(err)
	}
	annotationPath := filepath.Join(repositoryDir, repositoryAnnotationFilename)
	if err := os.WriteFile(annotationPath, []byte("old description"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newAnnotationTestService(t, repositoryDir)
	repo, err := service.store.createRepository(
		"Annotation repository",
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
	outcome, err := service.runSimpleJob(
		context.Background(),
		"annotation-init",
		repo,
		"initialize repository",
		"init",
	)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Warning != "" {
		t.Fatalf("unexpected init warning: %s", outcome.Warning)
	}
	data, err := os.ReadFile(annotationPath)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if strings.Contains(content, "old description") {
		t.Fatal("existing repository description was not overwritten")
	}
	if !strings.Contains(content, "创建应用：Restic Backup test-version") {
		t.Fatalf("unexpected repository description:\n%s", content)
	}
	for _, expected := range []string{
		"仓库显示名称：Annotation repository",
		"Restic 仓库 ID：0123456789abcdef",
		"Restic 版本：restic test",
	} {
		if !strings.Contains(content, expected) {
			t.Fatalf("repository description does not contain %q:\n%s", expected, content)
		}
	}
	if !fileExists(filepath.Join(repositoryDir, ".fake-initialized")) {
		t.Fatal("fake restic repository was not initialized")
	}
}

func TestFailedInitDoesNotWriteRepositoryAnnotation(t *testing.T) {
	repositoryDir := filepath.Join(t.TempDir(), "repository")
	if err := os.MkdirAll(repositoryDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repositoryDir, ".fake-fail-init"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newAnnotationTestService(t, repositoryDir)
	repo, err := service.store.createRepository(
		"Failed annotation repository",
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
	if _, err := service.runSimpleJob(
		context.Background(),
		"annotation-failed-init",
		repo,
		"initialize repository",
		"init",
	); err == nil {
		t.Fatal("expected init failure")
	}
	if fileExists(filepath.Join(repositoryDir, repositoryAnnotationFilename)) {
		t.Fatal("repository description was written after a failed init")
	}
}

func TestRepositoryAnnotationUsesUnknownIDWhenConfigReadFails(t *testing.T) {
	repositoryDir := filepath.Join(t.TempDir(), "repository")
	if err := os.MkdirAll(repositoryDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repositoryDir, ".fake-connection-error"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newAnnotationTestService(t, repositoryDir)
	repo, err := service.store.createRepository(
		"Config unavailable repository",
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
	outcome, err := service.runSimpleJob(
		context.Background(),
		"annotation-config-unavailable",
		repo,
		"initialize repository",
		"init",
	)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Warning != "" {
		t.Fatalf("unexpected init warning: %s", outcome.Warning)
	}
	data, err := os.ReadFile(filepath.Join(repositoryDir, repositoryAnnotationFilename))
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if !strings.Contains(content, "Restic 仓库 ID：unknown") {
		t.Fatalf("expected unknown repository ID:\n%s", content)
	}
	if !fileExists(filepath.Join(repositoryDir, ".fake-initialized")) {
		t.Fatal("initialized repository was damaged when config read failed")
	}
}

func TestAnnotationWriteFailureKeepsInitializedRepositoryAndReturnsWarning(t *testing.T) {
	repositoryDir := filepath.Join(t.TempDir(), "repository")
	blockedTarget := filepath.Join(repositoryDir, repositoryAnnotationFilename)
	if err := os.MkdirAll(blockedTarget, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blockedTarget, "keep"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newAnnotationTestService(t, repositoryDir)
	repo, err := service.store.createRepository(
		"Annotation warning repository",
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
	outcome, err := service.runSimpleJob(
		context.Background(),
		"annotation-warning-init",
		repo,
		"initialize repository",
		"init",
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(outcome.Warning, "repository description could not be written") {
		t.Fatalf("expected repository description warning, got %q", outcome.Warning)
	}
	if !fileExists(filepath.Join(repositoryDir, ".fake-initialized")) {
		t.Fatal("initialized repository was removed or damaged after annotation failure")
	}
}

func TestRepositoryAnnotationSkipsObjectStorage(t *testing.T) {
	client := &resticClient{path: os.Args[0]}
	supported, err := client.writeRepositoryAnnotation(
		context.Background(),
		repository{repositoryRecord: repositoryRecord{Location: "s3:https://example.test/bucket"}},
		"test",
		"restic test",
		time.Now(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if supported {
		t.Fatal("object storage must not be treated as a writable filesystem repository")
	}
}

func TestSFTPRepositoryDescriptionCommandUsesRepositorySSHSettings(t *testing.T) {
	const sshPassword = "ssh-password-must-not-appear"
	repo := repository{
		repositoryRecord: repositoryRecord{
			Location: "sftp:backup@example.test:/srv/restic repo",
			SFTP: &sftpRecord{
				Port:             5354,
				AuthMode:         "password",
				AcceptNewHostKey: true,
			},
		},
		SSHPassword: sshPassword,
	}
	knownHosts := filepath.Join(t.TempDir(), "known hosts", "known_hosts")
	args, err := sshRepositoryFileWriteArgs(repo, knownHosts)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, "\x00")
	for _, expected := range []string{
		"BatchMode=no",
		"PreferredAuthentications=password",
		"NumberOfPasswordPrompts=1",
		"UserKnownHostsFile=" + knownHosts,
		"StrictHostKeyChecking=accept-new",
		"5354",
		"--\x00backup@example.test",
		"cat > '/srv/restic repo/本目录说明.txt'",
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("SSH description command does not contain %q: %#v", expected, args)
		}
	}
	if strings.Contains(joined, sshPassword) {
		t.Fatal("SSH password leaked into the SSH description command")
	}
}

func TestSFTPRepositoryDescriptionCommandQuotesRemotePath(t *testing.T) {
	repo := repository{
		repositoryRecord: repositoryRecord{
			Location: "sftp:backup@example.test:/srv/it's here",
			SFTP:     &sftpRecord{Port: 22, AuthMode: "agent"},
		},
	}
	args, err := sshRepositoryFileWriteArgs(repo, "")
	if err != nil {
		t.Fatal(err)
	}
	command := args[len(args)-1]
	if command != `umask 022 && cat > '/srv/it'\''s here/本目录说明.txt'` {
		t.Fatalf("unexpected quoted remote command: %q", command)
	}
}

func newAnnotationTestService(t *testing.T, dataDir string) *service {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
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
	return &service{
		version:       "test-version",
		resticVersion: "restic test",
		dataDir:       dataDir,
		store:         store,
		jobs:          jobs,
		restic: &resticClient{
			path:      executable,
			cacheRoot: filepath.Join(dataDir, "cache"),
		},
	}
}
