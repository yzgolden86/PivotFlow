import type { RequestTraceQuality, RequestTraceQualityGroup } from '../types'

type FirstAttemptSample = Pick<RequestTraceQuality, 'first_attempt_successes' | 'first_attempt_failures'>
type QualityCoverage = Pick<RequestTraceQuality, 'requests' | 'known_requests' | 'unknown_requests'>

function count(value: number | undefined): number {
  return Number.isSafeInteger(value) && Number(value) > 0 ? Number(value) : 0
}

export function firstAttemptRate(quality: FirstAttemptSample): number | null {
  const successes = count(quality.first_attempt_successes)
  const failures = count(quality.first_attempt_failures)
  const decided = successes + failures
  return decided > 0 ? successes / decided : null
}

export function formatQualityRate(value: number | null | undefined): string {
  if (value === null || value === undefined || !Number.isFinite(value) || value < 0 || value > 1) return '—'
  return `${(value * 100).toFixed(1)}%`
}

export function formatQualityLatency(seconds: number | null | undefined): string {
  if (seconds === null || seconds === undefined || !Number.isFinite(seconds) || seconds <= 0) return '—'
  if (seconds >= 1) return `${seconds.toFixed(2)}s`
  return `${Math.max(1, Math.round(seconds * 1000))}ms`
}

export function qualityCoverageLabel(quality: QualityCoverage): string {
  const requests = count(quality.requests)
  const known = Math.min(count(quality.known_requests), requests)
  const unknown = Math.min(count(quality.unknown_requests), Math.max(0, requests - known))
  if (requests === 0) return '当前范围尚无请求样本'
  if (unknown > 0 && known === 0) return `质量样本不足 · ${unknown} 条旧记录未分类`
  if (unknown > 0) return `已知质量 ${known} / ${requests} · ${unknown} 条旧记录未分类`
  if (known > 0) return `已知质量 ${known} / ${requests}`
  return `质量样本不足 · ${requests} 条记录未分类`
}

const PROTOCOL_LABELS: Record<string, string> = {
  openai: 'OpenAI',
  anthropic: 'Anthropic',
  codex: 'Codex',
  gemini: 'Gemini',
}

export function qualityGroupLabel(group: Pick<RequestTraceQualityGroup, 'model' | 'client_protocol'>): string {
  const model = group.model?.trim() || '未记录模型'
  const protocol = group.client_protocol?.trim()
  return `${model} · ${protocol ? PROTOCOL_LABELS[protocol] || protocol : '未记录协议'}`
}

export function qualityGroupScope(group: Pick<RequestTraceQualityGroup, 'model' | 'client_protocol'>): {
  model?: string
  clientProtocol?: string
} {
  const scope: { model?: string; clientProtocol?: string } = {}
  if (group.model) scope.model = group.model
  if (group.client_protocol) scope.clientProtocol = group.client_protocol
  return scope
}

export function qualityUpstreamLogsHref(range: string, model: string, authTokenId: string): string {
  const params = new URLSearchParams({ view: 'history', range: range || 'today' })
  if (model) params.set('model', model)
  if (authTokenId) params.set('auth_token_id', authTokenId)
  return `#/logs?${params.toString()}`
}
