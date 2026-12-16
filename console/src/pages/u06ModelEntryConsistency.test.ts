import assert from 'node:assert/strict'
import { test } from 'node:test'
import { readFileSync } from 'node:fs'
import { modelWorkspaceView, modelWorkspaceHref } from './modelNavigation.ts'

const routesPage = readFileSync(new URL('ModelRoutesPage.tsx', import.meta.url), 'utf8')
const testPage = readFileSync(new URL('ModelTestPage.tsx', import.meta.url), 'utf8')
const app = readFileSync(new URL('../App.tsx', import.meta.url), 'utf8')
const css = readFileSync(new URL('../modelRoutes.css', import.meta.url), 'utf8')
const catalogCss = readFileSync(new URL('modelCatalogPresentation.css', import.meta.url), 'utf8')

test('U06 unified model workspace retains old test and reference links without consuming the routing scope', () => {
  assert.equal(modelWorkspaceView('/model-test', '?channel=12&model=exact-name'), 'probe')
  assert.equal(modelWorkspaceView('/model-catalog', '?model=exact-name'), 'reference')
  assert.equal(modelWorkspaceHref('probe', '?model=exact-name&channel=12'), '/models?model=exact-name&channel=12&view=probe')
  assert.match(app, /path="\/routing" element=\{<ModelRoutesPage \/>\}/)
  for (const path of ['/models', '/model-catalog', '/model-test']) assert.ok(app.includes(`path="${path}" element={<ModelsWorkspace />}`), path)
  assert.match(app, /label: '模型列表', href: '\/models'/)
  const navigation = app.slice(app.indexOf('const navigation: NavGroup[]'), app.indexOf('\nfunction App()'))
  const labels = [...navigation.matchAll(/\{ label: '([^']+)', href:/g)].map((match) => match[1])
  assert.ok(labels.length > 0)
  assert.ok(labels.every((label) => [...label].length === 4), labels.join('、'))
  assert.doesNotMatch(app, /label: '模型事实'/)
  assert.match(testPage, /title="模型列表"/)
  assert.match(testPage, /<ModelWorkspaceTabs current=\{view\}/)
  assert.match(testPage, /可能消耗上游额度/)
  assert.doesNotMatch(testPage, /账号模型事实/)
  assert.match(routesPage, /title="模型路由"/)
})

test('U06 route diagnosis preserves exact model scope across channels', () => {
  assert.match(routesPage, /channelDiagnosisURL\(scope, String\(c\.channel_id\)\)/)
  assert.match(routesPage, /模型路由仍显示完整请求范围/)
  assert.match(routesPage, /requestHistoryLink\(scope\)/)
})

test('U06 model catalog keeps card and compact list views on one dataset', () => {
  assert.match(testPage, /const visible = useMemo\(\(\) => baseVisible\.filter/)
  assert.match(testPage, /layout === 'cards' \? <div className="model-card-grid">\{visible\.map/)
  assert.match(testPage, /: <div className="records-panel model-records">/)
  assert.match(testPage, /modelPricingSummary\(item\.model, pricingSources, sitePricing\)/)
})

test('U06 dense channel lists are bounded and card rows stay aligned', () => {
  assert.match(catalogCss, /model-card-channels[\s\S]*max-height|overflow-y: auto/)
  assert.match(css, /model-route-inventory-results[\s\S]*overflow-y: auto/)
})
