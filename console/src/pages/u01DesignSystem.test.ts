import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const styles = readFileSync(new URL('../styles.css', import.meta.url), 'utf8')
const app = readFileSync(new URL('../App.tsx', import.meta.url), 'utf8')
const sample = readFileSync(new URL('DesignSystemSamplePage.tsx', import.meta.url), 'utf8')

const rules = (selector: string): string[] => {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  return [...styles.matchAll(new RegExp(`(?:^|[},])\\s*${escaped}\\s*\\{([^}]*)\\}`, 'g'))].map((match) => match[1])
}

const has = (bodies: string[], declaration: RegExp): boolean => bodies.some((body) => declaration.test(body))

test('U01 spacing tokens cover the documented 4/8/12/16/24/32 scale', () => {
  const roots = rules(':root')
  for (const [name, token] of Object.entries({ xs: '--space-1', sm: '--space-2', md: '--space-3', lg: '--space-4', xl: '--space-5', xxl: '--space-6' })) {
    assert.ok(has(roots, new RegExp(`--space-${name}:\\s*var\\(${token}\\);`)), `缺少 --space-${name}: var(${token})`)
  }
})

test('U01 body and helper text sizes stay in their declared ranges', () => {
  const roots = rules(':root')
  assert.ok(has(roots, /--fs-body:\s*14px;/))
  assert.ok(has(roots, /--fs-lead:\s*16px;/))
  assert.ok(has(roots, /--fs-helper:\s*12px;/))
})

test('U01 comfortable and compact densities are explicit and reusable', () => {
  assert.match(styles, /:root\[data-density="comfortable"\]\s*\{/)
  assert.match(styles, /:root\[data-density="compact"\]\s*\{/)
  assert.match(styles, /\.pf-page\[data-density="comfortable"\]\s*\{/)
  assert.match(styles, /\.pf-page\[data-density="compact"\]\s*\{/)
  assert.match(styles, /\.pf-page\s*\{/)
  assert.match(styles, /\.pf-toolbar\s*\{/)
  assert.match(styles, /\.pf-row\s*\{/)
  assert.match(styles, /\.pf-detail\s*\{/)
  assert.match(styles, /\.pf-state\s*\{/)
})

test('U01 dark theme primary button and status badges remain readable', () => {
  const dark = rules(':root[data-theme="dark"]')
  assert.ok(has(dark, /--primary-foreground:/))
  assert.ok(has(dark, /--green-text:\s*var\(--green\)/))
  assert.ok(has(dark, /--amber-text:\s*var\(--amber\)/))
  assert.ok(has(dark, /--coral-text:\s*var\(--coral\)/))
  assert.ok(has(dark, /--blue-text:\s*var\(--blue\)/))
  assert.ok(has(rules('.primary-button'), /var\(--primary-foreground/))
})

test('U01 sample route is reachable and demonstrates shared semantics', () => {
  assert.match(app, /DesignSystemSamplePage/)
  assert.match(app, /path="\/design-system"/)
  for (const label of ['页头', '工具栏', '列表行', '状态', '详情', '空状态', '错误状态', '加载状态', '提示', '切换控件']) {
    assert.ok(sample.includes(label), `样例缺少 ${label}`)
  }
})
