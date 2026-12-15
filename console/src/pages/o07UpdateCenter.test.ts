import assert from 'node:assert/strict'
import { test } from 'node:test'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import vm from 'node:vm'
import ts from 'typescript'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import type { VersionInfo } from '../types.ts'

const require = createRequire(import.meta.url)
const pageURL = new URL('SystemSettingsPageV2.tsx', import.meta.url)

function loadComponent(file: URL): Record<string, any> {
  const source = readFileSync(file, 'utf8') + (file.href === pageURL.href ? '\nexport { UpdatePanel }' : '')
  const compiled = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX, target: ts.ScriptTarget.ES2022 },
  }).outputText
  const module = { exports: {} }
  const load = (name: string): any => {
    if (!name.startsWith('.')) return require(name)
    if (name.endsWith('.css')) return {}
    if (name === '../components/HelpTip') return { default: () => null }
    return {}
  }
  vm.runInNewContext(`(function(require,module,exports){${compiled}\n})`, { console })(load, module, module.exports)
  return module.exports
}

const UpdatePanel = loadComponent(pageURL).UpdatePanel

function render(info: VersionInfo | null, checking = false): string {
  return renderToStaticMarkup(createElement(UpdatePanel, { info, checking, check() {} }))
}

test('O07 actual panel translates every readiness check and state into Chinese', () => {
  const html = render({
    version: 'v1.0.0', upgrade_readiness: {
      ready: false, status: 'blocked', reasons: ['需核对备份'], checks: {
        release_class: 'accepted', artifact_identity: 'unverified', signature_identity: 'unverified',
        schema_compatibility: 'unknown', backup_generation: 'unknown', post_backup_changes: 'unknown',
        credential_rotation: 'unknown', automatic_application: 'disabled',
      },
    },
  })
  for (const text of ['发布类别：已接受', '制品身份：未验证', '签名身份：未验证', '数据库兼容性：未知', '备份代际：未知', '备份后变更：未知', '凭证轮换：未知', '自动应用：已禁用']) {
    assert.ok(html.includes(text), `rendered check missing: ${text}`)
  }
  assert.ok(html.includes('升级前检查未通过'))
  assert.ok(html.includes('不会自动下载、替换或重启'))
  assert.ok(html.includes('签名未验证'))
})

test('O07 actual panel keeps unknown checks and statuses visible with conservative fallback', () => {
  const html = render({ version: 'v1.0.0', upgrade_readiness: {
    ready: false, status: 'blocked', reasons: [], checks: { future_check: 'future_state', artifact_identity: 'blocked', constructor: 'toString' },
  } })
  assert.ok(html.includes('未知检查（future_check）：未知状态（future_state）'))
  assert.ok(html.includes('制品身份：已阻断'))
  assert.ok(html.includes('未知检查（constructor）：未知状态（toString）'))
})

test('O07 actual panel prioritizes failed checks over a cached available release', () => {
  const html = render({ version: 'v1.0.0', latest_version: 'v1.1.0', has_update: true, error: 'upstream offline' })
  assert.ok(html.includes('检查失败'))
  assert.ok(html.includes('upstream offline'))
  assert.ok(html.includes('v1.1.0'))
  assert.ok(!html.includes('发现新版本'))
  assert.ok(!html.includes('class="has-update"'))
})

test('O07 actual panel keeps classification conservative and disables a running check', () => {
  const html = render({ version: 'main', release_class: { channel: 'stable', kind: 'unclassified', stable: false } }, true)
  assert.ok(html.includes('未分类'))
  assert.ok(html.includes('未获取制品身份'))
  assert.ok(html.includes('disabled=""'))
  assert.ok(html.includes('检查中'))
})

test('O07 actual panel prioritizes LastError even if only a cached update flag is present', () => {
  const info: VersionInfo = { version: 'v1.0.0', latest_version: 'v1.1.0', has_update: true, last_error: 'metadata unavailable', error: 'old error' }
  const html = render(info)
  assert.ok(html.includes('检查失败'))
  assert.ok(html.includes('metadata unavailable'))
  assert.ok(!html.includes('old error'))
  assert.ok(!html.includes('发现新版本'))
})

test('O07 actual panel labels the last successful check and omits unobserved timestamps', () => {
  const html = render({ version: 'v1.0.0', last_check: '2026-12-11T00:00:00Z', last_error: 'offline' })
  assert.ok(html.includes('最近成功检查'))
  assert.ok(html.includes('检查失败'))
  for (const timestamp of ['0001-01-01T00:00:00Z', 'invalid']) {
    assert.ok(!render({ version: 'v1.0.0', last_check: timestamp }).includes('最近成功检查'))
  }
})
