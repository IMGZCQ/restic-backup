const RESTIC_CODE_PREFIX = /^restic exited with code \d+\s*:\s*/i
const RESTIC_CODE_ONLY = /^restic exited with code (\d+)$/i

const ACTION_LABELS = {
  init: '仓库初始化',
  backup: '备份',
  restore: '还原',
  check: '完整性检查',
  forget: '快照清理',
  prune: '空间回收',
}

function parseJSON(value) {
  const text = String(value || '').trim()
  if (!text || !['{', '['].includes(text[0])) return null
  try {
    return JSON.parse(text)
  } catch {
    return null
  }
}

function extractText(value, seen = new Set()) {
  if (value == null) return ''
  if (typeof value === 'string') {
    const text = value.trim()
    if (!text) return ''

    const withoutPrefix = text.replace(RESTIC_CODE_PREFIX, '').trim()
    const parsed = parseJSON(withoutPrefix)
    if (parsed) return extractText(parsed, seen)

    const lines = withoutPrefix.split(/\r?\n/).filter(Boolean)
    if (lines.length > 1) {
      const parsedLines = lines.map((line) => parseJSON(line))
      if (parsedLines.every(Boolean)) {
        return parsedLines.map((line) => extractText(line, seen)).filter(Boolean).join('\n')
      }
    }

    return withoutPrefix.replace(/^fatal:\s*/i, '').trim()
  }

  if (typeof value !== 'object') return String(value)
  if (seen.has(value)) return ''
  seen.add(value)

  if (Array.isArray(value)) {
    return value.map((item) => extractText(item, seen)).filter(Boolean).join('\n')
  }

  const preferredKeys = ['error', 'message', 'detail', 'reason', 'warning', 'stderr', 'output']
  const parts = []
  for (const key of preferredKeys) {
    if (value[key] == null) continue
    const text = extractText(value[key], seen)
    if (text && !parts.includes(text)) parts.push(text)
  }
  if (parts.length) return parts.join('\n')

  try {
    return JSON.stringify(value)
  } catch {
    return String(value)
  }
}

export function technicalErrorMessage(value) {
  return extractText(value)
}

function includesAny(text, patterns) {
  return patterns.some((pattern) => text.includes(pattern))
}

function friendlyText(text) {
  const lower = text.toLowerCase()
  const compact = lower.replace(/\s+/g, ' ')

  if (compact.includes('skipped because the repository already has an active job')) {
    return '同一仓库正有任务执行，本次定时备份已跳过。当前任务结束后，下次计划会继续执行。'
  }

  if (includesAny(compact, ['webhook delivery failed', 'webhook delivery timed out'])) {
    return '通知推送失败：无法连接 Webhook 地址，请检查地址、网络和接收端服务后重试。'
  }
  if (compact.includes('webhook returned http')) {
    return 'Webhook 地址返回了异常状态码，请检查地址是否正确以及接收端服务是否正常。'
  }
  if (includesAny(compact, ['webhook secret is invalid', 'webhook secret is only supported'])) {
    return '签名密钥不正确：只有钉钉和飞书支持填写密钥，请检查后重试。'
  }
  if (compact.includes('webhook is not configured')) {
    return '这个通知渠道还没有保存 Webhook 地址。'
  }
  if (compact.includes('notification channel type is invalid')) {
    return '通知渠道类型无效，请刷新页面后重试。'
  }

  if (
    includesAny(compact, [
      'ssh password is not configured',
      'ssh password is required for password authentication',
      'sftp identity file is required for key authentication',
    ])
  ) {
    return '还没有配置完整的 SSH 登录信息。请补充 SSH 密码或密钥文件，再重新测试连接。'
  }
  if (includesAny(compact, ['sftp identity file is unavailable', 'ssh key file is unavailable'])) {
    return '找不到可以读取的 SSH 私钥文件。请重新选择私钥，并确认应用有权限读取它。'
  }
  if (includesAny(compact, ['ssh password is invalid', 'sftp port must be between 1 and 65535'])) {
    return 'SSH 连接参数不正确。请检查登录密码和端口，端口应在 1 到 65535 之间。'
  }

  if (includesAny(compact, ['directory already exists'])) {
    return '同名目录已经存在，请换一个名称。'
  }
  if (includesAny(compact, ['directory name is required', 'directory name is invalid'])) {
    return '目录名称不正确。请填写单层目录名，不能包含斜杠或特殊字符。'
  }
  if (includesAny(compact, ['filesystem directory is not writable'])) {
    return '没有权限在这个目录中新建文件夹，请检查目录授权或换一个目录。'
  }
  if (includesAny(compact, ['filesystem path not found'])) {
    return '当前目录已经不存在，请返回上一级后重新选择。'
  }

  if (
    includesAny(compact, [
      'repository does not exist',
      'unable to open config file',
      'is there a repository at',
      'no repository found',
      'config file does not exist',
    ]) ||
    (compact.includes('config: no such file or directory') && compact.includes('stat '))
  ) {
    return '找不到这个备份仓库。仓库目录可能已被移动、清空或删除，或者还没有成功建立。请检查仓库路径；如果原有文件已经不存在，请重新建立仓库，并尽量使用不会被应用升级或卸载清空的持久目录。'
  }

  if (
    includesAny(compact, [
      'wrong password or no key found',
      'wrong password',
      'invalid password',
      'no key found',
      'ciphertext verification failed',
      'repository key not found',
    ])
  ) {
    return '仓库密码不正确，无法打开这个备份仓库。请重新输入原仓库密码；仓库密码无法找回，只能从安全保存的位置找回。'
  }

  if (
    includesAny(compact, [
      'host key verification failed',
      'remote host identification has changed',
      'no matching host key',
    ])
  ) {
    return 'SSH 主机密钥校验没有通过，暂时无法确认远端服务器身份。请先核对服务器地址和主机指纹，再更新信任记录。'
  }

  if (
    includesAny(compact, [
      'unable to start the sftp session',
      'subsystem request failed',
      'sftp subsystem',
      'error receiving version packet',
    ])
  ) {
    return 'SSH 已经连上，但远端没有正常启动 SFTP 文件服务。请确认服务器允许 SFTP，并检查 SSH 服务配置与账号权限。'
  }

  if (
    includesAny(compact, [
      'permission denied (publickey,password)',
      'permission denied (publickey)',
      'no supported authentication methods',
      'authentication failed',
      'unable to authenticate',
      'too many authentication failures',
      'ssh: permission denied',
    ])
  ) {
    return 'SSH 登录失败，服务器拒绝了账号或密钥。请检查 SSH 用户名、密码或密钥文件，并确认服务器允许该账号登录。'
  }

  if (includesAny(compact, ['repository is already locked', 'repository is locked', 'unable to create lock'])) {
    return '这个仓库正在被另一项任务使用。请等待当前任务结束后再试；如果确认没有任务运行，可等待片刻后再刷新。'
  }

  if (includesAny(compact, ['no space left on device', 'disk quota exceeded', 'not enough space'])) {
    return '存储空间不足，操作没有完成。请清理空间或更换容量更充足的备份位置后重试。'
  }

  if (includesAny(compact, ['no such host', 'name or service not known', 'nodename nor servname provided'])) {
    return '找不到这台备份服务器。请检查服务器地址是否正确，以及当前设备的网络连接。'
  }

  if (
    includesAny(compact, [
      'connection refused',
      'connect failed',
      'failed to connect',
      'cannot connect',
      'ssh: connect to host',
    ])
  ) {
    return '备份服务器拒绝了连接。请检查服务器地址、SSH 端口，以及远端 SSH 服务是否正在运行。'
  }

  if (
    includesAny(compact, [
      'connection timed out',
      'connection timeout',
      'i/o timeout',
      'tls handshake timeout',
      'context deadline exceeded',
      'dial tcp',
    ])
  ) {
    return '连接备份仓库超时。请检查网络、服务器地址和端口，并确认远端设备当前可以访问。'
  }

  if (
    includesAny(compact, [
      'network is unreachable',
      'no route to host',
      'connection reset',
      'unexpected eof',
      'broken pipe',
    ])
  ) {
    return '网络连接在操作过程中中断。请检查网络或组网状态，确认远端服务器稳定后再重试。'
  }

  if (
    includesAny(compact, [
      'invalidaccesskeyid',
      'signaturedoesnotmatch',
      'accessdenied',
      'unauthorized',
      'forbidden',
      'invalid credentials',
    ])
  ) {
    return '远端存储拒绝了访问。请检查访问密钥、权限策略、存储桶或容器名称，以及服务地址是否匹配。'
  }

  if (includesAny(compact, ['nosuchbucket', 'bucket does not exist', 'container does not exist'])) {
    return '找不到远端存储桶或容器。请检查名称、区域和访问地址是否正确。'
  }

  if (
    includesAny(compact, [
      'certificate signed by unknown authority',
      'certificate has expired',
      'x509:',
      'tls: failed',
      'ssl',
    ])
  ) {
    return '安全连接校验失败。请检查服务器证书、系统时间，以及备份地址是否使用了正确的 HTTPS 或 TLS 服务。'
  }

  if (
    includesAny(compact, [
      'restore directory is not writable',
      'restore target is not writable',
      'restore target parent directory does not exist',
    ])
  ) {
    return '无法写入还原目标目录。请确认目标目录存在、应用已经获得该目录的访问权限，并且磁盘可写。'
  }

  if (
    includesAny(compact, [
      'backup path is not accessible',
      'backup directory is not readable',
      'backup working directory is not accessible',
      'backup file is not readable',
      'unable to read source',
      'readdirent',
      'permission denied',
    ])
  ) {
    return '应用没有足够的文件权限。请确认已经授权对应目录，并检查运行账号能否读取备份源文件或写入还原目录。'
  }

  if (includesAny(compact, ['lstat', 'no such file or directory']) && compact.includes('source')) {
    return '找不到要备份的文件或目录。它可能已被移动或删除，请重新选择备份来源。'
  }

  if (
    includesAny(compact, [
      'pack id does not match',
      'invalid data returned',
      'hash does not match',
      'damaged pack',
      'repository contains broken',
      'failed to load index',
      'failed to load tree',
      'blob not found',
      'tree blob not found',
    ])
  ) {
    return '检查到仓库内有数据损坏或缺失。请先停止写入和空间回收，保留现有文件，并尽快从另一份可用备份恢复数据。'
  }

  if (includesAny(compact, ['context canceled', 'operation canceled', 'operation cancelled', 'job canceled'])) {
    return '操作已经取消。'
  }

  if (includesAny(compact, ['cannot allocate memory', 'out of memory', 'resource temporarily unavailable'])) {
    return '系统资源不足，操作没有完成。请关闭占用资源较多的程序，或稍后重试。'
  }

  const codeOnly = text.match(RESTIC_CODE_ONLY)
  if (codeOnly?.[1] === '3' || includesAny(compact, ['at least one source file could not be read'])) {
    return '备份已经完成，但部分文件无法读取，因此生成了不完整快照。请查看任务日志，修复无权访问或已丢失的文件后再次备份。'
  }

  if (
    includesAny(compact, [
      'repository not found',
      'repository already has a running job',
      'repository has a running job',
      'repository has backup tasks',
      'backup task not found',
      'backup task name is required',
      'backup task name already exists',
      'backup task is running',
      'backup task is already running',
      'job not found',
      'job is running and cannot be deleted',
      'snapshot limit must be between',
      'repository password is required',
      'repository password is invalid',
      'repository location is required',
      'repository name is required',
      'use an absolute local path',
      'sftp connection options require',
      'sftp authentication mode must be',
      'restore conflict policy must be',
      'overdue threshold must be between',
      'webhook url',
      'invalid json',
      'restic was not found',
      'backend environment variable',
    ])
  ) {
    if (compact.includes('restic was not found')) return '找不到 Restic 备份程序。请重新安装或修复应用后再试。'
    if (compact.includes('repository not found')) return '找不到这个备份仓库。它可能已经被移除，请刷新仓库列表。'
    if (compact.includes('repository has backup tasks')) return '这个仓库还有备份任务，暂时不能删除。请先删除或移动相关任务。'
    if (compact.includes('running job')) return '这个仓库正在执行另一项任务，请等待任务结束后再试。'
    if (compact.includes('backup task name')) return '备份任务名称不正确或已经存在，请换一个名称。'
    if (compact.includes('backup task is running')) return '备份任务正在运行，暂时不能编辑或删除。请等待任务结束。'
    if (compact.includes('backup task not found')) return '找不到这个备份任务，它可能已经被删除。请刷新后重试。'
    if (compact.includes('job is running and cannot be deleted')) return '任务正在执行，暂时不能删除。请先取消任务，等它结束后再删除。'
    if (compact.includes('job not found')) return '找不到这条任务记录，它可能已经被删除。请刷新后重试。'
    if (compact.includes('snapshot limit')) return '快照保留数量必须在 0 到 10000 之间。'
    if (compact.includes('repository password')) return '仓库密码没有填写或不正确，请检查后重试。'
    if (compact.includes('repository location')) return '还没有填写仓库位置，请选择本地目录或填写远端仓库地址。'
    if (compact.includes('repository name')) return '还没有填写仓库名称，请填写后再继续。'
    if (compact.includes('sftp')) return 'SSH/SFTP 连接参数不完整或不正确，请检查地址、端口和登录方式。'
    if (compact.includes('webhook')) return 'Webhook 通知地址不正确，请检查后重试。'
    if (compact.includes('restore conflict policy')) return '还原冲突处理方式不正确，请重新选择。'
    if (compact.includes('invalid json')) return '服务返回的数据格式不正确，请刷新后重试。'
    return '操作没有完成，请检查填写的信息后重试。'
  }

  if (includesAny(compact, ['fetch failed', 'failed to fetch', 'networkerror'])) {
    return '无法连接应用后端服务。请确认应用正在运行，然后刷新页面重试。'
  }

  if (includesAny(compact, ['job failed', 'task failed'])) {
    return '任务没有完成。请展开“技术详情”查看原始错误，并根据提示处理后重试。'
  }

  if (compact.startsWith('http ') || compact.includes('status code')) {
    return '应用服务没有正常完成请求。请稍后刷新重试；如果问题持续，请查看技术详情。'
  }

  if (includesAny(compact, ['exit status 255', 'ssh: '])) {
    return 'SSH 连接没有正常完成。请检查服务器地址、端口、账号权限和 SSH 服务状态。'
  }

  return ''
}

function containsChinese(text) {
  return /[\u3400-\u9fff]/.test(text)
}

export function friendlyErrorMessage(value) {
  const text = technicalErrorMessage(value).trim()
  if (!text) return '操作没有完成，请稍后重试。'

  const translated = friendlyText(text)
  if (translated) return translated

  const lower = text.toLowerCase()
  if (
    containsChinese(text) &&
    !includesAny(lower, [
      'restic',
      'fatal',
      'error',
      'ssh',
      'sftp',
      'permission denied',
      'no such file',
      'connection',
      'timeout',
    ])
  ) {
    return text
  }

  return '操作没有完成。请稍后重试；如果问题持续，请展开“技术详情”查看原始信息。'
}

export function friendlyJobMessage(job) {
  if (job?.status === 'failed' && job?.error) return friendlyErrorMessage(job.error)
  if (job?.status === 'partial' && job?.warning) return friendlyErrorMessage(job.warning)

  const message = technicalErrorMessage(job?.message)
  if (!message) {
    return {
      queued: '任务正在等待执行。',
      running: '任务正在执行。',
      cancelled: '任务已经取消。',
      failed: '任务没有完成。',
      success: '任务已经完成。',
      partial: '任务已经完成，但部分内容未能处理。',
    }[job?.status] || '任务状态未知。'
  }

  const lower = message.toLowerCase()
  if (lower.includes('backup task completed')) return '备份任务已经完成。'
  if (lower.includes('restore') && lower.includes('completed')) return '还原任务已经完成。'
  if (lower.includes('check') && lower.includes('completed')) return '完整性检查已经完成。'
  if (lower.includes('prune') && lower.includes('completed')) return '空间回收已经完成。'
  if (lower.includes('forget') && lower.includes('completed')) return '旧快照清理已经完成。'
  if (lower.includes('repository initialized')) return '备份仓库已经初始化完成。'
  if (lower.includes('snapshot') && lower.includes('deleted')) return '快照已经删除。'
  if (lower.includes('snapshot cleanup removed')) return '旧快照清理已经完成。'
  if (lower.includes('no old snapshots matched')) return '没有找到符合清理规则的旧快照。'
  if (lower.includes('queued')) return '任务正在等待执行。'
  if (lower.includes('running')) return '任务正在执行。'
  if (lower.includes('cancel')) return '任务已经取消。'
  if (lower === 'operation completed') return '操作已经完成。'
  if (lower === 'job failed' || lower === 'task failed') {
    return `${ACTION_LABELS[job?.action] || '任务'}没有完成，请查看技术详情。`
  }

  if (job?.status === 'success') {
    return `${ACTION_LABELS[job?.action] || '任务'}已经完成。`
  }
  if (job?.status === 'partial') {
    return `${ACTION_LABELS[job?.action] || '任务'}已经完成，但部分内容未能处理。`
  }

  return friendlyErrorMessage(message)
}

export function hasTechnicalDetails(value, friendlyMessage = friendlyErrorMessage(value)) {
  const raw = technicalErrorMessage(value).trim()
  if (!raw) return false
  if (raw === friendlyMessage) return false

  const lower = raw.toLowerCase()
  if (
    includesAny(lower, [
      'restic exited',
      'fatal:',
      'error',
      'permission denied',
      'ssh:',
      'sftp:',
      'no such file',
      'connection ',
      'timeout',
      'json',
    ]) ||
    /[{}[\]]/.test(raw)
  ) {
    return true
  }

  return !containsChinese(raw)
}
