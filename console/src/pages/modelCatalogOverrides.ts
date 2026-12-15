import type { CatalogOverrideFields, CatalogOverrideRecord, CatalogOverrideUpdate } from '../types.ts'

export interface CatalogOverrideDraft { fields: CatalogOverrideFields; note: string }
export type CatalogOverrideDraftKey = keyof CatalogOverrideFields | 'note'

export function mergeCatalogOverrideDraft(base: CatalogOverrideDraft, local: CatalogOverrideDraft, remote: CatalogOverrideDraft) {
  const fields: Record<string, unknown> = { ...remote.fields }
  const conflicts: CatalogOverrideDraftKey[] = []
  const remoteChanges: CatalogOverrideDraftKey[] = []
  const keys = new Set([...Object.keys(base.fields), ...Object.keys(local.fields), ...Object.keys(remote.fields)]) as Set<keyof CatalogOverrideFields>
  for (const key of keys) {
    const localChanged = !sameOverrideValue(local.fields[key], base.fields[key])
    const remoteChanged = !sameOverrideValue(remote.fields[key], base.fields[key])
    if (remoteChanged) remoteChanges.push(key)
    if (localChanged) {
      if (local.fields[key] === undefined) delete fields[key]
      else fields[key] = local.fields[key]
      if (remoteChanged && !sameOverrideValue(local.fields[key], remote.fields[key])) conflicts.push(key)
    }
  }
  const localNoteChanged = local.note !== base.note
  if (remote.note !== base.note) {
    remoteChanges.push('note')
    if (localNoteChanged && local.note !== remote.note) conflicts.push('note')
  }
  return { fields: fields as CatalogOverrideFields, note: localNoteChanged ? local.note : remote.note, conflicts, remoteChanges }
}

function sameOverrideValue(left: unknown, right: unknown): boolean {
  const canonical = (value: unknown): unknown => Array.isArray(value) ? value.map(canonical) : isRecord(value)
    ? Object.fromEntries(Object.keys(value).sort().filter((key) => value[key] !== undefined).map((key) => [key, canonical(value[key])])) : value
  return JSON.stringify(canonical(left)) === JSON.stringify(canonical(right))
}

export function catalogOverrideRequest(model: string, expectedRevision: number, fields: CatalogOverrideFields, note: string): CatalogOverrideUpdate {
  if (!model || model.trim() !== model || model.length > 512 || /[*?\u0000-\u001f\u007f]/.test(model)) throw new Error('请使用完整且有效的模型名')
  if (!Number.isSafeInteger(expectedRevision) || expectedRevision < 0) throw new Error('覆盖版本无效，请重新读取')
  if (new TextEncoder().encode(note).length > 1024 || /[\u0000-\u001f\u007f]/.test(note)) throw new Error('说明最多 1024 字节且不能包含控制字符')
  return { model, expected_revision: expectedRevision, fields, ...(note ? { note } : {}) }
}

export function catalogOverrideNumber(value: string): number | undefined {
  if (!value.trim()) return undefined
  const number = Number(value)
  if (!Number.isFinite(number) || number < 0) throw new Error('请输入有限且不小于零的参考价')
  return number
}

export function parseCatalogOverrideRecord(value: unknown, model: string): CatalogOverrideRecord {
  const invalid = (): never => { throw new Error('人工覆盖记录格式无效，请刷新后重试') }
  if (isRecord(value)) value = { ...value, fields: normalizeLegacyModalities(value.fields), history: Array.isArray(value.history) ? value.history.map((item: unknown) => isRecord(item) ? { ...item, previous: normalizeLegacyModalities(item.previous) } : item) : value.history }
  if (!isRecord(value) || value.version !== 1 || value.model !== model || !Number.isSafeInteger(value.revision) || value.revision < 0 || !isOverrideFields(value.fields) || !Array.isArray(value.history) || value.history.length > 10) return invalid()
  if (value.revision === 0 ? value.updated_at !== undefined : typeof value.updated_at !== 'string' || !Number.isFinite(Date.parse(value.updated_at))) return invalid()
  if (value.note !== undefined && !validNote(value.note)) return invalid()
  let previousRevision = 0
  for (const item of value.history) {
    if (!isRecord(item) || !Number.isSafeInteger(item.revision) || item.revision <= previousRevision || item.revision >= value.revision || typeof item.updated_at !== 'string' || !Number.isFinite(Date.parse(item.updated_at)) || !isOverrideFields(item.previous) || (item.note !== undefined && !validNote(item.note))) return invalid()
    previousRevision = item.revision
  }
  return value as unknown as CatalogOverrideRecord
}

function normalizeLegacyModalities(value: unknown): unknown {
  if (!isRecord(value)) return value
  const normalized = { ...value }
  for (const key of ['input_modalities', 'output_modalities']) {
    const field = normalized[key]
    if (isRecord(field) && (field.status === 'unknown' || field.status === 'unsupported') && field.value === null) normalized[key] = { ...field, value: [] }
  }
  return normalized
}

function isRecord(value: unknown): value is Record<string, any> {
  return Boolean(value && typeof value === 'object' && !Array.isArray(value))
}

function isOverrideFields(value: unknown): value is CatalogOverrideFields {
  if (!isRecord(value)) return false
  const names = ['provider', 'input_modalities', 'output_modalities', 'context_tokens', 'max_output_tokens', 'tools', 'structured_output', 'reasoning', 'pricing']
  if (Object.keys(value).some((key) => !names.includes(key))) return false
  for (const key of names.slice(0, -1)) {
    const field = value[key]
    if (field === undefined) continue
    if (!isRecord(field) || !['known', 'unknown', 'unsupported'].includes(field.status) || !Object.hasOwn(field, 'value')) return false
    if (key === 'provider') {
      if (typeof field.value !== 'string' || (field.status === 'known' ? !field.value.trim() || field.value.length > 128 : field.status !== 'unknown' || field.value !== '')) return false
    } else if (key === 'input_modalities' || key === 'output_modalities') {
      if (!Array.isArray(field.value) || (field.status === 'known' ? field.value.length === 0 || field.value.length > 5 || field.value.some((item: unknown) => !['text', 'image', 'audio', 'video', 'pdf'].includes(String(item))) : field.value.length !== 0)) return false
    } else if (key === 'context_tokens' || key === 'max_output_tokens') {
      if (!Number.isSafeInteger(field.value) || (field.status === 'known' ? field.value <= 0 : field.value !== 0)) return false
    } else if (typeof field.value !== 'boolean' || (field.status === 'known' ? field.value !== true : field.value !== false)) return false
  }
  const pricing = value.pricing
  if (pricing === undefined) return true
  if (!isRecord(pricing) || !['known', 'unknown'].includes(pricing.status)) return false
  if (pricing.status === 'unknown') return pricing.kind === undefined || pricing.kind === 'unknown'
    ? pricing.currency === undefined && pricing.input_price === undefined && pricing.output_price === undefined && pricing.cache_read_price === undefined && pricing.cache_write_price === undefined && pricing.per_call_price === undefined && (pricing.tiers === undefined || pricing.tiers.length === 0)
    : false
  if (!['token', 'call', 'mixed'].includes(pricing.kind) || pricing.currency !== 'USD') return false
  for (const key of ['input_price', 'output_price', 'cache_read_price', 'cache_write_price', 'per_call_price']) {
    const item = pricing[key]
    if (item !== undefined && (typeof item !== 'number' || !Number.isFinite(item) || item < 0)) return false
  }
  if ((pricing.kind === 'token' || pricing.kind === 'mixed') && (pricing.input_price === undefined || pricing.output_price === undefined)) return false
  if ((pricing.kind === 'call' || pricing.kind === 'mixed') && pricing.per_call_price === undefined) return false
  if ((pricing.kind === 'call' && ['input_price', 'output_price', 'cache_read_price', 'cache_write_price'].some((key) => pricing[key] !== undefined || (pricing.tiers || []).length > 0)) || (pricing.kind === 'token' && pricing.per_call_price !== undefined)) return false
  if (pricing.tiers !== undefined && (!Array.isArray(pricing.tiers) || pricing.tiers.length > 20)) return false
  let boundary = 0
  for (const tier of pricing.tiers || []) {
    if (!isRecord(tier) || !Number.isSafeInteger(tier.max_input_tokens) || tier.max_input_tokens <= boundary || typeof tier.input_price !== 'number' || !Number.isFinite(tier.input_price) || tier.input_price < 0 || typeof tier.output_price !== 'number' || !Number.isFinite(tier.output_price) || tier.output_price < 0 || (tier.cache_read_price !== undefined && (typeof tier.cache_read_price !== 'number' || !Number.isFinite(tier.cache_read_price) || tier.cache_read_price < 0))) return false
    boundary = tier.max_input_tokens
  }
  return true
}

function validNote(value: unknown): value is string {
  return typeof value === 'string' && new TextEncoder().encode(value).length <= 1024 && !/[\u0000-\u001f\u007f]/.test(value)
}
