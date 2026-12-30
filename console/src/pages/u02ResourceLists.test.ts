import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const refinement = readFileSync(new URL('resourceListRefinement.css', import.meta.url), 'utf8')
const styles = readFileSync(new URL('../styles.css', import.meta.url), 'utf8')
const sites = readFileSync(new URL('SitesPage.tsx', import.meta.url), 'utf8')
const channels = readFileSync(new URL('ChannelsPage.tsx', import.meta.url), 'utf8')
const tokens = readFileSync(new URL('TokensPage.tsx', import.meta.url), 'utf8')
const checkins = readFileSync(new URL('CheckinsPage.tsx', import.meta.url), 'utf8')

const actionOrder = (source: string, start: string): string[] => {
  const at = source.indexOf(start)
  assert.ok(at >= 0, `找不到操作区 ${start}`)
  const section = source.slice(at, at + 2200)
  return [...section.matchAll(/aria-label=\{`?[^}]*`?\}|aria-label="([^"]+)"/g)]
    .map((match) => match[0])
}

test('U02 shared resource rows keep identity and action tracks bounded', () => {
  assert.match(refinement, /\.sites-resource-page \.site-row\s*\{/)
  assert.match(refinement, /grid-template-columns: minmax\(0, 1fr\) minmax\(0, 1\.25fr\) minmax\(0, \.6fr\) minmax\(0, \.75fr\) max-content/)
  assert.match(refinement, /\.sites-resource-page \.site-primary-actions\s*\{[^}]*grid-template-columns: repeat\(5, 32px\)/)
  assert.match(styles, /\.row-actions\s*\{[^}]*justify-content: flex-end;[^}]*gap: 4px/)
})

test('U02 stable action order puts details before primary actions and destructive last', () => {
  assert.match(sites, /resource-details-trigger[\s\S]*探测[\s\S]*resource-power-button[\s\S]*添加账号[\s\S]*展开 [\s\S]*更多操作[\s\S]*复制地址[\s\S]*编辑站点[\s\S]*删除站点/)
  assert.match(sites, /className="site-secondary-actions"[^>]*role="group"[^>]*aria-label=/)
  assert.match(channels, /恢复 [\s\S]*自动同步[\s\S]*resource-details-trigger[\s\S]*模型测试[\s\S]*渠道诊断[\s\S]*resource-power-button[\s\S]*复制渠道[\s\S]*编辑[\s\S]*删除/)
  assert.match(tokens, /resource-details-trigger[\s\S]*配置客户端[\s\S]*resource-power-button[\s\S]*编辑[\s\S]*删除/)
  assert.match(checkins, /checkin-unsupported[\s\S]*checkin-action-primary[\s\S]*checkin-blocker-recovery/)
})

test('U02 power buttons expose pressed state and disabled feedback', () => {
  assert.match(refinement, /resource-power-button\[aria-pressed="true"\]/)
  assert.match(refinement, /resource-power-button:focus-visible/)
  assert.match(styles, /\.icon-button:disabled|\.resource-power-button:disabled/)
})

test('U02 touch rows keep action targets at least 38px', () => {
  assert.match(refinement, /@media \(max-width: 620px\)/)
  assert.match(refinement, /grid-template-columns: repeat\(5, 38px\)/)
  assert.match(refinement, /height: 38px; min-height: 38px/)
  assert.match(refinement, /site-row > \:is\(\.site-account-summary, \.site-probe\) \{ min-height: 0; align-items: center; \}/)
})

test('U02 source keeps account quantity summary on site rows', () => {
  assert.match(sites, /site-account-summary[^>]*title=\{`\$\{healthyCount\} 个正常账号 \/ 共 \$\{accounts\.length\} 个账号`\}/)
  assert.match(sites, /<strong>\{healthyCount\}\/\{accounts\.length\}<\/strong>/)
})
