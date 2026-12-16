import assert from 'node:assert/strict'
import { test } from 'node:test'
import { readFileSync } from 'node:fs'

const focusLayers = readFileSync(new URL('focusLayers.ts', import.meta.url), 'utf8')
const useFocusLayer = readFileSync(new URL('useFocusLayer.ts', import.meta.url), 'utf8')
const modal = readFileSync(new URL('../pages/siteShared.tsx', import.meta.url), 'utf8')

test('U03 focus layers preserve the requesting control as the default return target', () => {
  assert.match(useFocusLayer, /const wasOpen = useRef\(false\)/)
  assert.match(useFocusLayer, /if \(open && !wasOpen\.current\)/)
  assert.match(useFocusLayer, /const returnTo = useRef<HTMLElement \| null>\(null\)/)
  assert.match(useFocusLayer, /document\.activeElement instanceof HTMLElement \? document\.activeElement : null/)
  assert.match(useFocusLayer, /wasOpen\.current = open/)
  assert.match(useFocusLayer, /returnFocus: \(\) => latest\.current\.returnFocus\?\.\(\) \?\? returnTo\.current/)
  assert.match(focusLayers, /const target = options\.returnFocus\?\.\(\) \?\? layer\.opener/)
})

test('U03 modal titles are object-first and copyable long IDs never become the heading', () => {
  assert.match(modal, /function Modal\(\{ title, children, close, wide = false, id = '', eyebrow = '详情'(?:, closeDisabled = false)? \}/)
  assert.match(modal, /<h2 id=\{titleId\}>\{title\}<\/h2>/)
  assert.match(modal, /<code className="modal-title-id" title=\{id\}>\{id\}<\/code>/)
})

test('modal close button, backdrop, and Escape stay disabled during a guarded save', () => {
  assert.match(modal, /const dismiss = closeDisabled \? \(\) => \{\} : close/)
  assert.match(modal, /close: dismiss/)
  assert.match(modal, /if \(!closeDisabled && event\.target === event\.currentTarget\) close\(\)/)
  assert.match(modal, /onClick=\{close\} disabled=\{closeDisabled\}/)
})
