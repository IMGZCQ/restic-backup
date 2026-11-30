function normalizeAbsolutePath(value) {
  let path = String(value || '').trim().replace(/\\/g, '/')
  if (!path.startsWith('/')) return ''
  path = path.replace(/\/+/g, '/')
  if (path.length > 1) path = path.replace(/\/+$/, '')
  return path
}

function parentPath(value) {
  const path = normalizeAbsolutePath(value)
  if (!path || path === '/') return ''
  const slash = path.lastIndexOf('/')
  if (slash <= 0) return ''
  return path.slice(0, slash)
}

function isWithin(directory, path) {
  return path === directory || path.startsWith(`${directory}/`)
}

export function snapshotRestoreTarget(snapshot, fallbackPath = '') {
  const sourcePaths = Array.isArray(snapshot?.paths)
    ? snapshot.paths.map(normalizeAbsolutePath).filter(Boolean)
    : []

  if (!sourcePaths.length) {
    return parentPath(fallbackPath)
  }

  if (sourcePaths.length === 1) {
    return sourcePaths[0] === '/' ? '' : sourcePaths[0]
  }

  let target = parentPath(sourcePaths[0])
  while (target && !sourcePaths.every((path) => isWithin(target, path))) {
    target = parentPath(target)
  }
  return target === '/' ? '' : target
}
