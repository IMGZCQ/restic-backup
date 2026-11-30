export function parseSFTPLocation(location) {
  const raw = String(location || '').trim()
  if (!/^sftp:/i.test(raw)) {
    return null
  }

  const value = raw.replace(/^sftp:/i, '')
  const at = value.lastIndexOf('@')
  if (at <= 0 || at >= value.length - 1) {
    return null
  }

  const username = value.slice(0, at)
  const hostPath = value.slice(at + 1)
  if (hostPath.startsWith('[')) {
    const end = hostPath.indexOf(']:')
    if (end < 0) return null
    return {
      username,
      host: hostPath.slice(0, end + 1),
      path: hostPath.slice(end + 2),
    }
  }

  const colon = hostPath.indexOf(':')
  if (colon <= 0 || colon >= hostPath.length - 1) {
    return null
  }
  return {
    username,
    host: hostPath.slice(0, colon),
    path: hostPath.slice(colon + 1),
  }
}

export function formatSFTPEndpoint(username, host, port = 22) {
  const user = String(username || '').trim()
  let hostname = String(host || '').trim()
  const portNumber = Number(port) || 22
  if (!user || !hostname) return ''
  if (hostname.includes(':') && !hostname.startsWith('[')) {
    hostname = `[${hostname}]`
  }
  return `${user}@${hostname}:${portNumber}`
}

export function sftpEndpoint(repository) {
  const parsed = parseSFTPLocation(repository?.location)
  if (!parsed) return ''
  return formatSFTPEndpoint(parsed.username, parsed.host, repository?.sftp?.port)
}

export function sftpPath(repository) {
  return parseSFTPLocation(repository?.location)?.path || ''
}

export function repositoryLocationLabel(repository) {
  const endpoint = sftpEndpoint(repository)
  if (!endpoint) return repository?.location || ''
  const path = sftpPath(repository)
  return path ? `${endpoint} · ${path}` : endpoint
}
