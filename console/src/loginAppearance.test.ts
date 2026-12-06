import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import vm from 'node:vm'
import { themeFontOptions, themePresetOptions } from './theme.ts'

const script = readFileSync(new URL('../../web/auth/appearance.js', import.meta.url), 'utf8')
function apply(stored: Record<string, string>, dark = false, blocked = false) {
  const root = { dataset: {} as Record<string, string> }
  const media = { matches: dark, addEventListener() {} }
  const win = { matchMedia: () => media, get localStorage() {
    if (blocked) throw new Error('blocked')
    return { getItem: (key: string) => stored[key] ?? null }
  } }
  vm.runInNewContext(script, { window: win, document: { documentElement: root } })
  return root.dataset
}

test('login honors every console preset and installed font option', () => {
  for (const preset of themePresetOptions) for (const font of themeFontOptions) {
    const result = apply({ pivotflow_appearance: JSON.stringify({ preset, font: font.value, preference: 'dark', motion: 'reduced' }) })
    assert.equal(result.themePreset, preset)
    assert.equal(result.themeFont, font.value)
    assert.equal(result.theme, 'dark')
    assert.equal(result.motion, 'reduced')
  }
})

test('login preference precedence matches console keys', () => {
  assert.equal(apply({ pivotflow_theme: 'light', pivotflow_appearance: '{"preference":"dark"}' }, true).theme, 'light')
  assert.equal(apply({ fusion_theme: 'dark' }).theme, 'dark')
  assert.equal(apply({}, true).theme, 'dark')
})

test('unavailable, malformed and untrusted preferences retain safe defaults', () => {
  assert.equal(apply({}, true, true).theme, 'dark')
  for (const value of ['null', 'invalid', '{"font":"url(https://invalid)","preset":"unknown","customCss":"body{display:none}"}']) {
    const result = apply({ pivotflow_appearance: value })
    assert.equal(result.themeFont, 'system')
    assert.equal(result.themePreset, 'jade')
  }
})
