type Visibility = { hidden: boolean; addEventListener: (name: string, fn: () => void) => void; removeEventListener: (name: string, fn: () => void) => void }
type Timers = { setTimeout: (fn: () => void, ms: number) => number; clearTimeout: (id: number) => void }

// Balance history is independent of request filters. Keep its last confirmed
// snapshot while observing a visible page; bound stalled transports and ignore
// any late response after timeout or unmount.
export function startBalanceHistoryPolling<T>(
  read: (signal: AbortSignal) => Promise<T>, publish: (value: T) => void, fail: (message: string) => void,
  options: { visibility?: Visibility; timers?: Timers; version?: () => number; canRead?: () => boolean } = {},
) {
  const visibility = options.visibility ?? document
  const timers = options.timers ?? window
  let stopped = false
  let generation = 0
  let pending: { controller: AbortController; timer: number } | undefined
  let next: number | undefined
  const schedule = () => {
    if (next !== undefined) timers.clearTimeout(next)
    if (!stopped) next = timers.setTimeout(() => { next = undefined; refresh(); if (!pending) schedule() }, 60_000)
  }
  const refresh = () => {
    if (stopped || visibility.hidden || pending || options.canRead?.() === false) return
    if (next !== undefined) { timers.clearTimeout(next); next = undefined }
    const controller = new AbortController()
    const current = ++generation
    const version = options.version?.()
    const sameScope = () => version === options.version?.()
    const timer = timers.setTimeout(() => {
      if (stopped || generation !== current) return
      generation++; pending = undefined; controller.abort()
      if (sameScope()) fail('余额记录读取超时，保留上次结果。')
      schedule()
    }, 12_000)
    pending = { controller, timer }
    void (async () => read(controller.signal))().then((value) => {
      if (!stopped && generation === current && !controller.signal.aborted && sameScope()) publish(value)
    }).catch((error) => {
      if (!stopped && generation === current && !controller.signal.aborted && sameScope()) fail(error instanceof Error ? error.message : '余额记录读取失败，保留上次结果。')
    }).finally(() => {
      timers.clearTimeout(timer)
      if (!stopped && generation === current) { pending = undefined; schedule() }
    })
  }
  const visible = () => { if (!visibility.hidden) refresh() }
  visibility.addEventListener('visibilitychange', visible)
  schedule()
  return {
    refresh,
    stop() {
      stopped = true; generation++
      visibility.removeEventListener('visibilitychange', visible)
      if (next !== undefined) timers.clearTimeout(next)
      if (pending) { timers.clearTimeout(pending.timer); pending.controller.abort(); pending = undefined }
    },
  }
}
