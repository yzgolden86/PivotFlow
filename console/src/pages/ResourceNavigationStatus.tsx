import type { ResourceTargetResult } from './routeNavigation'
import './resourceNavigation.css'

export default function ResourceNavigationStatus({ result, clearFilters, retry }: { result: ResourceTargetResult; clearFilters: () => void; retry: () => void }) {
  if (result.status === 'idle' || result.status === 'found') return null
  return <div className="resource-navigation-status" role="status" aria-live="polite">
    <span>{result.message}</span>
    {result.status === 'hidden' && <button className="secondary-button" type="button" onClick={clearFilters}>清除筛选并定位</button>}
    {(result.status === 'missing' || result.status === 'unavailable') && <button className="secondary-button" type="button" onClick={retry}>重新读取定位</button>}
  </div>
}
