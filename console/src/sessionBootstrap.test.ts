import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import vm from 'node:vm'
import ts from 'typescript'

const require = createRequire(import.meta.url)

// Execute the actual entry point with inert React and a small DOM. No server or
// product-source assertions: requests, session changes and retry are observed.
async function boot(responses: Array<Response | Error>, initial?: Record<string, string>, blockedStorage = false) {
  const values = new Map(Object.entries(initial ?? {
    pivotflow_token: 'synthetic-session', pivotflow_token_expiry: String(Date.now() + 60000),
    pivotflow_web_role: 'admin',
  }))
  const nodes: Array<Record<string, any>> = []
  const root: Record<string, any> = {
    innerHTML: '', children: [], replaceChildren(...children: any[]) { this.children = children },
    append(...children: any[]) { this.children.push(...children) },
  }
  let redirected = false
  let rendered = 0
  let fetches = 0
  const document = {
    getElementById: () => root,
    createElement(tag: string) {
      const node: Record<string, any> = {
        tag, children: [], style: {}, disabled: false, textContent: '',
        append(...children: any[]) { this.children.push(...children) },
        setAttribute() {}, focus() {},
        addEventListener(name: string, callback: () => unknown) { this[name] = callback },
      }
      nodes.push(node)
      return node
    },
  }
  const storage = { getItem: (key: string) => { if (blockedStorage) throw new Error('blocked'); return values.get(key) ?? null }, setItem: (key: string, value: string) => values.set(key, value), removeItem: (key: string) => values.delete(key) }
  const context = vm.createContext({
    console, setTimeout, clearTimeout, URLSearchParams, AbortController, DOMException,
    window: { location: { pathname: '/web/console/', search: '', hash: '#/sites', replace() { redirected = true } }, localStorage: storage, setTimeout, clearTimeout },
    localStorage: storage, document,
    fetch: async () => { const response = responses[fetches++]; if (response instanceof Error) throw response; return response },
  })
  const load = (name: string): any => {
    if (name.endsWith('.css')) return {}
    if (name === './theme') return { applyTheme() {}, readThemePreference: () => 'light' }
    if (name === 'react-dom/client') return { default: { createRoot: () => ({ render() { rendered++ } }) } }
    if (name === 'react') return { default: { StrictMode: 'strict-mode' } }
    if (name === './App' || name === 'react-router-dom') return {}
    if (name === 'react/jsx-runtime') return { jsx: () => ({}), jsxs: () => ({}) }
    if (name.startsWith('./sessionBootstrap')) return evaluate(new URL('./sessionBootstrap.ts', import.meta.url))
    return require(name)
  }
  const evaluate = (file: URL) => {
    const source = ts.transpileModule(readFileSync(file, 'utf8'), { compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX, target: ts.ScriptTarget.ES2022 } }).outputText
    const module = { exports: {} }
    vm.runInContext(`(function(require,module,exports){${source}\n})`, context)(load, module, module.exports)
    return module.exports
  }
  evaluate(new URL('./main.tsx', import.meta.url))
  const settle = async () => { for (let i = 0; i < 8; i++) await new Promise(resolve => setTimeout(resolve, 0)) }
  await settle()
  return { values, nodes, root, settle, get redirected() { return redirected }, get rendered() { return rendered }, get fetches() { return fetches } }
}

for (const [name, response] of [
  ['502', () => new Response('<html>temporary</html>', { status: 502 })],
  ['bad JSON', () => new Response('invalid JSON')],
  ['network', () => new Error('offline')],
] as const) {
  test(`bootstrap preserves session on ${name} and user retry recovers`, async () => {
    const app = await boot([response(), Response.json({ success: true, data: { role: 'admin' } })])
    assert.equal(app.redirected, false)
    assert.equal(app.values.get('pivotflow_token'), 'synthetic-session')
    assert.equal(app.rendered, 0)
    const retry = app.nodes.find(node => node.tag === 'button')
    assert.ok(retry, 'a recoverable retry action is rendered')
    await retry.click()
    await app.settle()
    assert.equal(app.fetches, 2)
    assert.equal(app.rendered, 1)
  })
}

for (const status of [401, 403]) {
  test(`bootstrap clears session only on explicit ${status}`, async () => {
    const app = await boot([new Response('invalid', { status })])
    assert.equal(app.redirected, true)
    assert.equal(app.values.has('pivotflow_token'), false)
    assert.equal(app.rendered, 0)
  })
}

test('bootstrap rejects a validated non-admin identity', async () => {
  const app = await boot([Response.json({ success: true, data: { role: 'api_token' } })])
  assert.equal(app.redirected, true)
  assert.equal(app.values.has('pivotflow_token'), false)
})

test('bootstrap keeps session on incomplete successful response', async () => {
  const app = await boot([Response.json({ success: true, data: {} })])
  assert.equal(app.redirected, false)
  assert.equal(app.values.get('pivotflow_token'), 'synthetic-session')
  assert.equal(app.rendered, 0)
})

test('validated administrator renders the console once', async () => {
  const app = await boot([Response.json({ success: true, data: { role: 'admin' } })])
  assert.equal(app.redirected, false)
  assert.equal(app.rendered, 1)
  assert.equal(app.fetches, 1)
})

test('blocked storage offers recovery without issuing a session request or clearing token', async () => {
  const app = await boot([], undefined, true)
  assert.equal(app.redirected, false)
  assert.equal(app.fetches, 0)
  assert.equal(app.values.get('pivotflow_token'), 'synthetic-session')
  assert.ok(app.nodes.find(node => node.tag === 'button'))
})

test('expired local session redirects without issuing an authenticated request', async () => {
  const app = await boot([], { pivotflow_token: 'synthetic-session', pivotflow_token_expiry: '1' })
  assert.equal(app.redirected, true)
  assert.equal(app.fetches, 0)
  assert.equal(app.values.has('pivotflow_token'), false)
})
