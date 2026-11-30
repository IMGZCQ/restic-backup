# Contributing

感谢你愿意改进 Restic Backup。提交代码前，请先确认改动范围清晰，并且不会
把真实仓库密码、SSH 凭据、Webhook 地址、设备 IP、验收数据或用户文件带进
仓库。

## Development setup

Requirements:

- Go 1.24 or newer
- Node.js 20 or newer
- npm
- A restic 0.19.1 executable for integration testing

Run the unit tests:

```powershell
Set-Location bridge
$env:GOCACHE = (Resolve-Path ..\.gocache).Path
$env:GOTMPDIR = (Resolve-Path ..\.gotmp).Path
$env:TMP = (Resolve-Path ..\.tmp).Path
$env:TEMP = $env:TMP
go test -count=1 ./...

Set-Location ..\web
npm test
npm run build
```

Build the bridge and run the UI locally:

```powershell
Set-Location bridge
go build -o ..\.tmp\mdesk-restic.exe .
Set-Location ..
.\.tmp\mdesk-restic.exe `
  --addr 127.0.0.1:18082 `
  --public web\dist `
  --data .mdesk-data `
  --restic .test-tools\restic.exe
```

Open `http://127.0.0.1:18082/`. TCP is only a local development transport.
Packaged MPK and FPK builds use a Unix Domain Socket.

## Pull requests

- Explain the user-visible behavior and any migration impact.
- Add or update tests for behavior changes.
- Keep credentials and machine-specific data out of code, logs, and screenshots.
- Update documentation when a feature, limit, or workflow changes.
- Do not include generated packages or local acceptance artifacts.

By contributing, you agree that your contribution is licensed under the MIT
License used by this project.
