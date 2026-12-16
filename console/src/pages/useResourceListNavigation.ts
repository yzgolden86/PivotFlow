import { useCallback, useEffect, useRef, useState, type SetStateAction } from 'react'
import { useLocation } from 'react-router-dom'
import { ResourceListNavigationStore, resourceHistoryEntry, resourceViewForNewEntry, type ResourceListPosition, type ResourceListView } from './resourceListNavigation'

let store: ResourceListNavigationStore | undefined
function navigationStore() {
  if (!store) {
    let storage: Storage | undefined
    try { storage = window.sessionStorage } catch { /* Memory is sufficient for back/forward. */ }
    store = new ResourceListNavigationStore(storage)
  }
  return store
}

// Keep each browser history entry's nonsecret list view independent. New intents
// within the mounted page inherit its view, with explicit URL filters applied.
export function useResourceListNavigation<V extends ResourceListView>(resource: 'sites' | 'accounts' | 'channels', defaults: V, queryPatch: Partial<V> = {}) {
  const location = useLocation()
  const key = resourceHistoryEntry(window.history, location.key, () => `list-${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`)
  const cache = navigationStore()
  const [entry, setEntry] = useState<ResourceListPosition<V> & { key: string }>(() => {
    const saved = cache.read(resource, key, defaults)
    return { key, ...(saved || { view: defaults, scrollY: 0, handledTarget: '' }) }
  })
  const position = useRef({ key, scrollY: entry.scrollY, handledTarget: entry.handledTarget, consumedIntents: entry.consumedIntents || [], settled: false })
  let current = entry
  if (entry.key !== key) {
    const saved = cache.read(resource, key, defaults)
    current = { key, ...(saved || { view: resourceViewForNewEntry(resource, entry.view, defaults, queryPatch), scrollY: position.current.scrollY, handledTarget: '' }) }
    setEntry(current)
    position.current = { key, scrollY: current.scrollY, handledTarget: current.handledTarget, consumedIntents: current.consumedIntents || [], settled: false }
  }
  const currentEntry = useRef(current)
  currentEntry.current = current
  const savePosition = useCallback(() => {
    if (position.current.key !== key || currentEntry.current.key !== key) return
    cache.write(resource, key, { view: currentEntry.current.view, scrollY: position.current.scrollY, handledTarget: position.current.handledTarget, consumedIntents: position.current.consumedIntents })
  }, [cache, key, resource])
  useEffect(savePosition, [current.view, savePosition])
  useEffect(() => {
    const observe = () => {
      if (position.current.key !== key || !position.current.settled) return
      position.current.scrollY = window.scrollY
      savePosition()
    }
    window.addEventListener('scroll', observe, { passive: true })
    return () => window.removeEventListener('scroll', observe)
  }, [key, savePosition])

  const setView = useCallback((patch: SetStateAction<V>) => {
    setEntry((previous) => {
      if (currentEntry.current.key !== key) return previous
      const view = previous.key === key ? previous.view : currentEntry.current.view
      return { ...previous, key, view: typeof patch === 'function' ? patch(view) : patch }
    })
  }, [key])
  const hasHandled = useCallback((target: string) => position.current.key === key && position.current.handledTarget === target, [key])
  const markHandled = useCallback((target: string) => {
    if (position.current.key !== key) return
    position.current.handledTarget = target
    position.current.settled = true
    position.current.scrollY = window.scrollY
    savePosition()
  }, [key, savePosition])
  const resetHandled = useCallback(() => {
    position.current.handledTarget = ''
    savePosition()
  }, [savePosition])
  const intentConsumed = useCallback((intent: string) => position.current.key === key && position.current.consumedIntents.includes(intent), [key])
  const consumeIntent = useCallback((intent: string) => {
    if (position.current.key !== key) return
    position.current.consumedIntents = [...new Set([...position.current.consumedIntents, intent])].slice(-8)
    savePosition()
  }, [key, savePosition])
  const restore = useCallback(() => {
    if (position.current.key !== key || position.current.settled) return
    const frame = window.requestAnimationFrame(() => {
      if (position.current.key !== key) return
      window.scrollTo({ top: position.current.scrollY, behavior: 'auto' })
      position.current.settled = true
    })
    return () => window.cancelAnimationFrame(frame)
  }, [key])
  return { entryKey: key, view: current.view, setView, hasHandled, markHandled, resetHandled, restore, intentConsumed, consumeIntent }
}

export type ResourceListNavigation = {
  hasHandled: (target: string) => boolean
  markHandled: (target: string) => void
}
