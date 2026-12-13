import { friendlyErrorMessage } from './error-message'

const currentPath = window.location.pathname
const appBase = new URL(
  currentPath.endsWith('/') ? currentPath : `${currentPath}/`,
  window.location.origin,
)

async function request(path, options = {}) {
  const response = await fetch(new URL(path.replace(/^\/+/, ''), appBase), {
    credentials: 'same-origin',
    headers: {
      Accept: 'application/json',
      ...(options.body ? { 'Content-Type': 'application/json' } : {}),
      ...options.headers,
    },
    ...options,
    body: options.body ? JSON.stringify(options.body) : undefined,
  })

  if (response.status === 204) {
    return null
  }

  const contentType = response.headers.get('content-type') || ''
  const payload = contentType.includes('application/json')
    ? await response.json()
    : await response.text()

  if (!response.ok) {
    const message = typeof payload === 'object' && payload?.error
      ? payload.error
      : `请求失败：HTTP ${response.status}。`
    const error = new Error(message)
    error.status = response.status
    throw error
  }

  return payload
}

export const api = {
  system: () => request('api/system'),
  filesystem: (path) => request(`api/filesystem?path=${encodeURIComponent(path)}`),
  createFilesystemDirectory: (path, name) => request('api/filesystem/directory', {
    method: 'POST',
    body: { path, name },
  }),
  repositories: () => request('api/repositories'),
  repository: (id) => request(`api/repositories/${encodeURIComponent(id)}`),
  createRepository: (body) => request('api/repositories', { method: 'POST', body }),
  updateRepository: (id, body) => request(`api/repositories/${encodeURIComponent(id)}`, { method: 'PUT', body }),
  deleteRepository: (id) => request(`api/repositories/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  testRepository: (id) => request(`api/repositories/${encodeURIComponent(id)}/test`, { method: 'POST' }),
  initializeRepository: (id) => request(`api/repositories/${encodeURIComponent(id)}/init`, { method: 'POST' }),
  backup: (id, body) => request(`api/repositories/${encodeURIComponent(id)}/backup`, { method: 'POST', body }),
  snapshots: (id, options = {}) => request(
    `api/repositories/${encodeURIComponent(id)}/snapshots`,
    options,
  ),
  snapshotDetail: (id, snapshotID, options = {}) => request(
    `api/repositories/${encodeURIComponent(id)}/snapshots/${encodeURIComponent(snapshotID)}`,
    options,
  ),
  snapshotEntries: (id, snapshotID, path, offset = 0, limit = 500, options = {}) => {
    const query = new URLSearchParams({
      path: path || '/',
      offset: String(offset),
      limit: String(limit),
    })
    return request(
      `api/repositories/${encodeURIComponent(id)}/snapshots/${encodeURIComponent(snapshotID)}/entries?${query}`,
      options,
    )
  },
  snapshotSearch: (id, snapshotID, query, options = {}) => {
    const params = new URLSearchParams({
      q: query,
      limit: '200',
    })
    return request(
      `api/repositories/${encodeURIComponent(id)}/snapshots/${encodeURIComponent(snapshotID)}/search?${params}`,
      options,
    )
  },
  snapshotDownloadURL: (id, snapshotID, path) => {
    const query = new URLSearchParams({ path: path || '/' })
    return new URL(
      `api/repositories/${encodeURIComponent(id)}/snapshots/${encodeURIComponent(snapshotID)}/download?${query}`,
      appBase,
    ).toString()
  },
  deleteSnapshot: (id, snapshotID, options = {}) => request(
    `api/repositories/${encodeURIComponent(id)}/snapshots/${encodeURIComponent(snapshotID)}`,
    { ...options, method: 'DELETE' },
  ),
  tasks: (id, options = {}) => request(
    `api/repositories/${encodeURIComponent(id)}/tasks`,
    options,
  ),
  createTask: (id, body) => request(
    `api/repositories/${encodeURIComponent(id)}/tasks`,
    { method: 'POST', body },
  ),
  updateTask: (id, taskID, body) => request(
    `api/repositories/${encodeURIComponent(id)}/tasks/${encodeURIComponent(taskID)}`,
    { method: 'PUT', body },
  ),
  deleteTask: (id, taskID) => request(
    `api/repositories/${encodeURIComponent(id)}/tasks/${encodeURIComponent(taskID)}`,
    { method: 'DELETE' },
  ),
  runTask: (id, taskID) => request(
    `api/repositories/${encodeURIComponent(id)}/tasks/${encodeURIComponent(taskID)}/run`,
    { method: 'POST' },
  ),
  stats: (id, options = {}) => request(
    `api/repositories/${encodeURIComponent(id)}/stats`,
    options,
  ),
  restore: (id, body) => request(`api/repositories/${encodeURIComponent(id)}/restore`, { method: 'POST', body }),
  check: (id, body) => request(`api/repositories/${encodeURIComponent(id)}/check`, { method: 'POST', body }),
  forget: (id, body) => request(`api/repositories/${encodeURIComponent(id)}/forget`, { method: 'POST', body }),
  prune: (id) => request(`api/repositories/${encodeURIComponent(id)}/prune`, { method: 'POST' }),
  jobs: () => request('api/jobs'),
  job: (id) => request(`api/jobs/${encodeURIComponent(id)}`),
  cancelJob: (id) => request(`api/jobs/${encodeURIComponent(id)}/cancel`, { method: 'POST' }),
  deleteJob: (id) => request(`api/jobs/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  clearJobs: () => request('api/jobs', { method: 'DELETE' }),
  settings: () => request('api/settings'),
  updateSettings: (body) => request('api/settings', { method: 'PUT', body }),
  repositoriesHealth: () => request('api/repositories/health'),
  checkRepositoriesHealth: () => request('api/repositories/health/check', { method: 'POST' }),
  saveChannel: (type, body) => request(
    `api/settings/channels/${encodeURIComponent(type)}`,
    { method: 'PUT', body },
  ),
  deleteChannel: (type) => request(
    `api/settings/channels/${encodeURIComponent(type)}`,
    { method: 'DELETE' },
  ),
  testChannel: (type, body) => request(
    `api/settings/channels/${encodeURIComponent(type)}/test`,
    { method: 'POST', body },
  ),
}

export function errorMessage(error) {
  return friendlyErrorMessage(error)
}

function legacyErrorMessage(error) {
  const value = String(error?.message || error || '')
  const messages = [
    ['repository not found', '找不到这个仓库'],
    ['repository already has a running job', '这个仓库正在执行任务'],
    ['repository has a running job and cannot be deleted', '仓库正在执行任务，暂时不能删除'],
    ['repository has backup tasks and cannot be deleted', '仓库内还有备份任务，请先删除所有任务'],
    ['backup task not found', '找不到这个备份任务'],
    ['backup task name is required', '请填写备份任务名称'],
    ['backup task name already exists in this repository', '这个仓库内已经有同名备份任务'],
    ['backup task is running and cannot be edited', '任务正在执行，暂时不能编辑'],
    ['backup task is running and cannot be deleted', '任务正在执行，暂时不能删除'],
    ['backup task is already running', '这个任务正在执行，请等待完成'],
    ['backup task tags may not use the reserved __mdesk_task: prefix', '任务标签不能使用系统保留前缀'],
    ['snapshot limit must be between 0 and 10000', '快照上限必须是 0 到 10000 之间的整数'],
    ['repository password is required', '请填写仓库密码'],
    ['repository password is invalid', '仓库密码格式无效'],
    ['repository location is required', '请填写仓库位置'],
    ['repository name is required', '请填写仓库名称'],
    ['use an absolute local path or a supported restic backend URI', '请填写本机绝对路径或受支持的远端仓库地址'],
    ['SFTP connection options require an sftp repository location', 'SSH/SFTP 参数只能用于 sftp: 仓库地址'],
    ['SFTP port must be between 1 and 65535', 'SSH 端口必须是 1 到 65535 之间的整数'],
    ['SFTP identity file path is invalid', '私钥路径格式无效'],
    ['SFTP identity file path must be absolute', '私钥必须填写绝对路径'],
    ['SFTP identity file is unavailable', '找不到可读取的私钥文件'],
    ['SFTP identity file is required for key authentication', '使用私钥认证时必须填写私钥文件'],
    ['SFTP authentication mode must be agent, key, or password', 'SSH 认证方式无效'],
    ['SSH password is required for password authentication', '使用密码认证时必须填写 SSH 登录密码'],
    ['SSH password is invalid', 'SSH 登录密码格式无效'],
    ['SSH password is not configured', '尚未设置 SSH 登录密码，请编辑仓库补上密码'],
    ['Permission denied (publickey,password)', 'SSH 认证失败：目标服务器拒绝了已保存的密码或公钥'],
    ['Connection refused', '目标服务器拒绝连接，请确认 SSH 服务已启动且端口正确'],
    ['unable to start the sftp session', '无法启动 SFTP 会话，请确认目标服务器允许 SFTP 且 SSH 配置正确'],
    ['connection timed out', 'SSH 连接超时，请检查地址、端口和防火墙'],
    ['backend environment variable', '环境变量名不受支持'],
    ['backup path is not accessible to the application user', '飞牛应用用户无法访问这个备份路径，请在文件授权中重新选择具体目录'],
    ['backup directory is not readable by the application user', '飞牛应用用户无法读取这个备份目录，请对该目录重新授权；父目录授权不会自动包含受限子目录'],
    ['backup working directory is not accessible to the application user', '飞牛应用用户无法进入备份目录的上级路径，请授权具体的上级目录或改选其他来源目录'],
    ['backup file is not readable by the application user', '飞牛应用用户无法读取这个备份文件，请重新授权该文件'],
    ['restore directory is not writable by the application user', '还原目录对飞牛应用用户不可写，请重新授权一个具体且可写的还原目录'],
    ['restore target is not writable by the application user', '还原目标对飞牛应用用户不可写，请重新授权一个具体且可写的还原目录'],
    ['backup path', '备份路径不正确'],
    ['restore target parent directory does not exist', '恢复目标的上层目录不存在'],
    ['restore conflict policy must be if-changed, always, if-newer, or never', '还原因冲突策略无效，请重新选择'],
    ['overdue threshold must be between 1 and 8784 hours', '逾期提醒阈值必须是 1 到 8784 小时'],
    ['webhook URL is required', '请填写 Webhook 地址'],
    ['webhook URL is invalid', 'Webhook 地址格式无效'],
    ['webhook URL must be an absolute HTTP or HTTPS URL', 'Webhook 必须是完整的 HTTP 或 HTTPS 地址'],
    ['webhook URL must use HTTP or HTTPS', 'Webhook 只支持 HTTP 或 HTTPS'],
    ['webhook URL must not contain embedded credentials', 'Webhook 地址不能包含账号密码'],
    ['webhook is not configured', '尚未配置 Webhook 通知地址'],
    ['invalid JSON', '请求数据格式不正确'],
    ['restic was not found', '找不到 restic 程序'],
    ['fetch failed', '无法连接应用服务'],
  ]
  const match = messages.find(([source]) => value.toLowerCase().includes(source.toLowerCase()))
  return match ? match[1] : value
}
