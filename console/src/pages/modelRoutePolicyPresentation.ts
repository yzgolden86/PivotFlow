import type {
  ChannelRouteDiagnostic,
  ModelRoutePolicyMode,
  ModelRoutePolicyPreset,
  ModelRoutePolicyRecord,
  ModelRoutePolicySaveRequest,
  ModelRoutePolicyView,
  ModelRoutePolicyWeight,
} from '../types'

export interface ModelRoutePolicyDraft {
  mode: ModelRoutePolicyMode
  preset: ModelRoutePolicyPreset
  minSamples: string
  hysteresisPercent: string
  weights: Record<string, string>
}

const modes: ModelRoutePolicyMode[] = ['shadow', 'enabled']
const presets: ModelRoutePolicyPreset[] = ['balanced', 'manual', 'reliability', 'latency', 'cost']

function record(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === 'object' && !Array.isArray(value)
}

function routeText(value: unknown, maximum = 512): value is string {
  return typeof value === 'string' && Array.from(value).length <= maximum && !/[\p{Cc}\p{Cs}]/u.test(value)
}

function policyRecord(value: unknown, requireModel: boolean): ModelRoutePolicyRecord | null {
  if (!record(value)) return null
  if (requireModel ? !routeText(value.model) || !value.model.trim() : value.model !== undefined && !routeText(value.model)) return null
  if (!modes.includes(value.mode as ModelRoutePolicyMode) || !presets.includes(value.preset as ModelRoutePolicyPreset)) return null
  if (!Number.isSafeInteger(value.min_samples) || Number(value.min_samples) < 1 || Number(value.min_samples) > 10000) return null
  if (typeof value.hysteresis_percent !== 'number' || !Number.isFinite(value.hysteresis_percent) || value.hysteresis_percent < 0 || value.hysteresis_percent > 90) return null
  const rawWeights = value.weights === undefined ? [] : value.weights
  if (!Array.isArray(rawWeights) || rawWeights.length > 512) return null
  const seen = new Set<number>()
  const weights: ModelRoutePolicyWeight[] = []
  for (const raw of rawWeights) {
    if (!record(raw) || !Number.isSafeInteger(raw.channel_id) || Number(raw.channel_id) <= 0 || !Number.isSafeInteger(raw.multiplier) || Number(raw.multiplier) < 1 || Number(raw.multiplier) > 20) return null
    const channelId = Number(raw.channel_id)
    if (seen.has(channelId)) return null
    seen.add(channelId)
    weights.push({ channel_id: channelId, multiplier: Number(raw.multiplier) })
  }
  weights.sort((left, right) => left.channel_id - right.channel_id)
  return {
    model: typeof value.model === 'string' ? value.model : '',
    mode: value.mode as ModelRoutePolicyMode,
    preset: value.preset as ModelRoutePolicyPreset,
    min_samples: Number(value.min_samples),
    hysteresis_percent: value.hysteresis_percent,
    weights,
  }
}

export function parseModelRoutePolicyView(value: unknown, requested: string): ModelRoutePolicyView {
  if (!record(value) || value.version !== 1 || !routeText(value.model) || !routeText(value.canonical_model) ||
    value.model.trim() !== requested || value.canonical_model.trim() !== value.canonical_model ||
    typeof value.revision !== 'string' || !/^[a-f0-9]{64}$/u.test(value.revision)) {
    throw new Error('组路由策略读取结果不完整，请更新后端后重试')
  }
  const defaults = policyRecord(value.defaults, false)
  const policy = value.policy === null ? null : policyRecord(value.policy, true)
  if (!defaults || (value.policy !== null && !policy)) throw new Error('组路由策略读取结果包含无效字段，请重新读取')
  return {
    version: 1,
    model: value.model,
    canonical_model: value.canonical_model,
    revision: value.revision,
    policy,
    defaults,
  }
}

export function parseModelRoutePolicyConflict(value: unknown): { current_revision: string } | null {
  if (!record(value) || typeof value.current_revision !== 'string' || !/^[a-f0-9]{64}$/u.test(value.current_revision)) return null
  return { current_revision: value.current_revision }
}

export function policyDraftFromView(view: ModelRoutePolicyView, channels: ChannelRouteDiagnostic[]): ModelRoutePolicyDraft {
  const policy = view.policy || view.defaults
  const weights = new Map((policy.weights || []).map((weight) => [weight.channel_id, weight.multiplier]))
  const visibleWeights: Record<string, string> = {}
  for (const channel of channels) {
    if (!channel.candidate) continue
    visibleWeights[String(channel.channel_id)] = String(weights.get(channel.channel_id) || 1)
  }
  return {
    mode: policy.mode,
    preset: policy.preset,
    minSamples: String(policy.min_samples),
    hysteresisPercent: String(policy.hysteresis_percent),
    weights: visibleWeights,
  }
}

export function buildModelRoutePolicyRequest(view: ModelRoutePolicyView, draft: ModelRoutePolicyDraft, visibleChannelIDs: number[]): ModelRoutePolicySaveRequest {
  if (!modes.includes(draft.mode) || !presets.includes(draft.preset)) throw new Error('请选择有效的影子/启用模式与预设。')
  if (!/^\d+$/u.test(draft.minSamples.trim())) throw new Error('样本门槛必须是 1–10000 的整数。')
  const minSamples = Number(draft.minSamples)
  if (!Number.isSafeInteger(minSamples) || minSamples < 1 || minSamples > 10000) throw new Error('样本门槛必须是 1–10000 的整数。')
  const hysteresisText = draft.hysteresisPercent.trim()
  if (!/^\d+(?:\.\d+)?$/u.test(hysteresisText)) throw new Error('迟滞阈值必须是 0–90 的数字。')
  const hysteresisPercent = Number(hysteresisText)
  if (!Number.isFinite(hysteresisPercent) || hysteresisPercent < 0 || hysteresisPercent > 90) throw new Error('迟滞阈值必须是 0–90 的数字。')

  const weights = new Map<number, number>()
  for (const weight of view.policy?.weights || []) weights.set(weight.channel_id, weight.multiplier)
  const editedChannelIDs = new Set([...visibleChannelIDs, ...Object.keys(draft.weights).map(Number)])
  for (const channelID of editedChannelIDs) {
    if (!Number.isSafeInteger(channelID) || channelID <= 0) throw new Error('人工倍率的渠道 ID 无效。')
    const text = draft.weights[String(channelID)]?.trim() || '1'
    if (!/^\d+$/u.test(text)) throw new Error(`渠道 #${channelID} 的倍率必须是 1–20 的整数。`)
    const multiplier = Number(text)
    if (!Number.isSafeInteger(multiplier) || multiplier < 1 || multiplier > 20) throw new Error(`渠道 #${channelID} 的倍率必须是 1–20 的整数。`)
    weights.set(channelID, multiplier)
  }
  if (weights.size > 512) throw new Error('人工权重最多保存 512 个渠道。')
  return {
    model: view.canonical_model,
    mode: draft.mode,
    preset: draft.preset,
    min_samples: minSamples,
    hysteresis_percent: hysteresisPercent,
    weights: [...weights.entries()].sort(([left], [right]) => left - right).map(([channel_id, multiplier]) => ({ channel_id, multiplier })),
    expected_revision: view.revision,
  }
}

export function policyModeLabel(mode: string): string {
  return ({ shadow: '影子对照', enabled: '已启用' } as Record<string, string>)[mode] || '未配置模式'
}

export function policyPresetLabel(preset: string): string {
  return ({ balanced: '均衡容量', manual: '人工倍率', reliability: '可靠性优先', latency: '首字延迟优先', cost: '已知成本优先' } as Record<string, string>)[preset] || '未选择预设'
}

export function policyStatusLabel(status: string): string {
  return ({
    not_configured: '跟随全局',
    shadow_ready: '影子有差异',
    shadow_no_change: '影子无差异',
    enabled_applied: '已影响选路',
    enabled_no_change: '启用后无差异',
    cold_start: '冷启动',
    insufficient_samples: '样本不足',
    unknown_cost: '价格未知',
    cooldown_fallback: '全冷却兜底',
    baseline: '基础权重',
    manual: '人工倍率',
    reliability: '可靠性倍率',
    latency: '延迟倍率',
    cost: '成本倍率',
    within_hysteresis: '迟滞内保持高权重',
  } as Record<string, string>)[status] || '状态待确认'
}

export function policyExperimentTone(status: string): 'neutral' | 'green' | 'amber' | 'blue' {
  if (status === 'enabled_applied' || status === 'shadow_ready') return 'green'
  if (status === 'cooldown_fallback' || status === 'cold_start' || status === 'insufficient_samples' || status === 'unknown_cost') return 'amber'
  if (status === 'shadow_no_change' || status === 'enabled_no_change') return 'blue'
  return 'neutral'
}

export function policyShareLabel(value: number): string {
  return Number.isFinite(value) ? `${(Math.min(1, Math.max(0, value)) * 100).toFixed(1)}%` : '未知'
}

export function policyWeightSourceLabel(value: { hysteresis_applied: boolean; status: string; health_sample_count: number; ttfb_sample_count: number }): string {
  if (value.status === 'cold_start') return '无样本，保持基础权重'
  if (value.status === 'insufficient_samples') return '样本未达门槛，保持基础权重'
  if (value.status === 'unknown_cost') return '参考价未知，不参与最低价判断'
  if (value.hysteresis_applied) return '差异在迟滞范围内，保持高权重'
  if (value.status === 'latency') return `${value.ttfb_sample_count} 个首字样本`
  if (value.status === 'reliability') return `${value.health_sample_count} 个健康样本`
  return '基础 Key 容量与策略倍率'
}
