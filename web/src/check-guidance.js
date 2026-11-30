const AUTHENTICATION_PATTERNS = [
  'permission denied (publickey,password)',
  'permission denied (publickey)',
  'no supported authentication methods',
  'authentication failed',
  'unable to authenticate',
  'incorrect password',
  'invalid password',
  'wrong password',
  'access denied',
]

const CORRUPTION_PATTERNS = [
  'ciphertext verification failed',
  'pack id does not match',
  'invalid data returned',
  'hash does not match',
  'damaged pack',
  'repository contains broken',
  'failed to load index',
  'failed to load tree',
  'blob not found',
  'tree blob not found',
]

const CONNECTION_PATTERNS = [
  'connection refused',
  'connection timed out',
  'i/o timeout',
  'network is unreachable',
  'no route to host',
  'no such host',
  'connection reset',
  'unexpected eof',
  'unable to start the sftp session',
  'unable to open repository',
  'repository does not exist',
  'failed to connect',
  'cannot connect',
  'tls handshake timeout',
  'context deadline exceeded',
]

const GUIDANCE = {
  authentication: {
    tone: 'danger',
    toastType: 'error',
    toast: '仓库账号或密码没有通过验证，检查还没有完成。请先修正连接信息，再重新检查。',
    eyebrow: '账号没有通过',
    title: '这次不是备份坏了，而是进不去仓库',
    summary: '检查在登录仓库时被拒绝，所以还没有真正检查到里面的数据。',
    steps: [
      '确认 SSH 用户名、密码或密钥，以及仓库密码是否正确。',
      '如果最近改过密码，请先在仓库设置里更新。',
      '连接信息修正后，重新执行完整性检查。',
    ],
    footer: '在账号验证恢复正常之前，先不要删除快照或回收空间。',
  },
  connection: {
    tone: 'warning',
    toastType: 'warning',
    toast: '暂时连不上仓库，完整性检查没有完成。请先检查网络和存储服务，不要急着整理仓库。',
    eyebrow: '暂时连不上',
    title: '检查没有完成，先检查网络或存储服务',
    summary: '这次更像是连接问题或仓库地址问题，不能直接认定备份数据已经损坏。',
    steps: [
      '确认本机网络正常，远端设备或云存储服务在线。',
      '确认仓库地址、端口和目录没有改动。',
      '连接恢复后，重新执行完整性检查。',
    ],
    footer: '连接恢复前，先不要删除快照或回收空间。',
  },
  corruption: {
    tone: 'danger',
    toastType: 'error',
    toast: '检查发现仓库数据可能有问题。请先暂停备份，不要回收空间，并保留一份完整仓库副本。',
    eyebrow: '需要谨慎处理',
    title: '检查发现数据可能有问题，请先停下来',
    summary: '现在最重要的是保住现有数据，不要继续写入或清理仓库。',
    steps: [
      '暂停这个仓库的所有备份任务，也暂时不要手动备份。',
      '不要删除快照，不要执行“回收空间”。',
      '尽快把整个仓库目录完整复制到另一块硬盘或另一台设备。',
      '查看下方任务日志，再决定修复仓库或从副本恢复。',
    ],
    footer: '如果还有另一份可用备份，暂时也不要覆盖它。',
  },
  unknown: {
    tone: 'danger',
    toastType: 'error',
    toast: '完整性检查没有完成。请先暂停备份和回收空间，查看详情后再继续。',
    eyebrow: '检查没有完成',
    title: '先不要继续写入，按顺序排查',
    summary: '目前还不能确定是连接问题还是数据问题，先避免继续改动仓库。',
    steps: [
      '暂停这个仓库的备份任务，也暂时不要手动备份。',
      '不要删除快照，不要执行“回收空间”。',
      '先确认网络和存储服务正常，再重新检查一次。',
      '如果仍然失败，请保留任务日志，并先复制一份完整仓库。',
    ],
    footer: '在有明确结论前，先不要对仓库做清理操作。',
  },
}

function matchesAny(text, patterns) {
  return patterns.some((pattern) => text.includes(pattern))
}

function checkFailureKind(job) {
  const text = [job?.error || '', ...(Array.isArray(job?.logs) ? job.logs : [])]
    .join('\n')
    .toLowerCase()
    .slice(0, 50000)

  if (matchesAny(text, AUTHENTICATION_PATTERNS)) return 'authentication'
  if (matchesAny(text, CORRUPTION_PATTERNS)) return 'corruption'
  if (matchesAny(text, CONNECTION_PATTERNS)) return 'connection'
  return 'unknown'
}

export function getCheckFailureGuidance(job) {
  if (job?.action !== 'check' || job?.status !== 'failed') return null
  return GUIDANCE[checkFailureKind(job)]
}

export function getCheckFailureNotification(job) {
  const guidance = getCheckFailureGuidance(job)
  if (!guidance) return null
  return {
    type: guidance.toastType,
    message: guidance.toast,
  }
}
