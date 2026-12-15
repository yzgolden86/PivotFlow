import assert from 'node:assert/strict'
import { test } from 'node:test'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import vm from 'node:vm'
import ts from 'typescript'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import type { ModelCatalogFact } from '../types.ts'
import * as presentation from './modelCatalogPresentation.ts'
import * as routePresentation from './modelRoutes.ts'

const require = createRequire(import.meta.url)

function card(fact: ModelCatalogFact): string {
  const source = readFileSync(new URL('ModelCatalogPage.tsx', import.meta.url), 'utf8')
  const compiled = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX, target: ts.ScriptTarget.ES2022 } }).outputText
  const module = { exports: {} as Record<string, any> }
  const load = (name: string): any => {
    if (!name.startsWith('.')) return require(name)
    if (name === './modelCatalogPresentation') return presentation
    if (name === './modelRoutes') return routePresentation
    return {}
  }
  vm.runInNewContext(`(function(require,module,exports){${compiled}\n})`, { console })(load, module, module.exports)
  return renderToStaticMarkup(createElement(module.exports.ModelCatalogCard, { fact, scope: { model: 'other', clientProtocol: 'codex', tokenId: '7' } }))
}

function fact(): ModelCatalogFact {
  return {
    model: 'catalog-model-mini', canonical_model: 'catalog-model', aliases: ['vendor/mini'], alias_count: 1,
    sources: [{ source: 'channel_configuration' }], enabled_channels: 0, configured_channels: 1,
    provider: { status: 'unknown', value: '' },
    capabilities: {
      input_modalities: { status: 'unknown', value: null }, output_modalities: { status: 'unknown', value: null },
      context_tokens: { status: 'unknown', value: 0 }, max_output_tokens: { status: 'unknown', value: 0 },
      tools: { status: 'unknown', value: false }, structured_output: { status: 'unsupported', value: false },
      reasoning: { status: 'unknown', value: false }, translation_thinking: { status: 'known', value: true, evidence: [{ source: 'cliproxy_static', detail: 'frozen-snapshot' }] },
    },
    pricing: { status: 'unknown', kind: 'unknown', input_price: null, output_price: null, cache_read_price: null, cache_write_price: null, per_call_price: null, tiers: null },
  }
}

test('L03 rendered facts retain exact variant identity and distinguish conversion from model support', () => {
  const html = card(fact())
  for (const text of ['catalog-model-mini', 'catalog-model', '未知', '明确不支持', '转换器思考参数', '静态协议转换目录', '0 / 1', 'USD / 百万 token']) assert.ok(html.includes(text), text)
  assert.ok(!html.includes('USD 0'))
  assert.ok(!html.includes('免费'))
  assert.ok(html.includes('#/routing?client_protocol=codex&amp;model=catalog-model-mini&amp;token_id=7'))
  assert.ok(html.includes('#/model-catalog?client_protocol=codex&amp;model=catalog-model-mini&amp;token_id=7'))
})

test('L03 rendered old prices preserve original values and missing cache amounts', () => {
  const data = fact()
  data.pricing = { ...data.pricing, status: 'stale', stale: true, kind: 'token', currency: 'USD', input_price: 0, output_price: 0.0000001, observed_at: '2026-10-01T00:00:00Z' }
  const html = card(data)
  for (const text of ['USD 0（旧值）', 'USD 1e-7（旧值）', '缓存读取', '缓存写入', '按次价格', '未知']) assert.ok(html.includes(text), text)
  assert.ok(!html.includes('NaN'))
  assert.ok(!html.includes('Invalid Date'))
})
