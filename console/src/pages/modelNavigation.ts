export type ModelWorkspaceView = 'catalog' | 'probe' | 'reference'

export function modelWorkspaceView(pathname: string, search: string): ModelWorkspaceView {
  const params = new URLSearchParams(search)
  if (pathname === '/model-catalog' || params.get('view') === 'reference') return 'reference'
  if (params.get('view') === 'catalog') return 'catalog'
  return pathname === '/model-test' || params.get('view') === 'probe' || params.has('channel') || params.has('account') ? 'probe' : 'catalog'
}

export function modelWorkspaceHref(view: ModelWorkspaceView, search: string): string {
  const params = new URLSearchParams(search)
  params.set('view', view)
  return `/models?${params.toString()}`
}
