import assert from 'node:assert/strict'
import { test } from 'node:test'
import { readFileSync } from 'node:fs'

const docsReadme = readFileSync(new URL('../../../docs/README.md', import.meta.url), 'utf8')
const gettingStarted = readFileSync(new URL('../../../docs/getting-started.md', import.meta.url), 'utf8')
const clientConnection = readFileSync(new URL('../../../docs/client-connection.md', import.meta.url), 'utf8')
const troubleshooting = readFileSync(new URL('../../../docs/troubleshooting.md', import.meta.url), 'utf8')
const readme = readFileSync(new URL('../../../README.md', import.meta.url), 'utf8')
const readmeZh = readFileSync(new URL('../../../README.zh-CN.md', import.meta.url), 'utf8')
const wwwIndex = readFileSync(new URL('../../../www/index.html', import.meta.url), 'utf8')
const screenshotScript = readFileSync(new URL('../../../scripts/docs_screenshots.py', import.meta.url), 'utf8')

test('U11 documentation screenshots carry a current-version traceable source', () => {
  assert.doesNotMatch(docsReadme, /v0\.2\.0/)
  assert.match(docsReadme, /2026-12-11/)
  assert.match(docsReadme, /scripts\/docs_screenshots\.py/)
  assert.match(screenshotScript, /dashboard\.png/)
  assert.match(screenshotScript, /routing\.png/)
})

test('U11 quick start leads with first gateway request and Connect verification', () => {
  assert.match(gettingStarted, /进入“接入配置”/)
  assert.match(gettingStarted, /发送验证请求/)
  assert.match(gettingStarted, /查看实际路由记录/)
  assert.match(clientConnection, /接入配置/)
  assert.match(clientConnection, /真实代理验证/)
})

test('U11 docs separate manual account setup from browser import', () => {
  assert.match(gettingStarted, /添加测试站点与账号/)
  assert.match(docsReadme, /浏览器辅助与账号导入/)
  assert.match(docsReadme, /配置导入与渠道同步/)
  assert.match(readme, /Browser assistance and account import/)
  assert.match(readmeZh, /浏览器辅助与账号导入/)
})

test('U11 troubleshooting links credential repair, balance, request identity and recovery', () => {
  assert.match(troubleshooting, /凭证/)
  assert.match(troubleshooting, /余额/)
  assert.match(troubleshooting, /请求/)
  assert.match(docsReadme, /请求身份与尝试历史/)
  assert.match(docsReadme, /费用来源与数据语义/)
  assert.match(docsReadme, /备份与恢复/)
})

test('U11 public intro points to current docs without real data or stale first setup', () => {
  assert.match(wwwIndex, /docs\/getting-started\.md/)
  assert.match(wwwIndex, /接入配置/)
  assert.doesNotMatch(wwwIndex, /余额和真实消耗放在同一张图上/)
  assert.doesNotMatch(wwwIndex, /api\.example\.net/)
  assert.doesNotMatch(wwwIndex, /Bearer /)
})
