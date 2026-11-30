import { TrimApp } from '@trimjs/web-app'

const APP_NAME = 'restic-backup'
const CALLBACK_MARKER = 'restic_app_auth_callback'
const MESSAGE_SOURCE = 'restic-backup-app-auth'
const CALLBACK_TIMEOUT_MS = 15 * 60 * 1000
const POPUP_CLOSED_GRACE_MS = 1200

const app = new TrimApp()

function randomState() {
  if (globalThis.crypto?.randomUUID) {
    return globalThis.crypto.randomUUID()
  }
  return `${Date.now()}-${Math.random().toString(16).slice(2)}`
}

function buildCallbackURI() {
  const callback = new URL(window.location.href)
  callback.search = ''
  callback.hash = ''
  callback.searchParams.set(CALLBACK_MARKER, '1')
  return callback.toString()
}

function isCallbackPage() {
  return new URL(window.location.href).searchParams.has(CALLBACK_MARKER)
}

function callbackMessage(result) {
  if (result?.status === 'success') return '授权已完成，正在返回应用。'
  if (result?.status === 'cancel') return '已取消文件选择。'
  if (result?.error === 'access_denied') return '未授予所选路径的访问权限。'
  return '飞牛文件授权未完成，请返回应用后重试。'
}

function renderCallbackState(message, success = false) {
  const root = document.getElementById('app')
  if (!root) return
  root.textContent = ''

  const panel = document.createElement('main')
  panel.style.cssText = [
    'min-height:100vh',
    'display:grid',
    'place-content:center',
    'gap:10px',
    'padding:24px',
    'box-sizing:border-box',
    'background:#f6f3eb',
    'color:#1c2922',
    'text-align:center',
    'font-family:system-ui,-apple-system,"Segoe UI",sans-serif',
  ].join(';')

  const title = document.createElement('strong')
  title.textContent = success ? '文件授权完成' : '文件授权未完成'
  title.style.fontSize = '18px'

  const copy = document.createElement('span')
  copy.textContent = message
  copy.style.cssText = 'max-width:440px;color:#66736b;line-height:1.6'

  panel.append(title, copy)
  root.append(panel)
}

export function handleAppAuthCallback() {
  if (!isCallbackPage()) return false

  const result = app.parseAppAuthCallback(window.location.href)
  const success =
    result.status === 'success' &&
    result.method === 'pickUserFile' &&
    result.appName === APP_NAME

  if (window.opener && !window.opener.closed) {
    window.opener.postMessage(
      {
        source: MESSAGE_SOURCE,
        version: 1,
        result,
      },
      window.location.origin,
    )
    renderCallbackState(callbackMessage(result), success)
    window.setTimeout(() => window.close(), 240)
  } else {
    renderCallbackState('未检测到原应用窗口，请关闭本页并返回应用重试。')
  }

  return true
}

function openAuthPopup() {
  const name = `${APP_NAME}-auth-${Date.now()}`
  const popup = window.open(
    'about:blank',
    name,
    'popup=yes,width=1120,height=780,resizable=yes,scrollbars=yes',
  )
  if (!popup) {
    throw new Error('浏览器阻止了飞牛文件授权窗口，请允许弹出窗口后重试。')
  }
  popup.document.title = '飞牛文件授权'
  return popup
}

function waitForCallback(popup, state, authURL) {
  return new Promise((resolve, reject) => {
    let settled = false
    let closedSince = 0

    const cleanup = () => {
      window.removeEventListener('message', onMessage)
      window.clearInterval(closedTimer)
      window.clearTimeout(timeoutTimer)
    }

    const finish = (callback) => {
      if (settled) return
      settled = true
      cleanup()
      callback()
    }

    const onMessage = (event) => {
      if (event.origin !== window.location.origin || event.source !== popup) return
      const payload = event.data
      if (
        payload?.source !== MESSAGE_SOURCE ||
        payload?.version !== 1 ||
        !payload.result
      ) {
        return
      }

      const result = payload.result
      if (
        result.state !== state ||
        result.method !== 'pickUserFile' ||
        result.appName !== APP_NAME
      ) {
        finish(() => reject(new Error('飞牛文件授权回调校验失败，请重试。')))
        return
      }

      if (result.status === 'cancel' || result.error === 'access_denied') {
        finish(() => resolve([]))
        return
      }
      if (result.status !== 'success') {
        finish(() => reject(new Error('飞牛文件授权失败，请重试。')))
        return
      }

      const paths = Array.isArray(result.path)
        ? result.path.filter((path) => typeof path === 'string' && path.trim())
        : []
      if (!paths.length) {
        finish(() => reject(new Error('未收到已授权路径，请重新选择。')))
        return
      }
      finish(() => resolve(paths))
    }

    const closedTimer = window.setInterval(() => {
      if (!popup.closed) {
        closedSince = 0
        return
      }
      if (!closedSince) {
        closedSince = Date.now()
        return
      }
      if (Date.now() - closedSince >= POPUP_CLOSED_GRACE_MS) {
        finish(() => resolve([]))
      }
    }, 250)

    const timeoutTimer = window.setTimeout(() => {
      finish(() => reject(new Error('飞牛文件授权超时，请重试。')))
    }, CALLBACK_TIMEOUT_MS)

    window.addEventListener('message', onMessage)
    popup.location.replace(authURL)
  })
}

function responsePaths(result) {
  if (!Array.isArray(result?.data)) return []
  return result.data.filter(
    (path) => typeof path === 'string' && path.trim(),
  )
}

export async function pickAuthorizedPaths({
  directory = false,
  sidebarGroup = ['myFiles', 'otherShare', 'external', 'favorites'],
} = {}) {
  await app.ready()

  const params = { directory, sidebarGroup }
  if (!app.isStandaloneWeb) {
    const result = await app.pickUserFile(params)
    if (!result) return []
    if (result.code !== 0) {
      throw new Error(result.msg || 'Failed to authorize the selected path.')
    }
    return responsePaths(result)
  }

  const popup = openAuthPopup()
  const state = randomState()

  try {
    const authURL = await app.buildAppAuthUrl('pickUserFile', {
      appName: APP_NAME,
      ...params,
      redirectUri: buildCallbackURI(),
      state,
    })
    return await waitForCallback(popup, state, authURL)
  } catch (error) {
    if (!popup.closed) popup.close()
    throw error
  }
}
