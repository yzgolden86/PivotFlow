import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const accountsSource = readFileSync(new URL('AccountsPageV2.tsx', import.meta.url), 'utf8')

function between(start: string, end: string): string {
  const from = accountsSource.indexOf(start)
  const to = accountsSource.indexOf(end, from + start.length)
  assert.ok(from >= 0 && to > from, `找不到源码区间：${start}`)
  return accountsSource.slice(from, to)
}

test('同步路由后的清单刷新不把被后继刷新取消的请求显示为失败', () => {
  const task = between('  const task = async', '  const remove = async')
  assert.match(task, /getSiteInventory\(undefined, \{ force: true \}\)/)
  assert.match(task, /if \(!isAbortError\(reason\)\) setError\(siteErrorMessage\(reason\)\)/)

  const load = between('  const load = useCallback', '  const siteMap = useMemo')
  assert.match(load, /if \(current\(\) && !isAbortError\(reason\)\)/)
})
