# Restic Backup

**仓库式加密备份，图形化管理 restic。**

![版本](https://img.shields.io/badge/version-0.2.31-2f6f53?style=flat-square)
![平台](https://img.shields.io/badge/platform-MDesk%20MPK%20%2F%20fnOS%20FPK-4b6f8a?style=flat-square)
![Vue](https://img.shields.io/badge/Vue-3.5-42b883?style=flat-square&logo=vue.js&logoColor=white)
![Go](https://img.shields.io/badge/Go-1.24-00ADD8?style=flat-square&logo=go&logoColor=white)

Restic Backup 是基于 [restic](https://github.com/restic/restic) 打造嘅
Vue 3 图形化备份应用。它把本地目录、SSH/SFTP 和对象存储组织成加密仓库，
通过备份任务生成快照，并提供浏览、选择性还原、下载和仓库维护能力。

可打包为 **MDesk MPK** 与 **fnOS FPK**。正式包通过包作用域 Unix Domain
Socket 与前端通信，不开放 TCP 管理端口。

![Restic Backup 总览](docs/screenshots/dashboard-desktop.png)

> 截图使用模拟数据，仅用于界面展示。

## 功能

- 创建或连接已有 restic 仓库
- 仓库密码和无密码模式
- SSH agent、私钥或 SSH 密码认证，支持自定义端口
- 本地、SFTP、S3、REST、B2、Azure、GS、Swift 和 rclone 后端
- 可重复执行嘅备份任务，可手动或按间隔、每日、每周运行
- 标签、排除规则、文件名匹配和单任务快照上限
- 快照列表、详情、懒加载目录浏览和路径搜索
- 整快照还原、选择性还原和单文件浏览器下载
- 删除快照、一次性清理旧快照、完整性检查和 prune
- 仓库健康状态、逾期提醒和可配置 Webhook 通知
- 桌面与移动端响应式 Vue UI

WebDAV 不是 restic 原生后端，但可以先由 rclone 挂载或暴露，再使用
`rclone:` 仓库地址连接。

## 核心概念

**仓库**保存加密数据、索引和快照元数据。创建后仓库位置不可修改。

**备份任务**是可重复执行嘅配置。创建任务不会生成快照；每次成功执行才会
新增快照。

**快照**属于仓库，由一个备份任务在某个时间点产生。删除任务保留历史快照。
删除仓库配置也不会删除远端仓库内嘅实际数据。

```text
Repository
  +-- Backup task A --> snapshot A1, A2, A3...
  +-- Backup task B --> snapshot B1, B2...
```

## 安装与运行

### MDesk MPK

MPK 以 root 运行，由 MDesk 应用中心启动 native bridge 并转发包作用域
Socket。备份和还原范围取决于 root 可访问嘅文件系统。

### fnOS FPK

FPK 同样以 root 运行，使用 fnOS 应用入口和内置路径选择器。卸载时可选择
保留应用数据，或只删除应用配置、任务、保存嘅凭据和缓存。两条路径都不会
删除实际 restic 仓库、快照或用户文件。

## 快速开始

1. 打开“备份仓库”，点击“新建或连接仓库”。
2. 选择本机目录或远端后端，填写仓库位置和凭据。
3. 进入仓库，在“备份任务”页创建任务并选择来源。
4. 点击“立即执行”，或启用定时计划。
5. 在“快照”页浏览结果，按需还原或下载文件。
6. 删除快照后，在“维护”页运行 prune 回收空间。

完整操作说明见 [使用手册](docs/USER-GUIDE.md)。

## 界面预览

| 备份仓库 | 快照与文件浏览 |
| --- | --- |
| ![备份仓库](docs/screenshots/repositories-desktop.png) | ![快照浏览](docs/screenshots/snapshot-browser-desktop.png) |
| <sub>使用模拟数据，仅用于界面展示。</sub> | <sub>使用模拟数据，仅用于界面展示。</sub> |

| 备份任务 | 仓库维护 |
| --- | --- |
| ![备份任务](docs/screenshots/tasks-desktop.png) | ![仓库维护](docs/screenshots/maintenance-desktop.png) |
| <sub>使用模拟数据，仅用于界面展示。</sub> | <sub>使用模拟数据，仅用于界面展示。</sub> |

| 应用设置 | 关于与支持 |
| --- | --- |
| ![应用设置](docs/screenshots/settings-desktop.png) | ![关于与支持](docs/screenshots/about-desktop.png) |
| <sub>使用模拟数据，仅用于界面展示。</sub> | <sub>使用模拟数据，仅用于界面展示。</sub> |

<p align="center">
  <img src="docs/screenshots/dashboard-mobile.png" width="390" alt="Restic Backup 移动端总览">
  <br>
  <sub>移动端总览。使用模拟数据，仅用于界面展示。</sub>
</p>

所有截图均使用 `/mnt/demo/...`、`demo-nas`、`studio-host`、
`objects.example.test` 等模拟值，不包含真实主机、凭据、Webhook 地址或用户数据。

## 更新日志

> 完整版本记录见 [CHANGELOG.md](CHANGELOG.md)。

<details open>
<summary><b>v0.2.31</b> · 修复钉钉加签</summary>

- 修复钉钉机器人加签公式用反了密钥与消息嘅问题。
- 通知标题与正文全部使用友好提示，机器可读字段保持不变。
- 群机器人纯文本里嘅级别标签改为「信息 / 警告 / 错误」。

</details>

<details>
<summary><b>v0.2.29</b> · Webhook 多渠道与错误码提示</summary>

- Webhook 通知支持钉钉、企业微信、飞书和自定义四种渠道，每种渠道固定一条配置。
- 钉钉支持加签密钥，飞书支持签名校验密钥；首次配置留空表示不签名，已保存后留空保存会沿用原密钥。
- 设置页「发送测试」按渠道返回真实结果，并对常见错误码给出中文排查提示。
- 推送失败不再被静默丢弃，日志会记录渠道、事件与脱敏后的原因。
- 配置升级到 schema 4，旧版单一 Webhook 地址自动迁移为「自定义」渠道。
- 打包脚本会校验清单版本与应用内版本一致，避免应用中心与页面显示不同版本。

</details>

<details>
<summary><b>v0.2.28</b> · 任务记录清理</summary>

- 支持删除单条已完成嘅任务记录，也支持一键清空全部已完成记录。
- 删除前弹出确认对话框，只删除记录与日志，不影响仓库、快照和备份任务配置。
- 进行中嘅任务不会被删除，清空时会自动保留。
- 新增删除相关嘅中文错误提示，并修正任务条目选中态高亮。

</details>

<details>
<summary><b>v0.2.27</b> · 快照浏览、选择性还原与仓库维护完善</summary>

- 新增快照详情与只读文件浏览器，支持目录懒加载和路径搜索。
- 支持从快照中选择单个文件或文件夹进行还原，并可直接下载单个文件。
- 还原目标目录会根据快照来源路径自动预填，目录选择器支持新建目录。
- 将备份任务与快照拆分为独立操作：任务可重复执行，每次执行生成新快照。
- 新增任务定时计划、单任务快照上限、文件名匹配和友好嘅任务通知。
- 新增仓库健康状态、备份逾期提醒和重要任务 Webhook 通知。
- 新增仓库完整性检查、旧快照清理和 prune 空间回收。
- 删除快照时立即更新界面，后台继续执行删除，减少操作等待。
- MPK 与 FPK 改为 root 运行，解决非 root 用户组无法访问备份目录嘅问题。
- 正式包继续使用包作用域 Unix Domain Socket，不开放 TCP 管理端口。
- 新建仓库时会写入 `本目录说明.txt`，便于日后识别仓库来源与用途。

</details>

<details>
<summary><b>更早版本</b> · 私有测试构建</summary>

v0.2.27 之前嘅版本作为私有 MDesk 与 fnOS 测试构建持续开发，
详细验收日志与测试数据不属于公开源码仓库内容。

</details>

## 安全要点

- SSH 登录密码与 restic 仓库密码是两套独立凭据。
- SSH 密码通过短期 askpass 辅助进程提供，不写入 restic 命令行或任务日志。
- 保存嘅仓库密码和 SSH 密码使用仅运行账号可读写嘅文件权限，但不会在磁盘
  上额外加密。
- 无密码仓库仍会加密数据，但没有仓库密码保护。任何取得完整仓库目录嘅人
  都可直接恢复。
- MPK/FPK 以 root 运行。请只安装可信包，并限制管理员账号和 Web UI 嘅访问
  范围。

完整边界见 [安全说明](docs/SECURITY.md)。

## 开发

```powershell
Set-Location web
npm ci
npm test
npm run build

Set-Location ..\bridge
$env:GOCACHE = (Resolve-Path ..\.gocache).Path
$env:GOTMPDIR = (Resolve-Path ..\.gotmp).Path
$env:TMP = (Resolve-Path ..\.tmp).Path
$env:TEMP = $env:TMP
go test -count=1 ./...
```

本机开发可运行：

```powershell
go build -o ..\.tmp\mdesk-restic.exe .
..\.tmp\mdesk-restic.exe `
  --addr 127.0.0.1:18082 `
  --public ..\web\dist `
  --data ..\.mdesk-data `
  --restic ..\.test-tools\restic.exe
```

打开 `http://127.0.0.1:18082/`。TCP 只用于本地开发，正式包使用 Socket。

## 技术栈

- 前端：Vue 3.5、Vite 6、Lucide
- Bridge：Go 1.24、标准库 HTTP、Unix Domain Socket
- 备份引擎：restic 0.19.1
- 应用版本：0.2.31

## 源码结构

```text
bridge/   Go bridge、API、任务调度和 restic 进程管理
web/      Vue 3 前端
fpk/      fnOS FPK manifest、生命周期脚本和运行时
stage/    MPK 暂存目录构建产物，不提交
docs/     使用、开发、架构和安全文档
```

## 文档

- [使用手册](docs/USER-GUIDE.md)
- [开发指南](docs/DEVELOPMENT.md)
- [架构说明](docs/ARCHITECTURE.md)
- [安全说明](docs/SECURITY.md)
- [第三方软件声明](THIRD_PARTY_NOTICES.md)
- [完整更新日志](CHANGELOG.md)

## 关于

- 开发者：**米恋泥**
- 企鹅群：**1039270739**
- 项目地址：[IMGZCQ/restic-backup](https://github.com/IMGZCQ/restic-backup)
- 投喂支持：扫码赞赏，请开发者喝杯咖啡

<p align="center">
  <img src="https://fndesk.imcq.top/?url=pay" width="260" alt="投喂二维码">
</p>

您嘅支持是我持续开发和维护嘅动力，感谢每一位用户嘅认可与鼓励。

## License

MIT。内置 restic、Vue 和 Lucide 仍适用各自嘅上游许可证。
