import assert from 'node:assert/strict'
import { test } from 'node:test'
import { readFileSync } from 'node:fs'

const dashboard = readFileSync(new URL('DashboardPage.tsx', import.meta.url), 'utf8')
const app = readFileSync(new URL('../App.tsx', import.meta.url), 'utf8')
const styles = readFileSync(new URL('../styles.css', import.meta.url), 'utf8')
const loginAppearance = readFileSync(new URL('../loginAppearance.test.ts', import.meta.url), 'utf8')
const loginScript = readFileSync(new URL('../../../web/auth/appearance.js', import.meta.url), 'utf8')
const smoke = readFileSync(new URL('../../../scripts/console_layout_smoke.py', import.meta.url), 'utf8')
const refinement = readFileSync(new URL('../../../scripts/ui_refinement_smoke.py', import.meta.url), 'utf8')

test('U09 dashboard answers whether calls work, what needs action and recent results', () => {
  assert.match(dashboard, /aria-label="可调用性"/)
  assert.match(dashboard, /可调用|当前可调用|尚无调用/)
  assert.match(dashboard, /aria-label="需处理事项"/)
  assert.match(dashboard, /待处理|需要处理/)
  assert.match(dashboard, /aria-label="概览近况"/)
  assert.match(dashboard, /最近/)
})

test('U09 dashboard summary cards stack before their text becomes unreadable', () => {
  assert.match(
    styles,
    /@media \(max-width: 620px\)[\s\S]*?\.dashboard-overview-strip\s*\{[^}]*grid-template-columns:\s*minmax\(0,\s*1fr\)/,
  )
})

test('U09 abnormal dashboard tasks are linked and normal work is not interrupted', () => {
  assert.match(dashboard, /abnormal-only/)
  assert.match(dashboard, /RuntimeHealthSummary/)
  assert.match(dashboard, /href="#\/health"/)
  assert.match(styles, /\.dashboard-attention-shell:empty|\.dashboard-attention-shell\s*\{/)
  assert.match(smoke, /Dashboard connectivity and abnormal attention/)
  assert.match(smoke, /Dashboard healthy state keeps attention folded/)
})

test('U09 browser smoke locks dashboard first-screen conclusions', () => {
  assert.match(smoke, /dashboard-overview-strip/)
  assert.match(smoke, /get_by_label\('可调用性'\)\)\.to_contain_text\('失败需核对'\)/)
  assert.match(smoke, /get_by_label\('需处理事项'\)\)\.to_contain_text\('1 项需核对'\)/)
  assert.match(smoke, /get_by_label\('概览近况'\)\)\.to_contain_text\('1842 次请求'\)/)
  assert.match(smoke, /\.dashboard-attention-shell\.abnormal-only/)
  assert.match(smoke, /Dashboard connectivity and abnormal attention/)
  assert.match(smoke, /Dashboard healthy state keeps attention folded/)
  assert.match(smoke, /dashboard-attention-scoped/)
})

test('U09 onboarding return keeps its source scope across initial configuration screens', () => {
  assert.match(app, /connect-return/)
  assert.match(app, /onboarding=1/)
  assert.match(refinement, /import_navigation/)
  assert.match(refinement, /浏览器页面助手/)
  assert.match(refinement, /All API Hub 文件/)
  assert.match(smoke, /announcements-onboarding/)
  assert.match(smoke, /Forums and announcements keep onboarding return/)
})

test('U09 login appearance follows saved console preference without remote styling', () => {
  assert.match(loginAppearance, /login honors every console preset and installed font option/)
  assert.match(loginAppearance, /login preference precedence matches console keys/)
  assert.match(loginAppearance, /unavailable, malformed and untrusted preferences retain safe defaults/)
  assert.match(loginScript, /Never apply user custom CSS, wallpaper URLs or remote fonts/)
  assert.match(loginScript, /pivotflow_appearance/)
})
