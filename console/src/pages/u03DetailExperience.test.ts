import assert from 'node:assert/strict'
import { test } from 'node:test'
import { readFileSync } from 'node:fs'

const requestView = readFileSync(new URL('RequestHistoryView.tsx', import.meta.url), 'utf8')
const requestHistory = readFileSync(new URL('requestHistory.ts', import.meta.url), 'utf8')
const detailCSS = readFileSync(new URL('resourceDetailsPresentation.css', import.meta.url), 'utf8')
const details = readFileSync(new URL('ResourceDetails.tsx', import.meta.url), 'utf8')

test('U03 request detail uses an object-first heading with a copyable long ID', () => {
  assert.match(requestView, /<Modal title="完整请求" id=\{requestId\} close=\{close\} wide>/)
  assert.match(requestHistory, /diagnostic\.attempts = trace\.attempts\.map\(diagnosticAttempt\)/)
})

test('U03 request diagnostic excludes credentials and raw upstream bodies', () => {
  assert.match(requestHistory, /function diagnosticAttempt/)
  const block = requestHistory.slice(requestHistory.indexOf('function diagnosticAttempt'))
  assert.doesNotMatch(block.slice(0, 1200), /authorization|api[_-]?key|cookie|password|secret|body|response_text/)
  assert.match(requestView, /JSON\.stringify\(buildRequestDiagnostic\(trace\), null, 2\)/)
})

test('U03 layered detail layout keeps long evidence scrollable and bounded', () => {
  assert.match(detailCSS, /\.resource-detail-list \{[^}]*max-height: 16rem;[^}]*overflow: auto;/)
  assert.match(details, /<table className="resource-details-table"/)
  assert.match(detailCSS, /@media \(max-width: 440px\)[\s\S]*\.resource-details-table,[\s\S]*display: block;/)
})
