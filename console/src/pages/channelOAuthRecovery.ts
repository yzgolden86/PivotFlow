export type OAuthRecoveryKind = 'ready' | 'save_pending' | 'metadata_pending' | 'unknown' | 'conflict' | 'unavailable'
export interface OAuthRecovery { kind: OAuthRecoveryKind; saved: boolean; canRefresh: boolean; canRecover: boolean }

export function oauthRecovery(kind: OAuthRecoveryKind): OAuthRecovery {
  return { kind, saved: kind === 'ready' || kind === 'metadata_pending', canRefresh: kind === 'ready', canRecover: kind === 'save_pending' || kind === 'metadata_pending' }
}

function recoveryKind(value: unknown): value is OAuthRecoveryKind {
  return typeof value === 'string' && ['ready', 'save_pending', 'metadata_pending', 'unknown', 'conflict', 'unavailable'].includes(value)
}

export function parseOAuthRecovery(value: unknown): OAuthRecovery {
  if (!value || typeof value !== 'object') throw new Error('凭证状态数据不完整，请重新读取')
  const fields = value as Record<string, unknown>
  if (!recoveryKind(fields.credential_state)) throw new Error('凭证状态无法识别，请更新后端后重试')
  const result = oauthRecovery(fields.credential_state)
  if (fields.credential_saved !== result.saved || fields.can_refresh !== result.canRefresh || fields.can_recover !== result.canRecover) throw new Error('凭证状态不一致，请重新读取')
  return result
}

// Only structured, allowlisted failure states influence the controls. Neither
// upstream error strings nor extra payload fields become page content/storage.
export function oauthRecoveryFailure(value: unknown): OAuthRecovery {
  if (value && typeof value === 'object') {
    const data = (value as { data?: unknown }).data
    if (data && typeof data === 'object') {
      const fields = data as Record<string, unknown>
      if (recoveryKind(fields.credential_state) && fields.credential_state !== 'ready') return oauthRecovery(fields.credential_state)
    }
  }
  return oauthRecovery('unknown')
}

export const oauthRecoveryCopy: Record<OAuthRecoveryKind, { title: string; detail: string }> = {
  ready: { title: '当前凭证已保存', detail: '需要续期时可主动刷新；打开此面板只读取状态。' },
  save_pending: { title: '新凭证待保存', detail: '上游已返回新凭证。恢复已知结果会补存该结果，不会再次兑换。' },
  metadata_pending: { title: '凭证已保存，元数据待恢复', detail: '可以恢复套餐、模型或项目资料，保留已经保存的凭证。' },
  unknown: { title: '刷新结果未知', detail: '先重新读取状态。如仍未知，请在上游重新认证，再通过渠道顶部“导入凭证”替换为新凭证。' },
  conflict: { title: '当前凭证已变化', detail: '旧刷新结果已停止写入。请重新读取当前渠道，核对人工替换后的凭证。' },
  unavailable: { title: '状态暂不可用', detail: '恢复状态尚未确认，请重新读取后再操作。' },
}
