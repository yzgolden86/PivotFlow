import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const refinement = readFileSync(new URL('resourceListRefinement.css', import.meta.url), 'utf8')
const styles = readFileSync(new URL('../styles.css', import.meta.url), 'utf8')
const sites = readFileSync(new URL('SitesPage.tsx', import.meta.url), 'utf8')
const accounts = readFileSync(new URL('AccountsPageV2.tsx', import.meta.url), 'utf8')
const channels = readFileSync(new URL('ChannelsPage.tsx', import.meta.url), 'utf8')
const tokens = readFileSync(new URL('TokensPage.tsx', import.meta.url), 'utf8')
const checkins = readFileSync(new URL('CheckinsPage.tsx', import.meta.url), 'utf8')
const checkinLayout = readFileSync(new URL('maintenanceCheckins.css', import.meta.url), 'utf8')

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
  assert.match(refinement, /\.sites-resource-page \.site-primary-actions\s*\{[^}]*grid-template-columns: repeat\(7, 32px\)/)
  assert.match(styles, /\.row-actions\s*\{[^}]*justify-content: flex-end;[^}]*gap: 4px/)
})

test('U02 native select menus style the picker, option hover and selected states when supported', () => {
  const sharedSelectStyles = styles.slice(styles.indexOf('/* Native selects'))
  assert.match(styles, /@supports \(appearance: base-select\)/)
  assert.match(sharedSelectStyles, /border-radius: 10px/)
  assert.match(sharedSelectStyles, /background-image: url\(\"data:image\/svg\+xml/)
  assert.match(styles, /\.filter-bar select \{\s*min-width: 112px;/)
  assert.match(sharedSelectStyles, /#root \.filter-bar select \{ padding-right: 24px; \}/)
  assert.doesNotMatch(sharedSelectStyles, /linear-gradient\(90deg, transparent calc\(100% - (?:33|34)px\)/)
  assert.match(sharedSelectStyles, /appearance: base-select;[\s\S]*background-image: none;/)
  assert.match(styles, /::picker\(select\)[\s\S]*border-radius: 10px[\s\S]*box-shadow/)
  assert.match(styles, /select:not\(\[multiple\]\) option:hover[\s\S]*background: var\(--surface-muted\)/)
  assert.match(styles, /select:not\(\[multiple\]\) option:checked[\s\S]*background: var\(--green-soft\)/)
})

test('U02 site actions stay visible and low-use copy actions are removed', () => {
  assert.match(sites, /site-primary-actions[\s\S]*辅助签到[\s\S]*探测站点[\s\S]*resource-power-button[\s\S]*编辑站点[\s\S]*添加账号[\s\S]*查看详情[\s\S]*删除站点/)
  assert.ok(sites.includes('{checkinURL ? <a className="icon-button icon-button--surface"'))
  assert.ok(sites.includes(': <span className="site-checkin-action-empty" aria-hidden="true" />'))
  assert.doesNotMatch(sites, /未配置辅助签到地址/)
  assert.doesNotMatch(sites, /site-more-toggle|site-action-popover|copySite|复制地址/)
  assert.match(refinement, /grid-template-columns: repeat\(7, 32px\)/)
  assert.match(refinement, /site-checkin-action-empty[^}]*width: 32px; height: 32px/)
  assert.doesNotMatch(accounts, /account-action--copy|copyAccount|复制账号信息/)
  assert.match(accounts, /account-action--credential[\s\S]*account-action--edit[\s\S]*account-action--danger/)
  assert.match(channels, /恢复 [\s\S]*自动同步[\s\S]*resource-details-trigger[\s\S]*模型测试[\s\S]*渠道诊断[\s\S]*resource-power-button[\s\S]*复用 API Key[\s\S]*编辑[\s\S]*删除/)
  assert.match(tokens, /resource-details-trigger[\s\S]*配置客户端[\s\S]*resource-power-button[\s\S]*编辑[\s\S]*删除/)
  assert.match(checkins, /checkin-unsupported[\s\S]*checkin-action-primary[\s\S]*checkin-blocker-recovery/)
})

test('U02 channel copies have isolated feedback and reload the scope that contains the clone', () => {
  assert.match(channels, /const \[copyBusyId, setCopyBusyId\]/)
  assert.match(channels, /copyBusy=\{copyBusyId !== null\} copying=\{copyBusyId === channel\.id\}/)
  assert.match(channels, /source !== 'manual' \|\| status === 'cooldown' \|\| page !== 1/)
  assert.match(channels, /setSource\('manual'\)/)
  assert.match(channels, /await reloadAfterWrite\(false\)/)
  assert.match(channels, /channel\.auth_type === 'api_key' && <button[\s\S]*新建渠道副本（复用 API Key）/)
  assert.match(channels, /disabled: item\.disabled/)
})

test('U02 power buttons expose pressed state and disabled feedback', () => {
  assert.match(refinement, /resource-power-button\[aria-pressed="true"\]/)
  assert.match(refinement, /resource-power-button:focus-visible/)
  assert.match(styles, /\.icon-button:disabled|\.resource-power-button:disabled/)
})

test('U02 touch rows keep action targets at least 38px', () => {
  assert.match(refinement, /@media \(max-width: 620px\)/)
  assert.match(refinement, /grid-template-columns: repeat\(7, 38px\)/)
  assert.match(refinement, /height: 38px; min-height: 38px/)
  assert.match(refinement, /site-row > \:is\(\.site-account-summary, \.site-probe\) \{ min-height: 0; align-items: center; \}/)
})

test('U02 check-in views reflow into labeled cards without fixed desktop widths', () => {
  assert.doesNotMatch(checkinLayout, /min-width:\s*(1110|1220)px/)
  assert.match(checkinLayout, /@media \(max-width: 1200px\)/)
  assert.match(checkinLayout, /data-label/)
  assert.match(checkins, /data-label="账号与站点"/)
})

test('U02 source keeps account quantity summary on site rows', () => {
  assert.match(sites, /site-account-summary[^>]*title=\{`\$\{healthyCount\} 个正常账号 \/ 共 \$\{accounts\.length\} 个账号`\}/)
  assert.match(sites, /<strong>\{healthyCount\}\/\{accounts\.length\}<\/strong>/)
})
