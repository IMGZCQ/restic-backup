const fs = require('node:fs')
const path = require('node:path')

const projectRoot = path.resolve(__dirname, '..')
const runtimeModules = path.join(
  process.env.CODEX_RUNTIME_ROOT || '',
  'node',
  'node_modules',
  'playwright',
)
const { chromium } = require(runtimeModules)

const baseURL = 'http://127.0.0.1:18082/apps/mdesk.backup.restic/'
const edgePath = 'C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe'
const artifactsDir = path.join(projectRoot, '.tmp', 'e2e-artifacts')
const runRoot = path.join(projectRoot, '.tmp', 'e2e-run')
const sourceDir = path.join(runRoot, 'source')
const repositoryDir = path.join(runRoot, 'repository')
const result = {
  checks: [],
  consoleErrors: [],
  pageErrors: [],
  failedRequests: [],
}

function check(condition, message) {
  if (!condition) throw new Error(message)
  result.checks.push(message)
}

function isExpectedConsoleError(message) {
  const locationURL = message.location()?.url || ''
  return (
    (message.text().includes('Failed to load resource') &&
      /\/api\/repositories\/[^/]+\/test(?:[?#]|$)/.test(locationURL)) ||
    (process.platform === 'win32' &&
      message.text().includes('400 (Bad Request)') &&
      /\/api\/filesystem(?:[?#]|$)/.test(locationURL))
  )
}

async function checkLayout(page, label) {
  const metrics = await page.evaluate(() => ({
    bodyWidth: document.body.scrollWidth,
    viewportWidth: document.documentElement.clientWidth,
  }))
  check(
    metrics.bodyWidth <= metrics.viewportWidth + 1,
    `${label} 无水平溢出 (${metrics.bodyWidth}/${metrics.viewportWidth})`,
  )
}

async function main() {
  fs.rmSync(runRoot, { recursive: true, force: true })
  fs.mkdirSync(sourceDir, { recursive: true })
  fs.mkdirSync(repositoryDir, { recursive: true })
  fs.mkdirSync(artifactsDir, { recursive: true })
  fs.writeFileSync(path.join(sourceDir, 'readme.txt'), 'MDesk restic UI E2E test\n', 'utf8')
  fs.mkdirSync(path.join(sourceDir, 'nested'), { recursive: true })
  fs.writeFileSync(path.join(sourceDir, 'nested', 'data.txt'), 'backup payload\n', 'utf8')

  const browser = await chromium.launch({ headless: true, executablePath: edgePath })
  const context = await browser.newContext({
    viewport: { width: 1440, height: 1000 },
    deviceScaleFactor: 1,
  })
  const page = await context.newPage()
  page.on('console', (message) => {
    if (message.type() === 'error' && !isExpectedConsoleError(message)) {
      result.consoleErrors.push({
        text: message.text(),
        url: message.location()?.url || '',
      })
    }
  })
  page.on('pageerror', (error) => result.pageErrors.push(error.message))
  page.on('requestfailed', (request) => {
    result.failedRequests.push({
      url: request.url(),
      error: request.failure()?.errorText || 'unknown',
    })
  })

  try {
    await page.goto(baseURL, { waitUntil: 'networkidle' })
    await page.getByRole('heading', { name: '备份总览' }).waitFor()
    await checkLayout(page, '桌面端 1440px')
    await page.setViewportSize({ width: 1440, height: 720 })
    const mainScrollArea = page.locator('.main-shell > main')
    const sidebarBeforeScroll = await page.locator('.sidebar').boundingBox()
    const scrollMetrics = await mainScrollArea.evaluate((element) => {
      element.scrollTop = element.scrollHeight
      return {
        clientHeight: element.clientHeight,
        scrollHeight: element.scrollHeight,
        scrollTop: element.scrollTop,
        documentScrollTop: document.scrollingElement.scrollTop,
      }
    })
    await page.waitForTimeout(100)
    const sidebarAfterScroll = await page.locator('.sidebar').boundingBox()
    check(
      scrollMetrics.scrollHeight > scrollMetrics.clientHeight && scrollMetrics.scrollTop > 0,
      '桌面端主内容使用独立滚动区域',
    )
    check(
      scrollMetrics.documentScrollTop === 0 &&
        Boolean(sidebarBeforeScroll && sidebarAfterScroll) &&
        Math.abs(sidebarBeforeScroll.y - sidebarAfterScroll.y) <= 1,
      '桌面端主内容滚动时侧边栏保持固定',
    )
    await mainScrollArea.evaluate((element) => {
      element.scrollTop = 0
    })
    await page.setViewportSize({ width: 1440, height: 1000 })
    await page.screenshot({
      path: path.join(artifactsDir, 'desktop-dashboard.png'),
      fullPage: true,
    })

    const apiSystem = await page.evaluate(async () => {
      const response = await fetch('api/system')
      if (!response.ok) throw new Error(`system API returned ${response.status}`)
      return response.json()
    })
    check(apiSystem.resticVersion?.includes('restic 0.19.1'), '页面内 system API 返回 restic 0.19.1')

    const navigation = page.getByRole('navigation', { name: '主导航' })
    await navigation.getByRole('button', { name: /备份仓库/ }).click()
    await page.getByRole('heading', { name: '备份仓库', level: 2 }).waitFor()
    await page.getByRole('button', { name: '新建仓库' }).first().click()
    await page.getByRole('heading', { name: '新建备份仓库' }).waitFor()
    await checkLayout(page, '桌面端仓库弹窗')

    await page.locator('.mode-option').nth(1).click()
    await page.getByLabel('SSH 用户').fill('root')
    await page.getByLabel('主机名或 IP').fill('example.test')
    await page.getByLabel('远端仓库绝对路径').fill('/srv/restic')
    await page.getByLabel('SSH 端口').fill('2222')
    await page.getByLabel('SSH 认证方式').selectOption('password')
    await page.getByLabel('SSH 登录密码').fill('preview-only-password')
    await page.getByText('root@example.test:2222', { exact: true }).waitFor()
    await page.getByText('sftp:root@example.test:/srv/restic', { exact: true }).waitFor()
    check(true, 'SSH 端口端点与不含端口的 restic URI 分别正确预览')
    await page.screenshot({
      path: path.join(artifactsDir, 'desktop-sftp-port-preview.png'),
      fullPage: true,
    })
    await page.getByRole('button', { name: '取消' }).click()
    await page.getByRole('heading', { name: '新建备份仓库' }).waitFor({ state: 'detached' })

    await page.getByRole('button', { name: '新建仓库' }).first().click()
    await page.getByRole('heading', { name: '新建备份仓库' }).waitFor()
    check(
      (await page.locator('label[for="repo-password"]').count()) === 0 &&
        (await page.getByLabel('使用仓库加密密码').count()) === 1,
      '仓库加密密码仅保留复选框标签，没有重复可见字段标签',
    )
    const repositoryName = `E2E ${Date.now()}`
    await page.getByLabel('仓库名称').fill(repositoryName)
    check(
      !(await page.getByLabel('使用仓库加密密码').isChecked())
        && (await page.getByLabel('仓库加密密码', { exact: true }).isDisabled()),
      '新仓库默认不使用加密密码',
    )
    check(
      (await page.getByText('无密码模式使用 restic 的 --insecure-no-password').count()) === 0,
      '无密码模式不再显示冗长安全提示',
    )
    await page.getByLabel('使用仓库加密密码').check()
    await page.getByLabel('仓库加密密码', { exact: true }).fill('mdesk-e2e-password')
    await page.getByLabel('本机仓库目录').fill(repositoryDir)
    await page.getByRole('button', { name: '选择目录' }).click()
    await page.getByRole('heading', { name: '选择本机仓库目录' }).waitFor()
    await page.keyboard.press('Escape')
    await page.getByRole('heading', { name: '选择本机仓库目录' }).waitFor({ state: 'detached' })
    await page.getByRole('heading', { name: '新建备份仓库' }).waitFor()
    check(true, '嵌套路径选择弹窗按 Escape 时只关闭最上层')
    await page.getByRole('button', { name: '选择目录' }).click()
    await page.getByRole('heading', { name: '选择本机仓库目录' }).waitFor()
    await page.getByRole('button', { name: '选择当前目录' }).click()
    check(
      (await page.getByLabel('本机仓库目录').inputValue()) === repositoryDir,
      '仓库表单可从本机目录选择器回填绝对路径',
    )
    await page.screenshot({
      path: path.join(artifactsDir, 'desktop-create-repository.png'),
      fullPage: true,
    })
    await page.getByRole('button', { name: '取消' }).click()
    await page.getByRole('heading', { name: '新建备份仓库' }).waitFor({ state: 'detached' })
    const createdRepository = await page.evaluate(async ({ name, location }) => {
      const response = await fetch('api/repositories', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          name,
          location,
          password: 'mdesk-e2e-password',
          passwordless: false,
          env: {},
          sftp: null,
          sshPassword: '',
        }),
      })
      if (!response.ok) {
        throw new Error(`create repository API returned ${response.status}: ${await response.text()}`)
      }
      return response.json()
    }, { name: repositoryName, location: repositoryDir })
    await page.getByRole('row', { name: new RegExp(repositoryName) }).waitFor()
    check(Boolean(createdRepository.repository?.id), '创建仓库配置并开始初始化')

    const repositories = await page.evaluate(async () => {
      const response = await fetch('api/repositories')
      if (!response.ok) throw new Error(`repositories API returned ${response.status}`)
      return (await response.json()).repositories
    })
    const repository = repositories.find((item) => item.name === repositoryName)
    check(Boolean(repository), '仓库出现在 repositories API')

    await page.waitForFunction(
      async ({ repositoryId }) => {
        const response = await fetch('api/jobs')
        if (!response.ok) return false
        const jobs = (await response.json()).jobs || []
        return jobs.some(
          (job) =>
            job.repositoryId === repositoryId &&
            job.action === 'init' &&
            job.status === 'success',
        )
      },
      { repositoryId: repository.id },
      { timeout: 60000 },
    )
    check(true, 'restic 仓库初始化任务成功')

    const repositoryRow = page.getByRole('row', { name: new RegExp(repositoryName) })
    await repositoryRow.getByRole('button', { name: '打开' }).click()
    await page.getByRole('heading', { name: repositoryName, level: 2 }).waitFor()
    await page.getByRole('button', { name: '测试连接' }).click()
    await page.getByText(/连接正常/).waitFor({ timeout: 15000 })
    check(true, '仓库测试连接成功状态可见')

    const testPattern = '**/api/repositories/*/test'
    await page.route(testPattern, (route) => route.fulfill({
      status: 503,
      contentType: 'application/json',
      body: JSON.stringify({ error: 'Connection refused' }),
    }))
    await page.getByRole('button', { name: '测试连接' }).click()
    await page.getByText(/目标服务器拒绝连接/).waitFor()
    check(true, '仓库测试连接失败状态可见')
    await page.unroute(testPattern)

    await page.getByRole('tab', { name: '备份', exact: true }).click()
    const tagsBox = await page.locator('#backup-tags').boundingBox()
    const hostBox = await page.locator('#backup-host').boundingBox()
    check(
      Boolean(tagsBox && hostBox) && Math.abs(tagsBox.y - hostBox.y) <= 1,
      '备份标签与主机名字段顶部水平对齐',
    )
    await page.getByRole('button', { name: '选择文件或文件夹' }).click()
    await page.getByRole('heading', { name: '选择备份文件或文件夹' }).waitFor()
    await page.getByLabel('目录路径').fill(sourceDir)
    await page.getByRole('button', { name: '前往' }).click()
    await page.getByText(sourceDir, { exact: true }).waitFor()
    await page.getByRole('button', { name: '选择当前目录' }).click()
    await page.getByRole('button', { name: '添加所选路径' }).click()
    check(
      (await page.getByLabel('备份路径').inputValue()) === sourceDir,
      '备份路径选择器可回填并合并目录路径',
    )
    await page.locator('#backup-tags').fill('e2e, repeat')
    await page.locator('#backup-host').fill('e2e-host')
    const backupForm = page.locator('form').filter({ has: page.getByLabel('备份路径') })
    await backupForm.getByRole('button', { name: '开始备份' }).click()
    await page.getByText('备份任务已开始。').waitFor({ timeout: 15000 })

    await page.waitForFunction(
      async ({ repositoryId }) => {
        const response = await fetch('api/jobs')
        if (!response.ok) return false
        const jobs = (await response.json()).jobs || []
        return jobs.some(
          (job) =>
            job.repositoryId === repositoryId &&
            job.action === 'backup' &&
            job.status === 'success',
        )
      },
      { repositoryId: repository.id },
      { timeout: 60000 },
    )
    check(true, '通过 UI 提交并完成真实 restic 备份')

    await page.getByRole('tab', { name: '快照', exact: true }).click()
    await page.getByText(sourceDir, { exact: true }).waitFor({ timeout: 15000 })
    check(true, '快照视图显示已备份目录路径')
    await page.screenshot({
      path: path.join(artifactsDir, 'desktop-repository-snapshots.png'),
      fullPage: true,
    })

    const snapshotRow = page.getByRole('row').filter({ hasText: sourceDir }).first()
    await snapshotRow.getByRole('button', { name: '再次备份' }).click()
    const backupPaths = page.getByLabel('备份路径')
    await backupPaths.waitFor()
    check(
      (await backupPaths.inputValue()) === sourceDir,
      '快照再次备份会预填该快照的备份路径',
    )
    check(
      (await page.locator('#backup-tags').inputValue()) === 'e2e, repeat',
      '快照再次备份会预填该快照的标签',
    )
    check(
      (await page.locator('#backup-host').inputValue()) === 'e2e-host',
      '快照再次备份会预填该快照的主机名',
    )

    await page.getByRole('button', { name: '新建备份' }).click()
    const newBackupTags = await page.locator('#backup-tags').inputValue()
    const newBackupHost = await page.locator('#backup-host').inputValue()
    check(
      (await backupPaths.inputValue()) === '',
      '顶部新建备份使用空白表单',
    )
    check(
      newBackupTags === '' && newBackupHost === '',
      `顶部新建备份会清空标签与主机名 (${newBackupTags}|${newBackupHost})`,
    )

    await backupPaths.fill('/tmp/unsaved-form-value')
    await page.locator('#backup-tags').fill('unsaved-tag')
    await page.locator('#backup-host').fill('unsaved-host')
    await page.getByRole('tab', { name: '快照', exact: true }).click()
    await page.getByRole('tab', { name: '备份', exact: true }).click()
    const switchedTags = await page.locator('#backup-tags').inputValue()
    const switchedHost = await page.locator('#backup-host').inputValue()
    check(
      (await backupPaths.inputValue()) === '' && switchedTags === '' && switchedHost === '',
      `普通切换到备份选项卡时不预填旧设置 (${switchedTags}|${switchedHost})`,
    )

    await page.reload({ waitUntil: 'networkidle' })
    await page.getByRole('heading', { name: '备份总览' }).waitFor()
    await navigation.getByRole('button', { name: /备份仓库/ }).click()
    await page.getByRole('heading', { name: '备份仓库', level: 2 }).waitFor()
    await page
      .getByRole('row', { name: new RegExp(repositoryName) })
      .getByRole('button', { name: '打开' })
      .click()
    await page.getByRole('heading', { name: repositoryName, level: 2 }).waitFor()
    await page.getByRole('tab', { name: '备份', exact: true }).click()
    const reloadedTags = await page.locator('#backup-tags').inputValue()
    const reloadedHost = await page.locator('#backup-host').inputValue()
    check(
      (await page.getByLabel('备份路径').inputValue()) === '' &&
        reloadedTags === '' &&
        reloadedHost === '',
      `刷新页面后备份选项卡仍保持空白 (${reloadedTags}|${reloadedHost})`,
    )

    await page.getByRole('tab', { name: '还原', exact: true }).click()
    const snapshotField = await page.getByLabel('快照').boundingBox()
    const targetField = await page.getByLabel('还原到').boundingBox()
    check(
      Boolean(snapshotField && targetField) &&
        Math.abs(snapshotField.y - targetField.y) <= 1,
      `还原快照与目标目录字段顶部水平对齐 (${snapshotField?.y ?? 'n/a'}/${targetField?.y ?? 'n/a'})`,
    )
    await page.getByRole('button', { name: '选择目录' }).click()
    await page.getByRole('heading', { name: '选择还原目标目录' }).waitFor()
    await page.getByLabel('目录路径').fill(sourceDir)
    await page.getByRole('button', { name: '前往' }).click()
    await page.getByText(sourceDir, { exact: true }).waitFor()
    await page.getByRole('button', { name: '选择当前目录' }).click()
    check(
      (await page.getByLabel('还原到').inputValue()) === sourceDir,
      '还原目标目录选择器可回填路径且仍可手动编辑',
    )

    await navigation.getByRole('button', { name: /任务活动/ }).click()
    await page.getByRole('heading', { name: '任务活动', level: 2 }).waitFor()
    await page.getByText('初始化', { exact: false }).first().waitFor()
    check(
      (await page.locator('.activity-inline-detail:visible').count()) === 0
        && (await page.locator('.job-detail-side:visible').count()) === 1,
      '宽屏活动详情显示在右侧栏',
    )

    await navigation.getByRole('button', { name: /设置/ }).click()
    await page.getByRole('heading', { name: '设置', level: 2 }).waitFor()
    await page.getByLabel('默认主机名').waitFor()
    await page.getByRole('heading', { name: '上手三部曲', level: 3 }).waitFor()
    await page.getByText('为备份还原创建一个快照仓库').waitFor()
    await page.getByText('在仓库内创建一个备份任务').waitFor()
    await page.getByText('在仓库内选择快照执行还原').waitFor()
    await page.getByRole('heading', { name: '关于', level: 3 }).waitFor()
    await page.getByText('米恋泥', { exact: true }).waitFor()
    await page.getByText('Restic Backup', { exact: true }).last().waitFor()
    check(
      (await page.getByRole('heading', { name: '安全边界', level: 3 }).count()) === 0,
      '设置页显示关于信息且已移除安全边界',
    )
    await page.getByText('投喂入口', { exact: true }).click()
    const supportQR = page.locator('.pay-fold-body img')
    await supportQR.waitFor()
    await supportQR.scrollIntoViewIfNeeded()
    await page.waitForFunction(() => {
      const image = document.querySelector('.pay-fold-body img')
      return Boolean(image && image.complete && image.naturalWidth > 0)
    })
    const supportQRLoaded = await supportQR.evaluate(
      (image) => image.complete && image.naturalWidth > 0,
    )
    check(supportQRLoaded, 'MDesk 投喂二维码已内置并成功显示')
    await page.screenshot({
      path: path.join(artifactsDir, 'desktop-settings-about.png'),
      fullPage: true,
    })

    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto(baseURL, { waitUntil: 'networkidle' })
    await page.getByRole('heading', { name: '备份总览' }).waitFor()
    await checkLayout(page, '移动端 390px')
    await page.getByRole('button', { name: '打开菜单' }).click()
    await page.getByRole('navigation', { name: '主导航' }).waitFor()
    await page.getByRole('button', { name: '关闭菜单' }).waitFor()
    await page.locator('.sidebar .brand strong').waitFor()
    await page.waitForTimeout(250)
    const sidebarBox = await page.locator('.sidebar').boundingBox()
    check(
      Boolean(sidebarBox && sidebarBox.x >= -1 && sidebarBox.width >= 240),
      '移动端侧栏完全展开',
    )
    await page.screenshot({
      path: path.join(artifactsDir, 'mobile-dashboard-menu.png'),
      fullPage: false,
    })
    check(true, '移动端菜单可打开并包含关闭控件')

    await page.getByRole('navigation', { name: '主导航' }).getByRole('button', { name: /任务活动/ }).click()
    await page.getByRole('heading', { name: '任务活动', level: 2 }).waitFor()
    await page.locator('.sidebar.open').waitFor({ state: 'detached' })
    await page.waitForTimeout(300)
    await page.locator('.activity-entry.active .activity-inline-detail').waitFor()
    check(
      (await page.locator('.job-detail-side:visible').count()) === 0
        && (await page.locator('.activity-entry.active .activity-inline-detail').isVisible()),
      '窄屏活动详情在选中条目内展开而不是排到列表底部',
    )
    await page.screenshot({
      path: path.join(artifactsDir, 'mobile-activity-inline-detail.png'),
      fullPage: true,
    })

    await page.getByRole('button', { name: '打开菜单' }).click()
    await page.getByRole('navigation', { name: '主导航' }).getByRole('button', { name: /设置/ }).click()
    await page.getByRole('heading', { name: '设置', level: 2 }).waitFor()
    await page.locator('.sidebar.open').waitFor({ state: 'detached' })
    await page.waitForTimeout(350)
    await checkLayout(page, '移动端设置页 390px')
    await page.locator('.main-shell > main').evaluate((element) => {
      element.scrollTop = element.scrollHeight
    })
    await page.getByRole('heading', { name: '关于', level: 3 }).waitFor()
    await page.screenshot({
      path: path.join(artifactsDir, 'mobile-settings-about.png'),
      fullPage: false,
    })
    check(true, '移动端关于页可完整显示且无水平溢出')

    check(result.consoleErrors.length === 0, '浏览器无 console error')
    check(result.pageErrors.length === 0, '页面无未捕获异常')
    check(result.failedRequests.length === 0, '页面无失败网络请求')
  } finally {
    await browser.close()
  }

  console.log(JSON.stringify(result, null, 2))
}

main().catch((error) => {
  console.error(error)
  console.error(JSON.stringify(result, null, 2))
  process.exitCode = 1
})
