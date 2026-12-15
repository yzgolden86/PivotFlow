export interface ChannelConfigConflict {
  current_revision: number
  current_updated_at?: string
  changed_fields: string[]
}

export interface SettingRevisionConflict {
  changed_keys: string[]
  current_revisions: Record<string, string>
}

const channelFieldLabels: Record<string, string> = {
  name: '渠道名称',
  urls: '上游地址',
  auth_type: '认证方式',
  routing: '路由限额',
  models: '模型映射',
  cost: '成本倍率',
  keys: 'API Key',
  policy: '渠道策略',
  oauth: 'OAuth 配置',
}

function record(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === 'object' && !Array.isArray(value)
}

function uniqueStrings(value: unknown, limit: number): string[] | null {
  if (!Array.isArray(value) || value.length > limit) return null
  const result: string[] = []
  const seen = new Set<string>()
  for (const item of value) {
    if (typeof item !== 'string') return null
    const normalized = item.trim()
    if (!normalized || normalized.length > 80 || seen.has(normalized)) return null
    seen.add(normalized)
    result.push(normalized)
  }
  return result
}

export function parseChannelConfigConflict(value: unknown): ChannelConfigConflict | null {
  if (!record(value) || !Number.isSafeInteger(value.current_revision) || Number(value.current_revision) < 1) return null
  const changedFields = uniqueStrings(value.changed_fields, 32)
  if (!changedFields) return null
  if (value.current_updated_at !== undefined && (typeof value.current_updated_at !== 'string' || !Number.isFinite(Date.parse(value.current_updated_at)))) return null
  return {
    current_revision: Number(value.current_revision),
    current_updated_at: typeof value.current_updated_at === 'string' ? value.current_updated_at : undefined,
    changed_fields: changedFields,
  }
}

export function parseSettingRevisionConflict(value: unknown): SettingRevisionConflict | null {
  if (!record(value)) return null
  const changedKeys = uniqueStrings(value.changed_keys, 128)
  if (!changedKeys || changedKeys.length === 0 || !record(value.current_revisions)) return null
  const currentRevisions: Record<string, string> = {}
  for (const key of changedKeys) {
    const revision = value.current_revisions[key]
    if (typeof revision !== 'string' || !/^[a-f0-9]{64}$/u.test(revision)) return null
    currentRevisions[key] = revision
  }
  return { changed_keys: changedKeys, current_revisions: currentRevisions }
}

export function channelConflictFieldLabels(fields: string[]): string[] {
  return fields.map((field) => channelFieldLabels[field] || field)
}
