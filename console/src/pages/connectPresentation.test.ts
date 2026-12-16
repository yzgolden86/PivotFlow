import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

const connectPage = readFileSync(new URL('./ConnectPage.tsx', import.meta.url), 'utf8')
const connectCss = readFileSync(new URL('../connectPresentation.css', import.meta.url), 'utf8')
const globalCss = readFileSync(new URL('../styles.css', import.meta.url), 'utf8')

test('connection setup places each client and protocol on one full-width row', () => {
  assert.match(globalCss, /\.connect-client-options\s*\{[^}]*grid-template-columns:\s*repeat\(2,\s*minmax\(0,\s*1fr\)\)/)
  assert.match(globalCss, /\.connect-client\s*\{[^}]*min-width:\s*0/)
})

test('connect page omits the redundant configuration guide and header refresh action', () => {
  assert.doesNotMatch(connectPage, /ConnectConfigurationGuide|刷新接入状态|connect-guide/)
  assert.doesNotMatch(connectCss, /\.connect-guide/)
  assert.doesNotMatch(globalCss, /\.connect-guide/)
})

test('connect layout remains a two-column workspace until the responsive breakpoint', () => {
  assert.match(connectCss, /\.connect-page \.connect-workspace\s*\{[^}]*grid-template-columns:\s*minmax\(340px,\s*\.9fr\)\s+minmax\(0,\s*1\.3fr\)/)
  assert.match(connectCss, /@media \(max-width:\s*1100px\)\s*\{[^}]*\.connect-page \.connect-workspace\s*\{[^}]*grid-template-columns:\s*minmax\(0,\s*1fr\)/)
})
