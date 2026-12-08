export type SessionEndKind = 'current' | 'all-admin'

const tokenKey = 'pivotflow_token'
const sessionKeys = [tokenKey, 'pivotflow_token_expiry', 'pivotflow_web_role', 'pivotflow_api_token']

// Ending the server session and clearing this browser are separate confirmations.
// The captured identity owns the result, including when another tab logs in.
export async function endWebSession(kind: SessionEndKind, signal?: AbortSignal): Promise<'ended' | 'changed'> {
  let token: string | null
  try { token = localStorage.getItem(tokenKey) }
  catch { throw new Error('退出未完成：无法读取站点存储，请允许后重试') }
  if (!token) throw new Error('退出未完成：当前会话不可用，请刷新页面核对登录状态')
  if (signal?.aborted) throw new DOMException('退出未完成：已取消等待，服务器结果未确认', 'AbortError')

  const controller = new AbortController()
  let timer: ReturnType<typeof setTimeout> | undefined
  let cancelled: (() => void) | undefined
  try {
    const interrupted = new Promise<never>((_, reject) => {
      cancelled = () => { controller.abort(); reject(new DOMException('退出未完成：已取消等待，服务器结果未确认', 'AbortError')) }
      signal?.addEventListener('abort', cancelled, { once: true })
      timer = setTimeout(() => {
        controller.abort()
        reject(new Error('退出未完成：等待超时，服务器结果未确认，请重试核对'))
      }, 12000)
    })
    const confirmation = (async () => {
      const response = await fetch(kind === 'current' ? '/logout' : '/admin/sessions/revoke-all', {
        method: 'POST', cache: 'no-store', credentials: 'omit',
        headers: { Authorization: `Bearer ${token}` }, signal: controller.signal,
      })
      if (!response.ok) throw new Error('退出未完成：服务器未确认保存撤销结果，请重试核对')
      let result: { success?: unknown; data?: { revoked?: unknown } } | null
      try { result = await response.json() }
      catch { throw new Error('退出未完成：服务器响应无法确认撤销结果，请重试核对') }
      if (result?.success !== true || result.data?.revoked !== true) throw new Error('退出未完成：服务器未确认持久撤销，请重试核对')
    })()
    try { await Promise.race([confirmation, interrupted]) }
    catch (reason) {
      if (reason instanceof Error && (reason.name === 'AbortError' || reason.message.startsWith('退出未完成'))) throw reason
      throw new Error('退出未完成：连接中断，服务器结果未确认，请重试核对')
    }
    if (signal?.aborted) throw new DOMException('退出未完成：已取消等待，服务器结果未确认', 'AbortError')
    try {
      if (localStorage.getItem(tokenKey) !== token) return 'changed'
      for (const key of sessionKeys) localStorage.removeItem(key)
    } catch { throw new Error('服务器已确认退出，但本地会话清理失败，请允许站点存储后重试') }
    return 'ended'
  } finally {
    clearTimeout(timer)
    if (cancelled) signal?.removeEventListener('abort', cancelled)
  }
}
