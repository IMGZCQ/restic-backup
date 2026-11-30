export function formatDate(value, fallback = '尚未') {
  if (!value) return fallback
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return fallback
  return new Intl.DateTimeFormat('zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  }).format(date)
}

export function formatBytes(value) {
  const bytes = Number(value || 0)
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']
  const index = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1)
  const amount = bytes / 1024 ** index
  return `${amount >= 100 || index === 0 ? amount.toFixed(0) : amount.toFixed(1)} ${units[index]}`
}

export function formatNumber(value) {
  return new Intl.NumberFormat('zh-CN').format(Number(value || 0))
}

export function percent(value) {
  return `${Math.round(Math.max(0, Math.min(1, Number(value || 0))) * 100)}%`
}

export function shortID(value, fallback = '未知') {
  const text = String(value || '')
  return text ? text.slice(0, 8) : fallback
}

export function statusLabel(status) {
  return {
    success: '成功',
    partial: '部分成功',
    failed: '失败',
      running: '运行中',
      queued: '等待中',
      cancelled: '已取消',
      skipped: '已跳过',
    }[status] || '未运行'
  }

export function actionLabel(action) {
  return {
    init: '初始化',
    backup: '备份',
    restore: '还原',
    check: '完整性检查',
    forget: '清理旧快照',
    prune: '仓库整理',
  }[action] || action || '任务'
}

export function splitLines(value) {
  return String(value || '')
    .split(/\r?\n/)
    .map((item) => item.trim())
    .filter(Boolean)
}

export function splitList(value) {
  return String(value || '')
    .split(',')
    .map((item) => item.trim())
    .filter(Boolean)
}
