# 开发指南

## 环境要求

- Go 1.24+
- Node.js 20+
- npm
- restic 0.19.1，用于真实集成测试
- Windows、Linux 或 macOS 开发环境

MPK 打包还需要 MDesk MPK packer；FPK 构建脚本面向 fnOS FPK 目录结构。

## 目录

```text
bridge/   Go HTTP API、restic 进程管理、任务和调度
web/      Vue 3 + Vite 前端
stage/    MPK 暂存目录（生成物，不提交）
fpk/      FPK manifest、生命周期脚本和运行时文件
dist/     本地构建安装包（不提交）
scripts/ 构建、截图和端到端辅助脚本
docs/    用户、架构和安全文档
```

## 前端

```powershell
Set-Location web
npm ci
npm test
npm run build
```

开发模式可运行：

```powershell
npm run dev
```

Vite 页面使用相对 `/api/...` 路径。单独预览静态页面时，需要同时启动 bridge
或通过浏览器拦截 API 请求。

## Bridge

```powershell
Set-Location bridge
$env:GOCACHE = (Resolve-Path ..\.gocache).Path
$env:GOTMPDIR = (Resolve-Path ..\.gotmp).Path
$env:TMP = (Resolve-Path ..\.tmp).Path
$env:TEMP = $env:TMP
go test -count=1 ./...
go build -o ..\.tmp\mdesk-restic.exe .
```

本机开发可使用 TCP：

```powershell
Set-Location ..
.\.tmp\mdesk-restic.exe `
  --addr 127.0.0.1:18082 `
  --public web\dist `
  --data .mdesk-data `
  --restic .test-tools\restic.exe
```

正式包使用 `--socket` 或 `MDESK_SOCKET`，不依赖 TCP 端口。

## API 约定

主要资源：

- `GET /api/system`
- `GET /api/repositories`
- `POST /api/repositories`
- `GET /api/repositories/{id}/snapshots`
- `GET /api/repositories/{id}/snapshots/{snapshot}/entries`
- `POST /api/repositories/{id}/restore`
- `GET|POST /api/repositories/{id}/tasks`
- `GET /api/jobs`
- `GET|PUT /api/settings`

响应始终使用 JSON；204 表示没有响应体。前端错误会经过
`web/src/error-message.js` 转换为可操作的中文提示。

## MPK

先构建 `web/dist` 和 Linux amd64 bridge，再同步到 `stage/`。当前项目已有
完整的暂存目录流程，打包命令示例：

```powershell
python scripts\check-version.py --require-stage
$packer = "..\www\developer\mpk\mpkpack-windows-amd64.exe"
& $packer validate .\stage
& $packer build .\stage `
  --output .\dist\mdesk.backup.restic-0.2.29-amd64.mpk `
  --force
& $packer validate .\dist\mdesk.backup.restic-0.2.29-amd64.mpk
```

路径要按实际 MDesk 开发工作区调整。不要把生成物提交到源码仓库。

## FPK

FPK 元数据位于 `fpk/manifest`，版本必须与 bridge 和 Web 包版本保持一致。
构建脚本检查必要文件后生成 `fpk/restic-backup_<version>.fpk`：

```powershell
python scripts\build-fpk.py
```

FPK 以 root 运行。发布前至少验证：

1. 安装、启动、停止和升级。
2. 本机目录、SSH/SFTP 和对象存储连接。
3. 备份任务、手动执行、定时执行和快照上限。
4. 快照浏览、搜索、单文件下载和选择性还原。
5. 删除快照、完整性检查、清理旧快照和 prune。
6. 卸载时“保留数据”和“删除应用数据”两条路径。

## 验证要求

提交前至少运行：

```powershell
Set-Location web
npm test
npm run build

Set-Location ..\bridge
$env:GOCACHE = (Resolve-Path ..\.gocache).Path
$env:GOTMPDIR = (Resolve-Path ..\.gotmp).Path
$env:TMP = (Resolve-Path ..\.tmp).Path
$env:TEMP = $env:TMP
go test -count=1 ./...
```

涉及真实 restic 格式、远端连接、还原路径、删除或 prune 的改动还应增加集成
测试。不得把测试凭据写入源码或提交到 Git。
