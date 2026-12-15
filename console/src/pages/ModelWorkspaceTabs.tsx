import { Link, useLocation } from 'react-router-dom'
import { modelWorkspaceHref } from './modelNavigation'
import type { ModelWorkspaceView } from './modelNavigation'
import './modelWorkspace.css'

export default function ModelWorkspaceTabs({ current }: { current: ModelWorkspaceView }) {
  const location = useLocation()
  return <nav className="view-tabs model-workspace-tabs" aria-label="模型工作区">
    {([['catalog', '可用模型'], ['probe', '连通测试'], ['reference', '模型资料']] as const).map(([view, label]) => <Link key={view} to={modelWorkspaceHref(view, location.search)} className={current === view ? 'is-active' : ''} aria-current={current === view ? 'page' : undefined}>{label}</Link>)}
  </nav>
}
