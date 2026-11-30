# 架构

## 总览

Restic Backup 由三部分组成：

```text
Browser
  |
  | HTTP over package-scoped Unix Domain Socket
  v
Go bridge
  |
  +-- static Vue assets
  +-- JSON API
  +-- scheduler and job manager
  +-- repository/secret store
  |
  v
restic executable --> local / SFTP / object storage
```

Go bridge 是唯一能够读取应用配置、取得密码文件并启动 restic 子进程嘅组件。
Vue 前端不直接访问仓库文件或 SSH 私钥。

## 进程边界

### MDesk MPK

manifest 声明 `web.listen=socket`。MDesk 启动 native bridge，并把包作用域
Socket 转发到应用 Web UI。默认 Socket 权限为 `0600`。

### fnOS FPK

`fpk/app/serverctl` 管理 bridge 生命周期。Socket 位于应用目录，由 fnOS
网关转发。FPK 不监听管理端口。

### 开发模式

bridge 支持 `--addr 127.0.0.1:18082` 或 `MDESK_PORT`，仅用于本地开发和
自动化测试。正式包不应使用 TCP 模式。

## 前端

- Vue 3.5
- Vite 6
- Lucide Vue 图标
- 单页视图：总览、仓库、仓库详情、任务活动、设置、关于
- 轮询 `system`、`repositories` 和 `jobs`；运行中的任务提高刷新频率
- 长列表使用局部更新和后台继续执行，避免全局遮罩阻塞
- 快照浏览器按目录分页读取，搜索结果限制返回量

## Bridge

- Go 1.24
- 标准库 `net/http`
- Unix Domain Socket 与 TCP 共用同一个 handler
- restic 通过 `exec.CommandContext` 执行
- JSON 配置和密码文件写入应用数据目录
- 任务调度器定期扫描已启用任务
- 健康审计器检查仓库连接和逾期备份
- job manager 保存任务进度、日志和历史

## 仓库模型

仓库记录包含：

- 应用内 ID 和显示名称
- restic 位置和后端类型
- 是否无密码
- SSH 认证方式和主机密钥策略
- 创建时间、最近备份时间和状态
- 上次备份配置，用于重复备份

密钥材料分开保存。删除仓库记录只删除应用配置和密码文件，不会递归删除
restic 仓库目录。

## 任务与快照

备份任务和快照是多对一关系：

```text
Repository
  +-- BackupTask A --run--> Snapshot A1
  |                     +-> Snapshot A2
  +-- BackupTask B ------> Snapshot B1
```

任务的快照上限只约束该任务创建嘅快照。删除任务不删除它已经生成嘅快照。

## 调度

执行计划支持：

- 每 N 小时
- 每日固定时间
- 每周选定日期和时间

关闭“定时执行”后，任务仍可手动运行。调度器只处理已启用且未在执行中的
任务，避免同一任务并发运行。

## 还原

整快照还原和选择性还原最终都构造 restic `restore` 命令。前端可以传递：

- snapshot ID
- include path
- restore target
- conflict policy
- ownership、权限、时间戳和扩展属性设置

单文件下载不属于本地还原。bridge 从 restic 标准输出读取文件内容，并通过
HTTP 响应交给浏览器下载。

## 快照浏览

bridge 使用 `restic ls --json` 取得目录内容。响应包含当前路径、父路径、
分页状态和条目列表。搜索有扫描上限和返回上限，避免把大型快照一次性装入
内存或浏览器。

## 数据持久化

应用数据目录通常包含：

```text
config.json       仓库、任务和设置
secrets.json      Webhook 等应用密钥
passwords/        仓库密码文件
ssh/known_hosts   受控 SSH 主机密钥
cache/            restic 缓存
jobs/             任务历史
```

配置文件权限由应用创建时收紧。备份和还原不会把仓库内容写入应用配置。
