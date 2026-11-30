package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const repositoryAnnotationFilename = "本目录说明.txt"

func repositoryAnnotationContent(
	repositoryName string,
	repositoryID string,
	version string,
	resticVersion string,
	now time.Time,
) string {
	repositoryName = strings.TrimSpace(repositoryName)
	if repositoryName == "" {
		repositoryName = "未命名仓库"
	}
	repositoryID = strings.TrimSpace(repositoryID)
	if repositoryID == "" {
		repositoryID = "unknown"
	}
	version = strings.TrimSpace(version)
	if version == "" {
		version = "unknown"
	}
	resticVersion = strings.TrimSpace(resticVersion)
	if resticVersion == "" {
		resticVersion = "unknown"
	}
	return fmt.Sprintf(`本目录是由 Restic备份 创建的备份仓库

摘要信息
本目录是 Restic Backup 管理的仓库式加密备份目录，用于保存备份快照、索引、密钥和其他仓库数据。只要完整保留本目录，并在兼容的 Restic 客户端中输入正确的仓库密码，即可重新连接和查看已有快照。

仓库信息
说明文件版本：1
仓库显示名称：%s
Restic 仓库 ID：%s
创建时间：%s
创建应用：Restic Backup %s
Restic 版本：%s

简单说明
1. 请使用 Restic Backup 或兼容的 restic 客户端访问本目录。
2. 连接仓库、创建备份、查看快照或恢复数据时，需要使用本仓库的密码。请妥善保管仓库密码。
3. 恢复时可以选择整个快照，也可以按文件或文件夹选择需要恢复的内容。
4. 请勿手动修改、移动或删除 data、index、keys、snapshots、locks 等目录及其中的文件。
5. 请勿将普通文件直接放入仓库目录，也不要手动编辑仓库内部文件。
6. 迁移或复制仓库时，请完整复制整个仓库目录，不要只复制其中一部分。


维护提示
建议定期检查备份任务是否正常完成，并妥善保存仓库地址、SSH 凭据和仓库密码。删除仓库或仓库中的文件前，请先确认已有可恢复的完整备份。

作  者：米恋泥
企鹅群：1039270739
`, repositoryName, repositoryID, now.Format("2006-01-02 15:04:05 -07:00"), version, resticVersion)
}

func (c *resticClient) writeRepositoryAnnotation(
	ctx context.Context,
	repo repository,
	version string,
	resticVersion string,
	now time.Time,
) (bool, error) {
	switch {
	case filepath.IsAbs(repo.Location):
		content := repositoryAnnotationContent(
			repo.Name,
			c.repositoryConfigID(ctx, repo),
			version,
			resticVersion,
			now,
		)
		return true, writeLocalRepositoryAnnotation(repo.Location, content)
	case strings.HasPrefix(repo.Location, "sftp:"):
		content := repositoryAnnotationContent(
			repo.Name,
			c.repositoryConfigID(ctx, repo),
			version,
			resticVersion,
			now,
		)
		return true, c.writeSFTPRepositoryAnnotation(ctx, repo, content)
	default:
		return false, nil
	}
}

func (c *resticClient) repositoryConfigID(ctx context.Context, repo repository) string {
	run, err := c.run(ctx, repo, nil, "cat", "config")
	if err != nil {
		return "unknown"
	}
	var config struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(strings.Join(run.Stdout, "\n")), &config); err != nil {
		return "unknown"
	}
	repositoryID := strings.TrimSpace(config.ID)
	if repositoryID == "" {
		return "unknown"
	}
	return repositoryID
}

func writeLocalRepositoryAnnotation(repositoryDir, content string) error {
	file, err := os.CreateTemp(repositoryDir, ".mdesk-repository-description-*")
	if err != nil {
		return fmt.Errorf("create repository description file: %w", err)
	}
	tempPath := file.Name()
	defer os.Remove(tempPath)

	if _, err := file.WriteString(content); err != nil {
		_ = file.Close()
		return fmt.Errorf("write repository description file: %w", err)
	}
	if err := file.Chmod(0o644); err != nil {
		_ = file.Close()
		return fmt.Errorf("set repository description permissions: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync repository description file: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close repository description file: %w", err)
	}

	target := filepath.Join(repositoryDir, repositoryAnnotationFilename)
	if err := replaceFileAtomic(tempPath, target); err != nil {
		return fmt.Errorf("replace repository description file: %w", err)
	}
	return nil
}

func (c *resticClient) writeSFTPRepositoryAnnotation(
	ctx context.Context,
	repo repository,
	content string,
) error {
	if err := c.prepareKnownHosts(); err != nil {
		return err
	}
	args, err := sshRepositoryFileWriteArgs(repo, c.knownHostsPath)
	if err != nil {
		return err
	}
	extraEnv, cleanup, err := prepareSSHAskpass(repo)
	if err != nil {
		return err
	}
	defer cleanup()

	executable := strings.TrimSpace(c.sshPath)
	if executable == "" {
		executable = "ssh"
	}
	cmd := exec.CommandContext(ctx, executable, args...)
	configureProcess(cmd)
	cmd.Env = resticEnvironment(repo.BackendEnv, extraEnv)
	cmd.Stdin = strings.NewReader(content)
	output, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	message := safeJobText(string(output))
	if len(message) > 4000 {
		message = message[len(message)-4000:]
	}
	if message == "" {
		message = err.Error()
	}
	return repositoryCommandError(
		repo,
		fmt.Errorf("write repository description over SSH: %s", message),
	)
}

func sshRepositoryFileWriteArgs(repo repository, knownHostsPath string) ([]string, error) {
	username, host, remotePath := parseSFTPTarget(repo.Location)
	if username == "" || host == "" {
		return nil, fmt.Errorf("invalid SFTP repository location")
	}
	if strings.ContainsAny(remotePath, "\x00\r\n") {
		return nil, fmt.Errorf("invalid SFTP repository path")
	}
	target := path.Join(remotePath, repositoryAnnotationFilename)
	command := "umask 022 && cat > " + quotePOSIXShell(target)
	args := append([]string(nil), sftpSSHOptionArgs(repo, knownHostsPath)...)
	args = append(args, "--", username+"@"+host, command)
	return args, nil
}

func quotePOSIXShell(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
