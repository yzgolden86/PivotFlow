import { useEffect, type RefObject } from 'react'
import type { ResourceTarget, ResourceTargetResult } from './routeNavigation'
import type { ResourceListNavigation } from './useResourceListNavigation'

export function useResourceTargetFocus(target: ResourceTarget, result: ResourceTargetResult, page: number, setPage: (page: number) => void, rows: RefObject<Map<number, HTMLElement>>, navigation: ResourceListNavigation, enabled = true) {
  const { hasHandled, markHandled } = navigation
  useEffect(() => {
    const identity = `${target.kind}:${result.id}`
    if (!enabled || result.status !== 'found' || hasHandled(identity)) return
    if (page !== result.page) { setPage(result.page); return }
    const row = rows.current?.get(result.id)
    if (!row) return
    const frame = window.requestAnimationFrame(() => {
      if (!row.isConnected || row.closest('[inert]')) return
      const reduced = window.matchMedia('(prefers-reduced-motion: reduce)').matches || document.documentElement.dataset.motion === 'reduced'
      row.focus({ preventScroll: true })
      if (document.activeElement !== row) return
      row.scrollIntoView({ behavior: reduced ? 'auto' : 'smooth', block: 'center' })
      markHandled(identity)
    })
    return () => window.cancelAnimationFrame(frame)
  }, [enabled, hasHandled, markHandled, page, result.id, result.page, result.status, rows, setPage, target.kind])
}
