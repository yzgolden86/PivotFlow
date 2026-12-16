import assert from 'node:assert/strict'
import { test } from 'node:test'
import * as navigation from './modelNavigation.ts'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import vm from 'node:vm'
import ts from 'typescript'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router-dom'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'

test('model tabs preserve exact model context and make old catalog/test URLs select the correct view', () => {
  assert.equal(navigation.modelWorkspaceView('/model-catalog', '?model=gpt-4.1'), 'reference')
  assert.equal(navigation.modelWorkspaceView('/model-test', ''), 'probe')
  assert.equal(navigation.modelWorkspaceView('/models', '?account=2&model=gpt-4.1'), 'probe')
  assert.equal(navigation.modelWorkspaceView('/models', '?view=catalog&channel=2'), 'catalog')
  assert.equal(navigation.modelWorkspaceView('/models', '?view=reference'), 'reference')
  assert.equal(navigation.modelWorkspaceHref('reference', '?account=2&model=gpt-4.1&client_protocol=codex'), '/models?account=2&model=gpt-4.1&client_protocol=codex&view=reference')
})

test('model list name is consistent in the sidebar, search and model test page', () => {
  const root = fileURLToPath(new URL('..', import.meta.url))
  const app = readFileSync(join(root, 'App.tsx'), 'utf8')
  const search = readFileSync(join(root, 'components', 'GlobalSearch.tsx'), 'utf8')
  const page = readFileSync(join(root, 'pages', 'ModelTestPage.tsx'), 'utf8')
  assert.match(app, /label: '模型列表', href: '\/models'/)
  assert.match(search, /id: 'page-models', label: '模型列表'/)
  assert.match(page, /title="模型列表"/)
})

test('rendered model navigation exposes three scoped links and one current page for legacy catalog URLs', () => {
  const require = createRequire(import.meta.url)
  const compiled = ts.transpileModule(readFileSync(new URL('ModelWorkspaceTabs.tsx', import.meta.url), 'utf8'), {
    compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX, target: ts.ScriptTarget.ES2022 },
  }).outputText
  const module = { exports: {} as Record<string, any> }
  const load = (name: string): any => name === './modelNavigation' ? navigation : name.endsWith('.css') ? {} : require(name)
  vm.runInNewContext(`(function(require,module,exports){${compiled}\n})`, { console })(load, module, module.exports)
  const html = renderToStaticMarkup(createElement(MemoryRouter, { initialEntries: ['/model-catalog?model=gpt-4.1&token_id=7'] },
    createElement(module.exports.default, { current: 'reference' })))
  for (const label of ['可用模型', '连通测试', '模型资料']) assert.ok(html.includes(label), label)
  assert.equal((html.match(/aria-current="page"/g) || []).length, 1)
  for (const view of ['catalog', 'probe', 'reference']) assert.ok(html.includes(`/models?model=gpt-4.1&amp;token_id=7&amp;view=${view}`), view)
  assert.doesNotMatch(html, /鉴伪|模型事实/)
})
