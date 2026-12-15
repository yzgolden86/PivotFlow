import assert from 'node:assert/strict'
import { test } from 'node:test'
import type { ChannelRouteDiagnostic, ModelRoutePolicyView } from '../types.ts'
import {
  buildModelRoutePolicyRequest,
  parseModelRoutePolicyConflict,
  parseModelRoutePolicyView,
  policyDraftFromView,
  policyModeLabel,
  policyPresetLabel,
  policyShareLabel,
  policyStatusLabel,
  policyWeightSourceLabel,
} from './modelRoutePolicyPresentation.ts'

const revision = 'a'.repeat(64)

function view(): ModelRoutePolicyView {
  return {
    version: 1,
    model: 'gpt-policy',
    canonical_model: 'gpt-policy',
    revision,
    policy: {
      model: 'gpt-policy', mode: 'shadow', preset: 'manual', min_samples: 20, hysteresis_percent: 10,
      weights: [{ channel_id: 2, multiplier: 5 }, { channel_id: 9, multiplier: 12 }],
    },
    defaults: { model: '', mode: 'shadow', preset: 'balanced', min_samples: 20, hysteresis_percent: 10, weights: [] },
  }
}

function channel(id: number, candidate = true): ChannelRouteDiagnostic {
  return {
    channel_id: id, channel_name: `channel-${id}`, enabled: true, base_priority: 10, effective_priority: 10,
    success_rate: 1, health_sample_count: 0, exact_model_match: true, fuzzy_model_match: false,
    model_eligible_key_count: 1, active_key_count: 1, enabled_key_count: 1, routing_weight: 1,
    attemptable: true, attempt_status: 'ready', credential_kind: 'api_key', failure_penalty: 0, ttfb_penalty: 0,
    ttfb_sample_count: 0, average_ttfb_seconds: 0, url_count: 1, compatible_url_count: 1, urls: [],
    possible_upstream_models: [], possible_upstream_model_count: 0,
    cost: { channel_multiplier: 1, key_multiplier_min: null, key_multiplier_max: null, key_multiplier_count: 0, daily_used_usd: null, daily_limit_usd: 0, site_binding_known: false, site_bound: false, price_status: 'unknown' },
    available_time_start: '', available_time_end: '', actual_known: false, rpm_limit: 0, current_rpm: 0,
    max_concurrency: 0, active_concurrency: 0, candidate, candidate_position: candidate ? 1 : undefined,
    higher_priority_count: 0, same_priority_count: 2, estimated_traffic_share: 0.5, actual_requests: 0, actual_share: 0, reasons: [],
  }
}

test('L05 policy view parser accepts documented contract and rejects ambiguous weights', () => {
  const parsed = parseModelRoutePolicyView({
    version: 1,
    model: 'gpt-policy',
    canonical_model: 'gpt-policy',
    revision,
    policy: {
      model: 'gpt-policy', mode: 'enabled', preset: 'manual', min_samples: 20, hysteresis_percent: 0,
      weights: [{ channel_id: 9, multiplier: 20 }, { channel_id: 2, multiplier: 1 }],
    },
    defaults: { model: '', mode: 'shadow', preset: 'balanced', min_samples: 20, hysteresis_percent: 10 },
  }, 'gpt-policy')
  assert.equal(parsed.policy?.mode, 'enabled')
  assert.deepEqual(parsed.policy?.weights?.map((item) => item.channel_id), [2, 9])
  assert.throws(() => parseModelRoutePolicyView({ ...parsed, revision: 'short' }, 'gpt-policy'), /不完整/)
  assert.throws(() => parseModelRoutePolicyView({
    ...parsed,
    policy: { ...parsed.policy!, weights: [{ channel_id: 2, multiplier: 1 }, { channel_id: 2, multiplier: 2 }] },
  }, 'gpt-policy'), /无效字段/)
  assert.throws(() => parseModelRoutePolicyView({
    ...parsed,
    policy: { ...parsed.policy!, weights: [{ channel_id: 2, multiplier: 21 }] },
  }, 'gpt-policy'), /无效字段/)
})

test('L05 policy draft preserves hidden weights and only edits visible candidates', () => {
  const snapshot = view()
  const draft = policyDraftFromView(snapshot, [channel(2), channel(3), channel(4, false)])
  assert.deepEqual(draft.weights, { '2': '5', '3': '1' })
  assert.equal(draft.mode, 'shadow')
  draft.weights['3'] = '7'
  const request = buildModelRoutePolicyRequest(snapshot, draft, [2, 3])
  assert.equal(request.model, 'gpt-policy')
  assert.equal(request.expected_revision, revision)
  assert.deepEqual(request.weights, [
    { channel_id: 2, multiplier: 5 },
    { channel_id: 3, multiplier: 7 },
    { channel_id: 9, multiplier: 12 },
  ])
})

test('manual edits from earlier pages survive saving on a later page', () => {
  const snapshot = view()
  const draft = policyDraftFromView(snapshot, [channel(2)])
  draft.weights['2'] = '20'
  draft.weights['3'] = '7'
  const request = buildModelRoutePolicyRequest(snapshot, draft, [3])
  assert.deepEqual(request.weights, [
    { channel_id: 2, multiplier: 20 }, { channel_id: 3, multiplier: 7 }, { channel_id: 9, multiplier: 12 },
  ])
})

test('L05 policy request validation rejects out-of-range sample, hysteresis and multiplier values', () => {
  const snapshot = view()
  const draft = policyDraftFromView(snapshot, [channel(2)])
  assert.throws(() => buildModelRoutePolicyRequest(snapshot, { ...draft, minSamples: '0' }, [2]), /样本门槛/)
  assert.throws(() => buildModelRoutePolicyRequest(snapshot, { ...draft, hysteresisPercent: '90.1' }, [2]), /迟滞阈值/)
  assert.throws(() => buildModelRoutePolicyRequest(snapshot, { ...draft, weights: { '2': '21' } }, [2]), /1–20/)
  assert.deepEqual(parseModelRoutePolicyConflict({ current_revision: revision }), { current_revision: revision })
  assert.equal(parseModelRoutePolicyConflict({ current_revision: 'stale' }), null)
})

test('L05 policy labels keep shadow, enablement, cold start and unknown price explicit', () => {
  assert.equal(policyModeLabel('shadow'), '影子对照')
  assert.equal(policyModeLabel('enabled'), '已启用')
  assert.equal(policyPresetLabel('cost'), '已知成本优先')
  assert.equal(policyStatusLabel('cooldown_fallback'), '全冷却兜底')
  assert.equal(policyStatusLabel('within_hysteresis'), '迟滞内保持高权重')
  assert.equal(policyShareLabel(2 / 3), '66.7%')
  assert.match(policyWeightSourceLabel({ status: 'cold_start', hysteresis_applied: false, health_sample_count: 0, ttfb_sample_count: 0 }), /无样本/)
  assert.match(policyWeightSourceLabel({ status: 'unknown_cost', hysteresis_applied: false, health_sample_count: 0, ttfb_sample_count: 0 }), /不参与最低价/)
  assert.match(policyWeightSourceLabel({ status: 'reliability', hysteresis_applied: true, health_sample_count: 20, ttfb_sample_count: 0 }), /迟滞/)
})
