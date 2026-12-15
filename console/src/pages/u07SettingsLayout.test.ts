import assert from 'node:assert/strict'
import { test } from 'node:test'
import { readFileSync } from 'node:fs'

const page = readFileSync(new URL('SystemSettingsPageV2.tsx', import.meta.url), 'utf8')
const css = readFileSync(new URL('settingsRefinement.css', import.meta.url), 'utf8')
const workspace = readFileSync(new URL('settingsWorkspace.ts', import.meta.url), 'utf8')
const smoke = readFileSync(new URL('../../../scripts/console_layout_smoke.py', import.meta.url), 'utf8')

test('U07 settings use bounded two-level navigation and a scrolling editor', () => {
  assert.match(page, /<aside className="settings-groups" aria-label="设置分类">/)
  assert.match(page, /<nav className="settings-local-nav" aria-label="当前设置分组">/)
  assert.match(page, /className="settings-editor-content" role="region"/)
  assert.match(css, /\.settings-editor-content \{[\s\S]*?\}/)
})

test('U07 unsaved state stays visible across category and search views', () => {
  assert.match(page, /settings-dirty-marker/)
  assert.match(page, /仅看已修改/)
  assert.match(page, /settings-modified-filter/)
  assert.match(page, /settings-savebar/)
  assert.match(page, /保存 \$\{dirty\.size\} 项设置/)
})

test('U07 timeout drafts preserve invalid values and identify restart-required settings', () => {
  assert.match(smoke, /Retained invalid settings draft has an accessible error association/)
  assert.match(smoke, /Invalid draft revealed after saving is blocked/)
  assert.match(page, /保存后重启生效/)
  assert.match(workspace, /connection_reuse/)
})

test('U07 mobile settings stay in document flow and keep save actions reachable', () => {
  const mobile = css.slice(css.indexOf('@media (max-width: 900px)'))
  assert.match(mobile, /settings-editor-content/)
  assert.match(page, /<footer className="settings-savebar"/)
})
