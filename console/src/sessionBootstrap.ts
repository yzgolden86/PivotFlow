export type BootstrapResult =
  | { kind: 'ready' }
  | { kind: 'invalid'; message?: string }
  | { kind: 'retry'; message: string }

export async function verifyAdminSession(
  token: string,
  transport: typeof fetch = fetch,
  timeoutMs = 12000,
): Promise<BootstrapResult> {
  const controller = new AbortController()
  let timer: ReturnType<typeof setTimeout> | undefined
  const deadline = new Promise<BootstrapResult>((resolve) => {
    timer = setTimeout(() => {
      resolve({ kind: 'retry', message: '登录状态验证超时，请重试。' })
      controller.abort()
    }, timeoutMs)
  })
  const operation = async (): Promise<BootstrapResult> => {
    const response = await transport('/dashboard/session', {
      cache: 'no-store', redirect: 'error', credentials: 'omit',
      headers: { Authorization: `Bearer ${token}` }, signal: controller.signal,
    })
    if (response.status === 401 || response.status === 403) {
      return { kind: 'invalid', message: response.status === 403 ? '请使用管理员密码登录' : undefined }
    }
    if (!response.ok) return { kind: 'retry', message: '控制台服务暂时不可用，请重试。' }
    const payload: unknown = await response.json().catch(() => null)
    if (payload && typeof payload === 'object' && 'success' in payload && payload.success === true && 'data' in payload && payload.data && typeof payload.data === 'object' && 'role' in payload.data) {
      if (payload.data.role === 'admin') return { kind: 'ready' }
      if (payload.data.role === 'api_token') return { kind: 'invalid', message: '请使用管理员密码登录' }
    }
    return { kind: 'retry', message: '登录状态验证返回了无法识别的数据，请重试。' }
  }
  try { return await Promise.race([operation(), deadline]) }
  catch { return { kind: 'retry', message: '无法连接控制台，请检查网络后重试。' } }
  finally { clearTimeout(timer) }
}
