import assert from 'node:assert/strict'
import { test } from 'node:test'
import { readFileSync } from 'node:fs'

const app = readFileSync(new URL('../App.tsx', import.meta.url), 'utf8')
const helpTip = readFileSync(new URL('../components/HelpTip.tsx', import.meta.url), 'utf8')
const focusLayers = readFileSync(new URL('../components/focusLayers.ts', import.meta.url), 'utf8')
const taskNotice = readFileSync(new URL('SiteTaskProgress.tsx', import.meta.url), 'utf8')
const navigationSmoke = readFileSync(new URL('../../../scripts/console_ui_polish_stage2_smoke.py', import.meta.url), 'utf8')
const layoutSmoke = readFileSync(new URL('../../../scripts/console_layout_smoke.py', import.meta.url), 'utf8')

test('U10 desktop and short-screen navigation stays reachable with active semantics', () => {
  assert.match(app, /aria-current=\{active \? 'page' : undefined\}/)
  assert.match(navigationSmoke, /expanded\/collapsed desktop navigation fits without scrolling/)
  assert.match(navigationSmoke, /Short\/mobile\/zoom navigation preserves a usable overflow fallback/)
  assert.match(navigationSmoke, /keyboard navigation/)
  assert.match(navigationSmoke, /navigation-fit-short-screen/)
})

test('U10 help tips are keyboard readable and dismiss without stealing focus', () => {
  assert.match(helpTip, /aria-expanded=\{open\}/)
  assert.match(helpTip, /aria-describedby=\{open \? id : undefined\}/)
  assert.match(helpTip, /role="tooltip"/)
  assert.match(helpTip, /onFocus/)
  assert.match(focusLayers, /passive/)
  assert.match(focusLayers, /event\.key === 'Escape'/)
})

test('U10 notifications use nearby task results and bounded lifetime', () => {
  assert.match(taskNotice, /Absolute deadlines belong to the result/)
  assert.match(taskNotice, /seven-second notification window/)
  assert.match(taskNotice, /role=\{tone === 'error' \? 'alert' : 'status'\}/)
  assert.match(taskNotice, /aria-live=\{tone === 'error' \? 'assertive' : 'polite'\}/)
  assert.match(taskNotice, /关闭提示/)
  assert.match(layoutSmoke, /no visible historical maintenance panel/)
})

test('U10 focused task panel cannot be resurrected by old completion notices', () => {
  assert.match(taskNotice, /acknowledgeResults\(expired\)/)
  assert.match(taskNotice, /acknowledgeResults\(failed\)/)
  assert.match(taskNotice, /acknowledgeError\(\)/)
  assert.match(layoutSmoke, /A fresh runtime snapshot does not restore a focused old notice/)
  assert.match(layoutSmoke, /Old failure notices do not cross pages/)
})

test('U10 unresolved tasks use one clear recheck action and can be collapsed without unlocking', () => {
  assert.doesNotMatch(taskNotice, /重新读取活动任务|重新观察原任务/)
  assert.match(taskNotice, /重新检查结果/)
  assert.match(taskNotice, /待确认操作/)
  assert.match(taskNotice, /setDismissed\(null\)/)
  assert.match(taskNotice, /siteTaskRunner\.resume/)
  assert.match(taskNotice, /discovery\.refresh\(\)/)
  assert.match(taskNotice, /待确认状态仍保留/)
})
