import type { ChannelModel } from '../types'

export function sameOAuthModels(left: ChannelModel[], right: ChannelModel[]): boolean {
  return left.length === right.length && left.every((model, index) => model.model === right[index]?.model && (model.redirect_model || '') === (right[index]?.redirect_model || '') && Boolean(model.disabled) === Boolean(right[index]?.disabled))
}

export function mergeOAuthModelDraft(base: ChannelModel[], draft: ChannelModel[], selected: Set<number>, latest: ChannelModel[]) {
  const effective = draft.filter((_, index) => selected.has(index))
  const unchanged = sameOAuthModels(base, draft) && selected.size === base.length && base.every((_, index) => selected.has(index))
  if (unchanged) return { conflict: false, models: latest, selected: new Set(latest.map((_, index) => index)) }
  if (sameOAuthModels(base, latest) || sameOAuthModels(effective, latest)) return { conflict: false, models: draft, selected }
  return { conflict: true, models: draft, selected }
}

// A rejected/aborted transport may fail to settle. The deadline owns the UI's
// completion and ignores any later transport resolution.
export function boundedOAuthRead<T>(read: (signal: AbortSignal) => Promise<T>, signal?: AbortSignal, timeoutMs = 12_000): Promise<T> {
  const controller = new AbortController()
  return new Promise<T>((resolve, reject) => {
    let settled = false
    let timer: ReturnType<typeof setTimeout> | undefined
    const finish = (value: T | undefined, error?: unknown) => {
      if (settled) return
      settled = true; clearTimeout(timer); signal?.removeEventListener('abort', aborted)
      if (error) reject(error); else resolve(value as T)
    }
    const aborted = () => {
      const error = new Error('配置核对已取消'); error.name = 'AbortError'
      finish(undefined, error); controller.abort()
    }
    if (signal?.aborted) { aborted(); return }
    signal?.addEventListener('abort', aborted, { once: true })
    timer = setTimeout(() => { finish(undefined, new Error('配置核对超时，请重新读取')); controller.abort() }, timeoutMs)
    Promise.resolve().then(() => read(controller.signal)).then((value) => finish(value), (reason) => finish(undefined, reason))
  })
}
