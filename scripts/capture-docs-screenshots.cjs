const fs = require('node:fs')
const http = require('node:http')
const path = require('node:path')

const projectRoot = path.resolve(__dirname, '..')
const publicDir = path.join(projectRoot, 'web', 'dist')
const outputDir = path.join(projectRoot, 'docs', 'screenshots')

function loadPlaywright() {
  const candidates = [
    process.env.PLAYWRIGHT_MODULE_PATH,
    'playwright',
  ].filter(Boolean)
  let lastError
  for (const candidate of candidates) {
    try {
      return require(candidate)
    } catch (error) {
      lastError = error
    }
  }
  throw new Error(
    'Playwright is unavailable. Install the playwright package or set PLAYWRIGHT_MODULE_PATH.',
    { cause: lastError },
  )
}

function browserLaunchOptions() {
  const options = { headless: true }
  if (process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE) {
    options.executablePath = process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE
  }
  return options
}

const { chromium } = loadPlaywright()
const baseURL = 'http://127.0.0.1:18083/'
const repositoryID = 'repo-demo-photos'
const snapshotID = '5f24a0cb76917451e6a7209dcb8416529fd8a4e1c0d6f20d716e580035c94a10'

const system = {
  version: '0.2.28',
  resticVersion: 'restic 0.19.1',
  defaultHost: 'demo-nas',
  repositoryCount: 3,
  activeJobs: 0,
  platform: 'demo',
  runtimeMode: 'root',
  overdueThresholdHours: 48,
  webhookConfigured: false,
}

const repositories = [
  {
    id: repositoryID,
    name: '家庭照片',
    location: 'sftp:demo@studio-host:/srv/restic/photos',
    passwordless: false,
    createdAt: '2026-10-18T09:10:00+08:00',
    lastBackupAt: '2026-11-30T09:30:00+08:00',
    lastStatus: 'success',
    sftp: { user: 'demo', host: 'studio-host', port: 2222 },
  },
  {
    id: 'repo-demo-work',
    name: '工作资料',
    location: '/mnt/demo/restic/work',
    passwordless: false,
    createdAt: '2026-11-02T14:20:00+08:00',
    lastBackupAt: '2026-11-29T23:00:00+08:00',
    lastStatus: 'success',
  },
  {
    id: 'repo-demo-media',
    name: '媒体收藏',
    location: 's3:https://objects.example.test/restic-media',
    passwordless: false,
    createdAt: '2026-11-12T18:45:00+08:00',
    lastBackupAt: '2026-11-27T03:15:00+08:00',
    lastStatus: 'partial',
  },
]

const jobs = [
  {
    id: 'job-demo-01',
    repositoryId: repositoryID,
    action: 'backup',
    taskId: 'task-demo-photos',
    taskName: '家庭照片每日备份',
    trigger: 'schedule',
    status: 'success',
    message: '备份完成，新增 128 个文件。',
    warning: '',
    error: '',
    progress: {
      percentDone: 1,
      bytesDone: 1846374400,
      totalBytes: 1846374400,
      filesDone: 128,
      totalFiles: 128,
      secondsElapsed: 94,
    },
    logs: [
      'repository 5f24a0cb opened successfully',
      'processed 128 files, 1.720 GiB',
      'snapshot 5f24a0cb saved',
    ],
    createdAt: '2026-11-30T09:28:00+08:00',
  },
  {
    id: 'job-demo-02',
    repositoryId: 'repo-demo-work',
    action: 'backup',
    taskId: 'task-demo-documents',
    taskName: '工作资料每日备份',
    trigger: 'schedule',
    status: 'success',
    message: '备份完成，新增 36 个文件。',
    warning: '',
    error: '',
    progress: {
      percentDone: 1,
      bytesDone: 382894080,
      totalBytes: 382894080,
      filesDone: 36,
      totalFiles: 36,
      secondsElapsed: 21,
    },
    logs: ['processed 36 files, 365.2 MiB', 'snapshot saved'],
    createdAt: '2026-11-29T23:00:00+08:00',
  },
  {
    id: 'job-demo-03',
    repositoryId: 'repo-demo-media',
    action: 'check',
    taskId: '',
    taskName: '完整性检查',
    trigger: 'manual',
    status: 'partial',
    message: '检查完成，发现 2 个存储对象读取速度较慢。',
    warning: '2 个对象重试后读取成功。',
    error: '',
    progress: {
      percentDone: 1,
      bytesDone: 954728448,
      totalBytes: 954728448,
      filesDone: 4,
      totalFiles: 4,
      secondsElapsed: 41,
    },
    logs: ['checked 4 packs', 'retried 2 slow objects', 'repository structure is valid'],
    createdAt: '2026-11-27T03:18:00+08:00',
  },
  {
    id: 'job-demo-04',
    repositoryId: repositoryID,
    action: 'prune',
    taskId: '',
    taskName: '回收空间',
    trigger: 'manual',
    status: 'success',
    message: '仓库整理完成，已回收 2.4 GiB。',
    warning: '',
    error: '',
    progress: {
      percentDone: 1,
      bytesDone: 2576980377,
      totalBytes: 2576980377,
      filesDone: 18,
      totalFiles: 18,
      secondsElapsed: 38,
    },
    logs: ['removed 18 unreferenced packs', 'freed 2.4 GiB'],
    createdAt: '2026-11-25T20:12:00+08:00',
  },
]

const snapshots = [
  {
    id: snapshotID,
    short_id: '5f24a0cb',
    time: '2026-11-30T09:30:00+08:00',
    hostname: 'demo-nas',
    paths: ['/mnt/demo/photos', '/mnt/demo/family-videos'],
    tags: ['family', 'daily'],
  },
  {
    id: 'ab1d9c810d4ca137b774e72c5b580fd3f33d1f6bbdd95f3408114a67a9237be0',
    short_id: 'ab1d9c81',
    time: '2026-11-29T09:30:00+08:00',
    hostname: 'demo-nas',
    paths: ['/mnt/demo/photos', '/mnt/demo/family-videos'],
    tags: ['family', 'daily'],
  },
  {
    id: '38abf56df6c51dc28722d1212ca96bb9c0d4bbb2abc7c93e8af6d31c9000857a',
    short_id: '38abf56d',
    time: '2026-11-28T09:30:00+08:00',
    hostname: 'demo-nas',
    paths: ['/mnt/demo/photos', '/mnt/demo/family-videos'],
    tags: ['family', 'daily'],
  },
  {
    id: 'b23e934b9a15c1ef25fc68e1cecafb1efa1286de044101ae85118a7521a4c05f',
    short_id: 'b23e934b',
    time: '2026-11-24T09:30:00+08:00',
    hostname: 'demo-nas',
    paths: ['/mnt/demo/photos', '/mnt/demo/family-videos'],
    tags: ['family', 'weekly'],
  },
]

const tasks = [
  {
    id: 'task-demo-photos',
    repositoryId: repositoryID,
    name: '家庭照片每日备份',
    paths: ['/mnt/demo/photos', '/mnt/demo/family-videos'],
    tags: ['family', 'daily'],
    excludes: ['*.tmp', '/mnt/demo/photos/cache'],
    matchPatterns: ['*.jpg', '*.jpeg', '*.png', '*.mp4', '*.mov'],
    matchCaseInsensitive: true,
    host: 'demo-nas',
    oneFileSystem: true,
    excludeCaches: true,
    schedule: { type: 'daily', time: '09:30', weekdays: [] },
    enabled: true,
    snapshotLimit: 14,
    lastRunAt: '2026-11-30T09:30:00+08:00',
    lastStatus: 'success',
  },
  {
    id: 'task-demo-albums',
    repositoryId: repositoryID,
    name: '精选相册归档',
    paths: ['/mnt/demo/photos/favorites'],
    tags: ['album', 'archive'],
    excludes: ['*.thumbs'],
    matchPatterns: [],
    matchCaseInsensitive: false,
    host: 'demo-nas',
    oneFileSystem: true,
    excludeCaches: true,
    schedule: { type: 'weekly', time: '22:00', weekdays: [5] },
    enabled: false,
    snapshotLimit: 8,
    lastRunAt: '2026-11-22T22:00:00+08:00',
    lastStatus: 'success',
  },
]

const repositoryStats = {
  total_size: 4823449600,
  total_file_count: 1847,
  snapshots_count: snapshots.length,
}

const settings = {
  defaultHost: 'demo-nas',
  overdueThresholdHours: 48,
  webhookConfigured: false,
  notificationPreferences: {
    failures: true,
    taskStarted: false,
    taskSucceeded: true,
    taskSkipped: true,
    repositoryUnreachable: true,
    overdue: true,
    storageExhausted: true,
  },
}

const repositoryHealth = {
  repositories: [
    {
      repositoryId: repositoryID,
      repositoryName: '家庭照片',
      status: 'healthy',
      reachable: true,
      checkedAt: '2026-11-30T10:00:00+08:00',
      lastSuccessfulBackupAt: '2026-11-30T09:30:00+08:00',
      daysSinceLastSuccess: 0,
      nextScheduledRunAt: '2026-12-01T09:30:00+08:00',
      overdue: false,
      lastBackupStatus: 'success',
    },
  ],
}

const snapshotDetail = {
  ...snapshots[0],
  tree: '04f83d2cd1a45e9346f2d96b222a43f7bff322f9049953a2b8831d258701f74d',
  parent: 'ab1d9c810d4ca137b774e72c5b580fd3f33d1f6bbdd95f3408114a67a9237be0',
  summary: {
    files_new: 128,
    files_changed: 0,
    files_unmodified: 1639,
    data_added: 1846374400,
    total_bytes_processed: 4823449600,
  },
}

const rootEntries = {
  path: '/',
  parent: '',
  offset: 0,
  hasMore: false,
  entries: [
    { name: 'mnt', path: '/mnt', type: 'dir' },
  ],
}

const mntEntries = {
  path: '/mnt',
  parent: '/',
  offset: 0,
  hasMore: false,
  entries: [
    { name: 'demo', path: '/mnt/demo', type: 'dir' },
  ],
}

const demoEntries = {
  path: '/mnt/demo',
  parent: '/mnt',
  offset: 0,
  hasMore: false,
  entries: [
    { name: 'family-videos', path: '/mnt/demo/family-videos', type: 'dir' },
    { name: 'photos', path: '/mnt/demo/photos', type: 'dir' },
    { name: 'README.txt', path: '/mnt/demo/README.txt', type: 'file', size: 1824 },
  ],
}

const photoEntries = {
  path: '/mnt/demo/photos',
  parent: '/mnt/demo',
  offset: 0,
  hasMore: false,
  entries: [
    { name: '2026', path: '/mnt/demo/photos/2026', type: 'dir' },
    { name: 'favorites', path: '/mnt/demo/photos/favorites', type: 'dir' },
    { name: 'cover.jpg', path: '/mnt/demo/photos/cover.jpg', type: 'file', size: 4283904 },
  ],
}

function json(route, body, status = 200) {
  return route.fulfill({
    status,
    contentType: 'application/json; charset=utf-8',
    body: JSON.stringify(body),
  })
}

async function installMockAPI(page) {
  await page.route('**/api/**', async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    const pathname = url.pathname.replace(/^.*?\/api\//, '/api/')
    const method = request.method()

    if (method === 'GET' && pathname === '/api/system') return json(route, system)
    if (method === 'GET' && pathname === '/api/repositories') return json(route, { repositories })
    if (method === 'GET' && pathname === '/api/jobs') return json(route, { jobs })
    if (method === 'GET' && pathname === '/api/settings') return json(route, settings)
    if (method === 'GET' && pathname === '/api/repositories/health') return json(route, repositoryHealth)

    if (pathname === `/api/repositories/${repositoryID}/snapshots`) {
      return json(route, { snapshots })
    }
    if (pathname === `/api/repositories/${repositoryID}/tasks`) {
      return json(route, { tasks })
    }
    if (pathname === `/api/repositories/${repositoryID}/stats`) {
      return json(route, repositoryStats)
    }
    if (pathname === `/api/repositories/${repositoryID}/health`) {
      return json(route, repositoryHealth.repositories[0])
    }
    if (pathname === `/api/repositories/${repositoryID}/snapshots/${snapshotID}`) {
      return json(route, snapshotDetail)
    }
    if (pathname === `/api/repositories/${repositoryID}/snapshots/${snapshotID}/entries`) {
      const requestedPath = url.searchParams.get('path') || '/'
      return json(
        route,
        requestedPath === '/mnt/demo/photos'
          ? photoEntries
          : requestedPath === '/mnt/demo'
            ? demoEntries
            : requestedPath === '/mnt'
              ? mntEntries
              : rootEntries,
      )
    }
    if (pathname === `/api/repositories/${repositoryID}/snapshots/${snapshotID}/search`) {
      return json(route, {
        scanned: 1847,
        truncated: false,
        entries: [
          { name: 'cover.jpg', path: '/mnt/demo/photos/cover.jpg', type: 'file', size: 4283904 },
        ],
      })
    }

    return json(route, { error: `Mock endpoint not implemented: ${method} ${pathname}` }, 404)
  })
}

function contentType(filePath) {
  const extension = path.extname(filePath).toLowerCase()
  return {
    '.css': 'text/css; charset=utf-8',
    '.html': 'text/html; charset=utf-8',
    '.js': 'text/javascript; charset=utf-8',
    '.json': 'application/json; charset=utf-8',
    '.png': 'image/png',
    '.svg': 'image/svg+xml',
    '.webp': 'image/webp',
    '.woff2': 'font/woff2',
  }[extension] || 'application/octet-stream'
}

function createStaticServer() {
  return http.createServer((request, response) => {
    const requestUrl = new URL(request.url || '/', baseURL)
    let filePath = path.join(publicDir, decodeURIComponent(requestUrl.pathname))
    if (!filePath.startsWith(publicDir)) {
      response.writeHead(403)
      response.end('Forbidden')
      return
    }
    if (!fs.existsSync(filePath) || fs.statSync(filePath).isDirectory()) {
      filePath = path.join(publicDir, 'index.html')
    }
    response.writeHead(200, {
      'Content-Type': contentType(filePath),
      'Cache-Control': 'no-store',
    })
    fs.createReadStream(filePath).pipe(response)
  })
}

function listen(server) {
  return new Promise((resolve, reject) => {
    server.once('error', reject)
    server.listen(18083, '127.0.0.1', resolve)
  })
}

async function waitForPage(page) {
  await page.getByRole('heading', { name: '备份总览' }).waitFor()
  await page.locator('.loading-line').waitFor({ state: 'detached' })
  await page.getByText('restic 0.19.1', { exact: true }).waitFor()
}

async function capture(page, fileName, fullPage = false) {
  await page.waitForTimeout(250)
  const overflow = await page.evaluate(() => ({
    clientWidth: document.documentElement.clientWidth,
    scrollWidth: document.documentElement.scrollWidth,
  }))
  if (overflow.scrollWidth > overflow.clientWidth + 1) {
    throw new Error(
      `${fileName}: horizontal overflow ${overflow.scrollWidth}px > ${overflow.clientWidth}px`,
    )
  }
  await page.screenshot({
    path: path.join(outputDir, fileName),
    fullPage,
  })
}

async function run() {
  if (!fs.existsSync(path.join(publicDir, 'index.html'))) {
    throw new Error('web/dist is missing. Run npm run build in web first.')
  }
  fs.mkdirSync(outputDir, { recursive: true })

  const server = createStaticServer()
  await listen(server)
  const browser = await chromium.launch(browserLaunchOptions())

  try {
    const context = await browser.newContext({
      viewport: { width: 1440, height: 1000 },
      deviceScaleFactor: 1,
    })
    const page = await context.newPage()
    const pageErrors = []
    page.on('pageerror', (error) => pageErrors.push(error.message))
    await installMockAPI(page)
    await page.goto(baseURL, { waitUntil: 'networkidle' })
    await waitForPage(page)

    await capture(page, 'dashboard-desktop.png')

    const navigation = page.getByRole('navigation', { name: '主导航' })
    await navigation.getByRole('button', { name: /备份仓库/ }).click()
    await page.getByRole('heading', { name: '备份仓库', level: 2 }).waitFor()
    await page.locator('.repositories-table tbody tr').first().waitFor()
    await capture(page, 'repositories-desktop.png')

    const repositoryRow = page.locator('.repositories-table tbody tr').filter({ hasText: '家庭照片' })
    await repositoryRow.getByRole('button', { name: '打开', exact: true }).click()
    await page.getByRole('heading', { name: '家庭照片', level: 2 }).waitFor()
    await page.getByRole('tab', { name: '快照', exact: true }).waitFor()
    await page.locator('.snapshot-table tbody tr').first().waitFor()
    await capture(page, 'snapshots-desktop.png')

    await page.locator('.snapshot-table tbody tr').first()
      .getByRole('button', { name: '浏览', exact: true })
      .click()
    const drawer = page.locator('.modal.drawer')
    await drawer.getByRole('heading', { name: '浏览快照' }).waitFor()
    await drawer.getByText('只读文件浏览', { exact: false }).waitFor()
    await drawer.locator('.snapshot-entry').first().waitFor()
    await drawer.getByRole('button', { name: '打开文件夹 mnt' }).click()
    await drawer.getByRole('button', { name: '打开文件夹 demo' }).click()
    await drawer.getByRole('button', { name: '打开文件夹 photos' }).waitFor()
    await capture(page, 'snapshot-browser-desktop.png')
    await drawer.getByLabel('关闭', { exact: true }).click()

    await page.getByRole('tab', { name: '备份任务', exact: true }).click()
    await page.locator('.task-table tbody tr').first().waitFor()
    await capture(page, 'tasks-desktop.png')

    await page.getByRole('tab', { name: '维护', exact: true }).click()
    await page.getByRole('heading', { name: '完整性检查', exact: true }).waitFor()
    await capture(page, 'maintenance-desktop.png')

    await page.getByRole('button', { name: '返回仓库', exact: true }).click()
    await navigation.getByRole('button', { name: /任务活动/ }).click()
    await page.getByRole('heading', { name: '任务活动', level: 2 }).waitFor()
    await page.locator('.activity-entry').first().waitFor()
    await page.locator('.job-detail-side').waitFor()
    await capture(page, 'activity-desktop.png')

    await navigation.getByRole('button', { name: /设置/ }).click()
    await page.getByRole('heading', { name: '设置', level: 2 }).waitFor()
    await page.getByLabel('本机设备名').waitFor()
    await capture(page, 'settings-desktop.png')

    await page.locator('.sidebar-about').click()
    await page.getByRole('heading', { name: '关于', level: 2 }).waitFor()
    await page.getByRole('heading', { name: '上手三部曲', level: 3 }).waitFor()
    await page.getByText('米恋泥', { exact: true }).waitFor()
    await page.locator('.pay-fold:not([open])').waitFor()
    await capture(page, 'about-desktop.png')

    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto(baseURL, { waitUntil: 'networkidle' })
    await waitForPage(page)
    await capture(page, 'dashboard-mobile.png')

    if (pageErrors.length) {
      throw new Error(`Page errors: ${pageErrors.join('; ')}`)
    }
  } finally {
    await browser.close()
    await new Promise((resolve) => server.close(resolve))
  }

  console.log(`Captured documentation screenshots in ${outputDir}`)
}

run().catch((error) => {
  console.error(error.stack || error)
  process.exitCode = 1
})
