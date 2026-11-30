const fs = require('node:fs')
const path = require('node:path')
const { spawn } = require('node:child_process')
const { chromium } = require('playwright')

const projectRoot = path.resolve(__dirname, '..')
const runRoot = path.join(projectRoot, '.tmp', `task-snapshot-e2e-${Date.now()}`)
const dataDir = path.join(runRoot, 'data')
const sourceDir = path.join(runRoot, 'source')
const repositoryDir = path.join(runRoot, 'repository')
const restoreDir = path.join(runRoot, 'restore')
const selectiveRestoreDir = path.join(runRoot, 'restore-selected')
const artifactDir = path.join(runRoot, 'artifacts')
const bridgeExe = path.join(projectRoot, '.test-tools', 'restic-backup-ui.exe')
const resticExe = path.join(projectRoot, '.test-tools', 'restic.exe')
const publicDir = path.join(projectRoot, 'web', 'dist')
const edgePath = 'C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe'
const baseURL = 'http://127.0.0.1:18082/apps/mdesk.backup.restic/'
const repositoryName = 'E2E Local Repository'
const renamedRepositoryName = 'E2E Local Repository Renamed'
const taskName = 'Daily Documents'
const editedTaskName = 'Daily Documents Edited'

const report = {
  runRoot,
  checks: [],
  consoleErrors: [],
  expectedConsoleErrors: [],
  pageErrors: [],
  failedRequests: [],
  screenshots: [],
}

function check(condition, message) {
  if (!condition) throw new Error(message)
  report.checks.push(message)
}

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

async function waitFor(checkFunction, label, timeoutMs = 45000) {
  const started = Date.now()
  let lastError
  while (Date.now() - started < timeoutMs) {
    try {
      const value = await checkFunction()
      if (value) return value
    } catch (error) {
      lastError = error
    }
    await sleep(250)
  }
  throw new Error(`${label} timed out${lastError ? `: ${lastError.message}` : ''}`)
}

function findFile(root, fileName) {
  if (!fs.existsSync(root)) return null
  for (const entry of fs.readdirSync(root, { withFileTypes: true })) {
    const candidate = path.join(root, entry.name)
    if (entry.isDirectory()) {
      const nested = findFile(candidate, fileName)
      if (nested) return nested
    } else if (entry.name === fileName) {
      return candidate
    }
  }
  return null
}

async function siteFetch(page, relativePath, options = {}) {
  return page.evaluate(async ({ relativePath: requestPath, options: requestOptions }) => {
    const response = await fetch(requestPath.replace(/^\/+/, ''), {
      credentials: 'same-origin',
      headers: requestOptions.body ? { 'Content-Type': 'application/json' } : {},
      ...requestOptions,
      body: requestOptions.body ? JSON.stringify(requestOptions.body) : undefined,
    })
    const text = await response.text()
    let payload = null
    if (text) {
      try {
        payload = JSON.parse(text)
      } catch {
        payload = text
      }
    }
    if (!response.ok) {
      throw new Error(payload?.error || `HTTP ${response.status}`)
    }
    return payload
  }, { relativePath, options })
}

async function waitForJob(page, jobID) {
  return waitFor(async () => {
    const job = await siteFetch(page, `api/jobs/${encodeURIComponent(jobID)}`)
    if (job.status === 'failed') {
      throw new Error(job.error || `job ${jobID} failed`)
    }
    return ['success', 'cancelled'].includes(job.status) ? job : false
  }, `job ${jobID}`, 90000)
}

async function snapshotsFor(page, repositoryID) {
  const result = await siteFetch(page, `api/repositories/${repositoryID}/snapshots`)
  return result.snapshots || []
}

async function tasksFor(page, repositoryID) {
  const result = await siteFetch(page, `api/repositories/${repositoryID}/tasks`)
  return result.tasks || []
}

async function waitForSnapshotCount(page, repositoryID, count) {
  return waitFor(async () => {
    const snapshots = await snapshotsFor(page, repositoryID)
    return snapshots.length === count ? snapshots : false
  }, `snapshot count ${count}`)
}

async function setViewport(page, viewport, label) {
  await page.setViewportSize(viewport)
  await page.waitForTimeout(150)
  const layout = await page.evaluate(() => ({
    bodyWidth: document.body.scrollWidth,
    rootWidth: document.documentElement.scrollWidth,
    viewportWidth: document.documentElement.clientWidth,
  }))
  check(
    layout.bodyWidth <= layout.viewportWidth + 1 &&
      layout.rootWidth <= layout.viewportWidth + 1,
    `${label} has no page-level horizontal overflow`,
  )
}

async function screenshot(page, name) {
  const file = path.join(artifactDir, name)
  await page.screenshot({ path: file, fullPage: false })
  report.screenshots.push(file)
}

async function checkTableActionsInOneRow(page, tableSelector, label) {
  const row = page.locator(`${tableSelector} tbody tr`).first()
  await row.waitFor()
  await row.locator('.row-actions').scrollIntoViewIfNeeded()
  const layout = await row.evaluate((rowElement) => {
    const wrapper = rowElement.closest('.table-wrap')
    const table = rowElement.closest('table')
    const actionCell = rowElement.querySelector('.row-actions')?.closest('td')
    const buttons = [...rowElement.querySelectorAll('.row-actions .btn')]
    const wrapperRect = wrapper?.getBoundingClientRect()
    const tableRect = table?.getBoundingClientRect()
    const cellRect = actionCell?.getBoundingClientRect()
    return {
      buttonCount: buttons.length,
      buttons: buttons.map((button) => {
        const rect = button.getBoundingClientRect()
        return {
          top: rect.top,
          bottom: rect.bottom,
          left: rect.left,
          right: rect.right,
          width: rect.width,
          visible: rect.width > 0 && rect.height > 0,
        }
      }),
      cell: cellRect
        ? { top: cellRect.top, bottom: cellRect.bottom, left: cellRect.left, right: cellRect.right }
        : null,
      table: tableRect
        ? { top: tableRect.top, bottom: tableRect.bottom, left: tableRect.left, right: tableRect.right }
        : null,
      wrapper: wrapperRect
        ? { top: wrapperRect.top, bottom: wrapperRect.bottom, left: wrapperRect.left, right: wrapperRect.right }
        : null,
      wrapperClientWidth: wrapper?.clientWidth || 0,
      wrapperScrollWidth: wrapper?.scrollWidth || 0,
    }
  })

  check(layout.buttonCount === 3, `${label} exposes all three row actions`)
  check(
    layout.buttons.every((button) => button.visible),
    `${label} row actions are visible`,
  )
  const firstTop = layout.buttons[0]?.top ?? 0
  check(
    layout.buttons.every((button) => Math.abs(button.top - firstTop) <= 1),
    `${label} row actions stay on one line`,
  )
  check(
    Boolean(layout.cell && layout.table && layout.wrapper) &&
      layout.buttons.every(
        (button) =>
          button.left >= layout.cell.left - 1 &&
          button.right <= layout.cell.right + 1 &&
          button.top >= layout.cell.top - 1 &&
          button.bottom <= layout.cell.bottom + 1,
      ),
    `${label} row actions fit inside the action cell`,
  )
  check(
    layout.wrapperScrollWidth <= layout.wrapperClientWidth + 1,
    `${label} table does not require horizontal scrolling`,
  )
  check(
    layout.table.right <= layout.wrapper.right + 1 &&
      layout.table.left >= layout.wrapper.left - 1,
    `${label} table fits inside its container`,
  )
}

async function run() {
  fs.mkdirSync(dataDir, { recursive: true })
  fs.mkdirSync(path.join(sourceDir, 'nested'), { recursive: true })
  fs.mkdirSync(repositoryDir, { recursive: true })
  fs.mkdirSync(restoreDir, { recursive: true })
  fs.mkdirSync(selectiveRestoreDir, { recursive: true })
  fs.mkdirSync(artifactDir, { recursive: true })
  fs.writeFileSync(path.join(sourceDir, 'readme.txt'), 'Restic Backup UI E2E\n', 'utf8')
  fs.writeFileSync(path.join(sourceDir, 'nested', 'data.txt'), 'payload-v1\n', 'utf8')

  const bridgeLog = fs.createWriteStream(path.join(runRoot, 'bridge.log'))
  const bridge = spawn(
    bridgeExe,
    [
      '-public', publicDir,
      '-data', dataDir,
      '-addr', '127.0.0.1:18082',
      '-base-path', '/apps/mdesk.backup.restic',
      '-restic', resticExe,
      '-platform', 'local UI acceptance',
      '-runtime-mode', 'root',
    ],
    {
      cwd: projectRoot,
      env: {
        ...process.env,
        TEMP: path.join(projectRoot, '.tmp'),
        TMP: path.join(projectRoot, '.tmp'),
      },
      windowsHide: true,
    },
  )
  bridge.stdout.pipe(bridgeLog)
  bridge.stderr.pipe(bridgeLog)

  let browser
  try {
    await waitFor(async () => {
      try {
        const response = await fetch(`${baseURL}api/system`)
        return response.ok
      } catch {
        return false
      }
    }, 'local bridge startup')

    browser = await chromium.launch({ headless: true, executablePath: edgePath })
    const context = await browser.newContext({
      viewport: { width: 1440, height: 1000 },
      deviceScaleFactor: 1,
    })
    const page = await context.newPage()
    page.on('console', (message) => {
      if (message.type() === 'error') {
        report.consoleErrors.push({
          text: message.text(),
          url: message.location()?.url || '',
        })
      }
    })
    page.on('pageerror', (error) => report.pageErrors.push(error.message))
    page.on('requestfailed', (request) => {
      const error = request.failure()?.errorText || 'unknown'
      if (error === 'net::ERR_ABORTED') return
      report.failedRequests.push({
        url: request.url(),
        error,
      })
    })

    await page.goto(baseURL, { waitUntil: 'networkidle' })
    await page.locator('.brand strong').filter({ hasText: 'Restic Backup' }).waitFor()
    await setViewport(page, { width: 1440, height: 1000 }, 'desktop dashboard')

    const mainScrollArea = page.locator('.main-shell > main')
    await page.setViewportSize({ width: 1440, height: 720 })
    const sidebarBefore = await page.locator('.sidebar').boundingBox()
    const scrollState = await mainScrollArea.evaluate((element) => {
      element.scrollTop = element.scrollHeight
      return {
        documentScrollTop: document.scrollingElement.scrollTop,
        scrollHeight: element.scrollHeight,
        clientHeight: element.clientHeight,
        scrollTop: element.scrollTop,
      }
    })
    await page.waitForTimeout(100)
    const sidebarAfter = await page.locator('.sidebar').boundingBox()
    check(
      scrollState.scrollHeight > scrollState.clientHeight && scrollState.scrollTop > 0,
      'main content scrolls inside its own viewport',
    )
    check(
      scrollState.documentScrollTop === 0 &&
        Math.abs((sidebarBefore?.y || 0) - (sidebarAfter?.y || 0)) <= 1,
      'sidebar remains fixed while main content scrolls',
    )
    await mainScrollArea.evaluate((element) => {
      element.scrollTop = 0
    })
    await setViewport(page, { width: 1440, height: 1000 }, 'desktop repository list')

    const navigation = page.locator('.nav-list')
    await navigation.locator('.nav-item').nth(1).click()
    await page.locator('.page-head').waitFor()
    await page.locator('.page-actions .btn.primary').click()
    await page.locator('#repository-form').waitFor()
    await page.locator('#repo-name').fill(repositoryName)
    await page.locator('#repo-local-path').fill(repositoryDir.replace(/\\/g, '/'))
    check(
      await page.locator('#repo-password').isDisabled(),
      'repository password input is disabled when passwordless mode is unchecked',
    )

    const createRepositoryResponse = page.waitForResponse((response) =>
      response.request().method() === 'POST' &&
      new URL(response.url()).pathname.endsWith('/api/repositories'),
    )
    await page.locator('.modal-foot .btn.primary').click()
    const createdRepository = await (await createRepositoryResponse).json()
    const repositoryID = createdRepository.repository?.id
    const initJobID = createdRepository.job?.id
    check(Boolean(repositoryID && initJobID), 'repository creation returned repository and init job IDs')
    await page.locator('#repository-form').waitFor({ state: 'detached' })
    await page.locator('.repo-name').filter({ hasText: repositoryName }).waitFor()
    await waitForJob(page, initJobID)

    const repositoryRow = page.locator('.repositories-table tbody tr').filter({
      has: page.locator('.repo-name', { hasText: repositoryName }),
    })
    await repositoryRow.locator('button[aria-label="编辑仓库信息"]').click()
    await page.locator('#repository-form').waitFor()
    check(
      await page.locator('#repo-local-path').getAttribute('readonly') !== null,
      'repository path is read-only while editing',
    )
    check(
      (await page.locator('.mode-option:disabled').count()) === 3,
      'repository backend mode is locked while editing',
    )
    await page.locator('#repo-name').fill(renamedRepositoryName)
    const updateRepositoryResponse = page.waitForResponse((response) =>
      response.request().method() === 'PUT' &&
      new URL(response.url()).pathname.endsWith(`/api/repositories/${repositoryID}`),
    )
    await page.locator('.modal-foot .btn.primary').click()
    await updateRepositoryResponse
    await page.locator('.repo-name').filter({ hasText: renamedRepositoryName }).waitFor()

    let firstSnapshotRequestDelayed = false
    const snapshotRoutePattern = `**/api/repositories/${repositoryID}/snapshots`
    await page.route(snapshotRoutePattern, async (route) => {
      if (route.request().method() !== 'GET') {
        await route.continue()
        return
      }
      if (!firstSnapshotRequestDelayed) {
        firstSnapshotRequestDelayed = true
        await sleep(1200)
      }
      await route.continue()
    })
    const renamedRow = page.locator('.repositories-table tbody tr').filter({
      has: page.locator('.repo-name', { hasText: renamedRepositoryName }),
    })
    await renamedRow.getByRole('button', { name: '打开', exact: true }).click()
    await page.locator('.repo-header').waitFor()
    await page.getByText('正在读取仓库快照…', { exact: true }).waitFor()
    check(
      (await page.getByText('仓库里还没有快照', { exact: true }).count()) === 0,
      'repository loading state does not flash the empty-snapshot state',
    )
    await page.locator('.list-loading').waitFor({ state: 'detached' })
    check(firstSnapshotRequestDelayed, 'repository snapshot loading state was exercised')
    await page.unroute(snapshotRoutePattern)
    const tabLabels = (await page.locator('.tabs .tab').allTextContents())
      .map((value) => value.trim())
    check(
      JSON.stringify(tabLabels) === JSON.stringify(['快照', '备份任务', '维护']),
      'repository detail exposes only snapshots, backup tasks, and maintenance tabs',
    )
    check((await snapshotsFor(page, repositoryID)).length === 0, 'new repository starts with no snapshots')
    await screenshot(page, 'desktop-01-empty-snapshots.png')

    await page.locator('.page-actions .btn.primary').click()
    await page.locator('#task-form').waitFor()
    const scheduleToggle = page.getByLabel('定时执行')
    check(
      !(await scheduleToggle.isChecked()),
      'new backup tasks default to manual execution',
    )
    const oneFileSystemToggle = page.getByLabel('不跨越文件系统边界')
    check(
      await oneFileSystemToggle.isChecked(),
      'new backup tasks default to staying within one filesystem',
    )
    const tagsBox = await page.locator('#task-tags').locator('..').boundingBox()
    const excludesBox = await page.locator('#task-excludes').locator('..').boundingBox()
    check(
      Boolean(tagsBox) &&
        Boolean(excludesBox) &&
        Math.abs(tagsBox.x - excludesBox.x) <= 1 &&
        excludesBox.y > tagsBox.y + tagsBox.height,
      'task tags and exclusion rules are separate full-width rows',
    )
    check(
      (await page.locator('.schedule-section').count()) === 0,
      'schedule controls stay hidden while timed execution is disabled',
    )
    await page.locator('#task-name').fill(taskName)
    await page.locator('#task-host').fill('e2e-helper')
    await page.locator('#task-paths').fill(sourceDir)
    await page.locator('#task-snapshot-limit').fill('10')
    await scheduleToggle.check()
    await page.locator('.schedule-section').waitFor()
    check(
      await page.locator('#task-every-hours').isVisible(),
      'schedule controls appear after timed execution is enabled',
    )
    await page.locator('#task-every-hours').fill('24')
    const createTaskResponse = page.waitForResponse((response) =>
      response.request().method() === 'POST' &&
      new URL(response.url()).pathname.endsWith('/api/repositories/' + repositoryID + '/tasks'),
    )
    await page.locator('.modal-foot .btn.primary').click()
    const task = await (await createTaskResponse).json()
    const taskID = task.id
    check(Boolean(taskID), 'backup task creation returned an ID')
    check(task.oneFileSystem === true, 'new backup task saves one-filesystem default')
    await page.locator('#task-form').waitFor({ state: 'detached' })
    await page.locator('.tabs .tab').nth(1).click()
    await page.locator('.task-table tbody tr').filter({ hasText: taskName }).waitFor()
    check(
      (await snapshotsFor(page, repositoryID)).length === 0,
      'creating a backup task does not create a snapshot',
    )

    let taskRow = page.locator('.task-table tbody tr').filter({ hasText: taskName })
    await taskRow.getByRole('button', { name: '编辑', exact: true }).click()
    await page.locator('#task-name').fill(editedTaskName)
    await page.locator('#task-snapshot-limit').fill('2')
    if (process.platform === 'win32') {
      const editOneFileSystemToggle = page.getByLabel('不跨越文件系统边界')
      check(
        await editOneFileSystemToggle.isChecked(),
        'created backup task retains the one-filesystem default when reopened',
      )
      await editOneFileSystemToggle.uncheck()
    }
    const updateTaskResponse = page.waitForResponse((response) =>
      response.request().method() === 'PUT' &&
      new URL(response.url()).pathname.endsWith(`/api/repositories/${repositoryID}/tasks/${taskID}`),
    )
    await page.locator('.modal-foot .btn.primary').click()
    await updateTaskResponse
    await page.locator('.task-table tbody tr').filter({ hasText: editedTaskName }).waitFor()
    check(
      (await snapshotsFor(page, repositoryID)).length === 0,
      'editing a backup task does not create a snapshot',
    )

    taskRow = page.locator('.task-table tbody tr').filter({ hasText: editedTaskName })
    const firstRunResponse = page.waitForResponse((response) =>
      response.request().method() === 'POST' &&
      new URL(response.url()).pathname.endsWith('/run'),
    )
    await taskRow.getByRole('button', { name: '立即执行' }).click()
    const firstJob = await (await firstRunResponse).json()
    await waitForJob(page, firstJob.id)
    await waitForSnapshotCount(page, repositoryID, 1)
    check(true, 'manual execution of a backup task creates one snapshot')

    await page.locator('.tabs .tab').nth(0).click()
    await page.locator('.snapshot-table tbody tr').first().waitFor()
    const snapshotActions = (await page.locator('.snapshot-table tbody tr').first()
      .locator('.row-actions .btn')
      .allTextContents())
      .map((value) => value.trim())
    check(
      JSON.stringify(snapshotActions) === JSON.stringify(['浏览', '还原', '删除']),
      'snapshot row exposes browse, restore, and delete actions',
    )
    check(
      (await page.getByText('再次备份', { exact: true }).count()) === 0,
      'snapshot page has no repeated backup shortcut',
    )
    await checkTableActionsInOneRow(page, '.snapshot-table', 'desktop snapshot actions')
    await screenshot(page, 'desktop-02-snapshot-actions.png')
    await setViewport(page, { width: 1200, height: 1000 }, '1200px snapshot actions')
    await checkTableActionsInOneRow(page, '.snapshot-table', '1200px snapshot actions')
    await screenshot(page, 'desktop-02-snapshot-actions-1200.png')
    await setViewport(page, { width: 1440, height: 1000 }, 'desktop snapshot actions restored')

    await page.locator('.snapshot-table tbody tr').first()
      .locator('.row-actions .btn')
      .nth(0)
      .click()
    const browserDrawer = page.locator('.modal.drawer')
    await browserDrawer.waitFor()
    await browserDrawer.locator('.snapshot-entry').first().waitFor()
    check(
      await browserDrawer.getByText('只读文件浏览', { exact: false }).isVisible(),
      'snapshot browser opens as a read-only drawer',
    )

    async function checkBrowserFits(viewport, label) {
      await setViewport(page, viewport, label)
      await browserDrawer.waitFor()
      const layout = await browserDrawer.evaluate((drawer) => {
        const body = drawer.querySelector('.modal-body')
        const browser = drawer.querySelector('.snapshot-browser')
        return {
          drawerClientWidth: drawer.clientWidth,
          drawerScrollWidth: drawer.scrollWidth,
          bodyClientWidth: body?.clientWidth || 0,
          bodyScrollWidth: body?.scrollWidth || 0,
          browserClientWidth: browser?.clientWidth || 0,
          browserScrollWidth: browser?.scrollWidth || 0,
          viewportWidth: window.innerWidth,
          right: drawer.getBoundingClientRect().right,
        }
      })
      check(
        layout.right <= layout.viewportWidth + 1 &&
          layout.drawerScrollWidth <= layout.drawerClientWidth + 1 &&
          layout.bodyScrollWidth <= layout.bodyClientWidth + 1 &&
          layout.browserScrollWidth <= layout.browserClientWidth + 1,
        `${label} snapshot browser has no horizontal overflow`,
      )
    }

    await checkBrowserFits({ width: 760, height: 900 }, 'tablet snapshot browser')
    await checkBrowserFits({ width: 520, height: 820 }, 'narrow snapshot browser')
    await checkBrowserFits({ width: 390, height: 844 }, 'mobile snapshot browser')
    await checkBrowserFits({ width: 1440, height: 1000 }, 'desktop snapshot browser')

    const browserSearch = browserDrawer.locator('.snapshot-search input')
    await browserSearch.fill('nested')
    await browserDrawer.locator('.snapshot-search button[type="submit"]').click()
    await browserDrawer.locator('.search-summary').waitFor()
    const nestedFolder = browserDrawer.locator('.snapshot-entry.directory')
      .filter({ hasText: 'nested' })
      .first()
    await nestedFolder.waitFor()
    await nestedFolder.locator('.entry-main').click()
    const selectedFileRow = browserDrawer.locator('.snapshot-entry')
      .filter({ hasText: 'data.txt' })
      .first()
    await selectedFileRow.waitFor()
    const selectedRestorePath = (await selectedFileRow.locator('.entry-path').innerText()).trim()
    check(
      /[\\/]data\.txt$/.test(selectedRestorePath),
      'snapshot search and directory navigation resolve an exact file path',
    )
    await browserDrawer.locator('.breadcrumbs').getByText('nested', { exact: true }).waitFor()
    await screenshot(page, 'desktop-03-snapshot-browser.png')

    await selectedFileRow.getByRole('button', { name: '还原此项', exact: true }).click()
    await page.locator('#restore-form').waitFor()
    check(
      (await page.locator('#restore-target').inputValue()) === '',
      'selective restore leaves the restore target blank',
    )
    check(
      (await page.locator('#restore-includes').inputValue()) === selectedRestorePath,
      'selective restore prefills only the selected snapshot path',
    )

    const selectiveRestoreResponse = page.waitForResponse((response) =>
      response.request().method() === 'POST' &&
      new URL(response.url()).pathname.endsWith('/restore'),
    )
    await page.locator('#restore-target').fill(selectiveRestoreDir)
    await page.locator('.modal-foot .btn.primary').click()
    const selectiveRestoreHTTPResponse = await selectiveRestoreResponse
    const selectiveRestoreBody = await selectiveRestoreHTTPResponse.text()
    check(
      selectiveRestoreHTTPResponse.ok(),
      `selective restore request succeeds: HTTP ${selectiveRestoreHTTPResponse.status()} ${selectiveRestoreBody}`,
    )
    let selectiveRestoreJob
    try {
      selectiveRestoreJob = JSON.parse(selectiveRestoreBody)
    } catch (error) {
      throw new Error(`selective restore returned invalid JSON: ${selectiveRestoreBody}`, {
        cause: error,
      })
    }
    await page.locator('#restore-form').waitFor({ state: 'detached' })
    await waitForJob(page, selectiveRestoreJob.id)
    const selectivelyRestoredFile = await waitFor(
      () => findFile(selectiveRestoreDir, 'data.txt'),
      'selectively restored data file',
    )
    check(
      fs.readFileSync(selectivelyRestoredFile, 'utf8').includes('payload-v1'),
      'selecting one file from the browser restores only that path',
    )
    await waitFor(
      () => page.locator('.snapshot-table tbody tr').first().locator('.row-actions .btn').nth(0).isEnabled(),
      'snapshot browser action re-enabled after selective restore',
    )

    const restoreResponse = page.waitForResponse((response) =>
      response.request().method() === 'POST' &&
      new URL(response.url()).pathname.endsWith('/restore'),
    )
    await page.locator('.snapshot-table tbody tr').first()
      .getByRole('button', { name: '还原', exact: true })
      .click()
    await page.locator('#restore-target').fill(restoreDir)
    await page.locator('.modal-foot .btn.primary').click()
    const restoreJob = await (await restoreResponse).json()
    await page.locator('#restore-form').waitFor({ state: 'detached' })
    await waitForJob(page, restoreJob.id)
    const restoredFile = await waitFor(
      () => findFile(restoreDir, 'data.txt'),
      'restored data file',
    )
    check(
      fs.readFileSync(restoredFile, 'utf8').includes('payload-v1'),
      'restored files contain the backed-up content',
    )

    let releaseSnapshotDeleteRequest
    let markSnapshotDeleteRequested
    const snapshotDeleteRequested = new Promise((resolve) => {
      markSnapshotDeleteRequested = resolve
    })
    const snapshotDeleteRelease = new Promise((resolve) => {
      releaseSnapshotDeleteRequest = resolve
    })
    const snapshotDeleteRoutePattern = `**/api/repositories/${repositoryID}/snapshots/*`
    await page.route(snapshotDeleteRoutePattern, async (route) => {
      if (route.request().method() !== 'DELETE') {
        await route.continue()
        return
      }
      markSnapshotDeleteRequested()
      await snapshotDeleteRelease
      await route.continue()
    })
    const deleteSnapshotResponse = page.waitForResponse((response) =>
      response.request().method() === 'DELETE' &&
      /\/api\/repositories\/[^/]+\/snapshots\/[^/]+$/.test(new URL(response.url()).pathname),
    )
    const deleteSnapshotRow = page.locator('.snapshot-table tbody tr').first()
    await deleteSnapshotRow
      .getByRole('button', { name: '删除', exact: true })
      .click()
    await page.locator('.modal-foot .btn.danger').click()
    await snapshotDeleteRequested
    await deleteSnapshotRow.waitFor({ state: 'detached', timeout: 1500 })
    check(
      (await page.locator('.modal-backdrop').count()) === 0,
      'snapshot delete dialog closes immediately while the request is still pending',
    )
    await page.locator('.tabs .tab').nth(1).click()
    await page.locator('.tabs .tab').nth(0).click()
    check(
      (await page.locator('.tabs .tab.active').innerText()).trim() === '快照',
      'snapshot deletion does not block unrelated tab navigation',
    )
    releaseSnapshotDeleteRequest()
    const deleteSnapshotJob = await (await deleteSnapshotResponse).json()
    await page.unroute(snapshotDeleteRoutePattern)
    await waitForJob(page, deleteSnapshotJob.id)
    await waitForSnapshotCount(page, repositoryID, 0)
    await page.getByText('快照已从仓库移除，但实际存储空间尚未回收。', { exact: true }).waitFor()
    check(true, 'single snapshot deletion removes exactly the selected snapshot')
    await page.getByRole('button', { name: '回收空间', exact: true }).click()
    await page.getByText('确认现在回收空间？', { exact: true }).waitFor()
    check(true, 'prune after delete requires a separate explicit confirmation')
    const pruneAfterDeleteResponse = page.waitForResponse((response) =>
      response.request().method() === 'POST' &&
      new URL(response.url()).pathname.endsWith('/prune'),
    )
    await page.getByRole('button', { name: '确认回收空间', exact: true }).click()
    const pruneAfterDeleteJob = await (await pruneAfterDeleteResponse).json()
    await waitForJob(page, pruneAfterDeleteJob.id)
    check(true, 'confirmed prune after delete completes successfully')

    await page.locator('.tabs .tab').nth(1).click()
    taskRow = page.locator('.task-table tbody tr').filter({ hasText: editedTaskName })
    for (let runIndex = 1; runIndex <= 3; runIndex += 1) {
      const runResponse = page.waitForResponse((response) =>
        response.request().method() === 'POST' &&
        new URL(response.url()).pathname.endsWith('/run'),
      )
      await taskRow.getByRole('button', { name: '立即执行' }).click()
      const job = await (await runResponse).json()
      await waitForJob(page, job.id)
      await waitForSnapshotCount(page, repositoryID, Math.min(runIndex, 2))
    }
    const limitedSnapshots = await snapshotsFor(page, repositoryID)
    check(
      limitedSnapshots.length === 2 && new Set(limitedSnapshots.map((item) => item.id)).size === 2,
      'snapshot limit 2 keeps only the two newest task snapshots after three runs',
    )

    await checkTableActionsInOneRow(page, '.task-table', 'desktop task actions')
    await screenshot(page, 'desktop-03-task-list.png')
    await setViewport(page, { width: 1200, height: 1000 }, '1200px task actions')
    await checkTableActionsInOneRow(page, '.task-table', '1200px task actions')
    await screenshot(page, 'desktop-03-task-actions-1200.png')
    await setViewport(page, { width: 1440, height: 1000 }, 'desktop task actions restored')
    await page.locator('.tabs .tab').nth(0).click()
    await page.locator('.snapshot-table tbody tr').first().waitFor()
    await screenshot(page, 'desktop-04-snapshot-list.png')

    await page.setViewportSize({ width: 390, height: 844 })
    await page.locator('.tabs .tab').nth(1).click()
    await page.locator('.task-table tbody tr').first().waitFor()
    await setViewport(page, { width: 390, height: 844 }, 'mobile task list')
    const mobileTaskLayout = await page.locator('.task-table').evaluate((table) => {
      const style = getComputedStyle(table)
      const firstRow = table.querySelector('tbody tr')
      const firstCell = firstRow?.querySelector('td')
      return {
        tableDisplay: style.display,
        rowDisplay: firstRow ? getComputedStyle(firstRow).display : '',
        cellDisplay: firstCell ? getComputedStyle(firstCell).display : '',
        cellLabel: firstCell ? getComputedStyle(firstCell, '::before').content : '',
      }
    })
    check(
      mobileTaskLayout.tableDisplay === 'block' &&
        mobileTaskLayout.rowDisplay === 'grid' &&
        mobileTaskLayout.cellDisplay === 'grid' &&
        mobileTaskLayout.cellLabel !== 'none',
      'mobile task table renders as labeled cards',
    )
    await screenshot(page, 'mobile-01-task-cards.png')

    await setViewport(page, { width: 1440, height: 1000 }, 'desktop after mobile check')
    taskRow = page.locator('.task-table tbody tr').filter({ hasText: editedTaskName })
    await taskRow.locator('.task-switch').click()
    await waitFor(async () => {
      const tasks = await tasksFor(page, repositoryID)
      return tasks.find((item) => item.id === taskID)?.enabled === false
    }, 'task disable')
    await taskRow.locator('.task-switch').click()
    await waitFor(async () => {
      const tasks = await tasksFor(page, repositoryID)
      return tasks.find((item) => item.id === taskID)?.enabled === true
    }, 'task re-enable')
    check(true, 'backup task can be disabled and re-enabled from its row')

    await page.locator('.page-actions .btn.primary').click()
    await page.locator('#task-form').waitFor()
    await page.locator('#task-name').fill(editedTaskName)
    await page.locator('#task-paths').fill(sourceDir)
    await page.locator('#task-snapshot-limit').fill('2')
    const duplicateResponse = page.waitForResponse((response) =>
      response.request().method() === 'POST' &&
      response.status() === 409 &&
      new URL(response.url()).pathname.endsWith(`/api/repositories/${repositoryID}/tasks`),
    )
    await page.locator('.modal-foot .btn.primary').click()
    await duplicateResponse
    await page.locator('#task-form .notice.danger').filter({ hasText: '同名' }).waitFor()
    check(true, 'duplicate backup task name shows an inline conflict message')
    const duplicateConsoleErrorIndex = report.consoleErrors.findIndex((entry) =>
      entry.text.includes('status of 409') &&
      entry.url.endsWith(`/api/repositories/${repositoryID}/tasks`),
    )
    check(duplicateConsoleErrorIndex >= 0, 'duplicate task conflict is the expected API 409')
    if (duplicateConsoleErrorIndex >= 0) {
      report.expectedConsoleErrors.push(
        report.consoleErrors.splice(duplicateConsoleErrorIndex, 1)[0],
      )
    }
    await page.locator('.modal-foot .btn').first().click()
    await page.locator('#task-form').waitFor({ state: 'detached' })

    const deleteTaskResponse = page.waitForResponse((response) =>
      response.request().method() === 'DELETE' &&
      new URL(response.url()).pathname.endsWith(`/api/repositories/${repositoryID}/tasks/${taskID}`),
    )
    await taskRow.getByRole('button', { name: '删除', exact: true }).click()
    await page.locator('.modal-foot .btn.danger').click()
    await deleteTaskResponse
    await waitFor(async () => (await tasksFor(page, repositoryID)).length === 0, 'task deletion')
    check(
      (await snapshotsFor(page, repositoryID)).length === 2,
      'deleting a backup task preserves its historical snapshots',
    )

    await page.locator('.tabs .tab').nth(2).click()
    await page.locator('#check-percent').selectOption('0')
    const checkResponse = page.waitForResponse((response) =>
      response.request().method() === 'POST' &&
      new URL(response.url()).pathname.endsWith('/check'),
    )
    await page.locator('.maintenance-grid article').nth(0)
      .locator('button.btn.primary')
      .click()
    const checkJob = await (await checkResponse).json()
    await waitForJob(page, checkJob.id)
    check(true, 'repository structure check completes successfully')

    const pruneResponse = page.waitForResponse((response) =>
      response.request().method() === 'POST' &&
      new URL(response.url()).pathname.endsWith('/prune'),
    )
    const maintenancePruneButton = page.locator('.maintenance-grid article').nth(2)
      .getByRole('button', { name: '立即回收空间', exact: true })
    await maintenancePruneButton.waitFor()
    await maintenancePruneButton.click()
    const pruneJob = await (await pruneResponse).json()
    await waitForJob(page, pruneJob.id)
    check(true, 'repository prune completes successfully')

    await page.locator('.page-actions').getByRole('button', { name: '连接测试' }).click()
    await page.locator('.connection-notice').waitFor()
    check(
      !(await page.locator('.connection-notice').evaluate((element) => element.classList.contains('danger'))),
      'repository connection test succeeds',
    )

    await page.locator('.back-link').click()
    await page.locator('.repositories-table').waitFor()
    check(
      report.consoleErrors.length === 0,
      `browser console has no unexpected errors (${report.consoleErrors.length})`,
    )
    check(report.pageErrors.length === 0, `browser has no page errors (${report.pageErrors.length})`)
    check(
      report.failedRequests.length === 0,
      `browser has no failed requests (${report.failedRequests.length})`,
    )
  } finally {
    if (browser) await browser.close().catch(() => {})
    bridge.kill()
    await new Promise((resolve) => {
      const timer = setTimeout(resolve, 3000)
      bridge.once('exit', () => {
        clearTimeout(timer)
        resolve()
      })
    })
    bridgeLog.end()
    fs.writeFileSync(
      path.join(runRoot, 'report.json'),
      JSON.stringify(report, null, 2),
      'utf8',
    )
  }
}

run().then(() => {
  console.log(JSON.stringify(report, null, 2))
}).catch((error) => {
  console.error(error.stack || error)
  console.error(JSON.stringify(report, null, 2))
  process.exitCode = 1
})
