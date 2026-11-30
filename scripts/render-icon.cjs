const path = require('node:path')
const fs = require('node:fs')

const projectRoot = path.resolve(__dirname, '..')
const runtimeModules = path.join(
  process.env.CODEX_RUNTIME_ROOT || '',
  'node',
  'node_modules',
  'playwright',
)

const { chromium } = require(runtimeModules)

async function main() {
  const edgePath = 'C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe'
  const browser = await chromium.launch({
    headless: true,
    executablePath: edgePath,
  })
  try {
    const page = await browser.newPage({
      viewport: { width: 512, height: 512 },
      deviceScaleFactor: 1,
    })
    const iconSource = path.join(projectRoot, 'assets', 'icon.svg')
    const iconMarkup = fs.readFileSync(iconSource, 'utf8')
    await page.setContent(
      `<!doctype html><html><head><style>html,body{margin:0;width:512px;height:512px;overflow:hidden}svg{display:block;width:512px;height:512px}</style></head><body>${iconMarkup}</body></html>`,
    )
    await page.evaluate(() => {
      document.documentElement.style.margin = '0'
      document.body.style.margin = '0'
      const icon = document.querySelector('svg')
      icon.setAttribute('width', '512')
      icon.setAttribute('height', '512')
    })
    await page.screenshot({
      path: path.join(projectRoot, 'stage', 'icon.png'),
      omitBackground: true,
    })
  } finally {
    await browser.close()
  }
}

main().catch((error) => {
  console.error(error)
  process.exitCode = 1
})
