import assert from 'node:assert/strict'
import test from 'node:test'
import type { RequestCacheStats } from '../types.ts'
import { requestCacheSavings } from './requestCacheSavings.ts'

function stats(overrides: Partial<RequestCacheStats> = {}): RequestCacheStats {
  return {
    entries: 0,
    bytes: 0,
    expired_entries: 0,
    captures: 0,
    capture_bytes: 0,
    requests: 0,
    eligible: 0,
    lookups: 0,
    hits: 0,
    misses: 0,
    refreshes: 0,
    bypasses: 0,
    stored: 0,
    expired: 0,
    evicted: 0,
    rejected: 0,
    clears: 0,
    saved_latency_ms: 0,
    saved_cost_micro_usd: 0,
    savings_latency_hits: 0,
    savings_latency_unknown_hits: 0,
    savings_cost_hits: 0,
    savings_cost_unknown_hits: 0,
    invalidations: {
      manual_clear: 0, routing_changed: 0, keys_changed: 0, aliases_changed: 0, permissions_changed: 0,
    },
    reasons: {
      disabled: 0, not_opted_in: 0, client_bypass: 0, invalid_mode: 0, request_no_store: 0,
      request_no_cache: 0, request_query: 0, request_encoding: 0, streaming: 0,
      unsupported_endpoint: 0, nondeterministic: 0, tools_or_state: 0, unsupported_request: 0,
      no_identity: 0, route_unavailable: 0, channel_changed: 0, custom_rules: 0,
      protocol_transform: 0, empty: 0, expired: 0, client_refresh: 0, unsafe_response: 0,
      response_no_store: 0, response_too_large: 0, capture_budget: 0, invalidated: 0,
      upstream_error: 0, canceled: 0, write_failed: 0, reused: 0, stored: 0,
    },
    last_invalidation_reason: '',
    last_invalidation_at: 0,
    ...overrides,
  }
}

test('does not show a zero benefit before any cache request or hit', () => {
  const view = requestCacheSavings(stats())
  assert.equal(view.eligibility.value, '暂无请求')
  assert.equal(view.eligibility.known, false)
  assert.equal(view.latency.value, '暂无命中')
  assert.equal(view.cost.value, '暂无命中')
})

test('computes eligibility from observed admission decisions', () => {
  const view = requestCacheSavings(stats({ requests: 8, eligible: 3 }))
  assert.equal(view.eligibility.value, '37.5%')
  assert.equal(view.eligibility.detail, '3 / 8 个请求进入可复用范围。')
  assert.equal(view.eligibility.known, true)
})

test('shows unknown rather than zero when hits lack trustworthy cost or latency evidence', () => {
  const view = requestCacheSavings(stats({
    hits: 2,
    savings_latency_unknown_hits: 2,
    savings_cost_unknown_hits: 2,
  }))
  assert.equal(view.latency.value, '未知')
  assert.equal(view.cost.value, '无法计价')
  assert.doesNotMatch(view.latency.value, /0 ms/)
  assert.doesNotMatch(view.cost.value, /\$0\.000000/)
})

test('shows known zero cost without turning it into unknown', () => {
  const view = requestCacheSavings(stats({
    hits: 1,
    savings_cost_hits: 1,
    saved_cost_micro_usd: 0,
    savings_latency_hits: 1,
    saved_latency_ms: 25,
  }))
  assert.equal(view.cost.value, '$0.000000')
  assert.match(view.cost.detail, /零价或本地免费渠道/)
  assert.equal(view.cost.known, true)
  assert.equal(view.latency.value, '25 ms')
})

test('separates positive and unknown hits in the detail text', () => {
  const view = requestCacheSavings(stats({
    hits: 3,
    savings_latency_hits: 2,
    savings_latency_unknown_hits: 1,
    saved_latency_ms: 120,
    savings_cost_hits: 1,
    savings_cost_unknown_hits: 2,
    saved_cost_micro_usd: 350,
  }))
  assert.equal(view.latency.value, '120 ms')
  assert.match(view.latency.detail, /平均 60 ms/)
  assert.match(view.latency.detail, /另有 1 次/)
    assert.match(view.latency.detail, /至少 1 ms/)
  assert.equal(view.cost.value, '$0.000350')
    assert.match(view.cost.detail, /另有 2 次无法按微美元精度核对/)
})
