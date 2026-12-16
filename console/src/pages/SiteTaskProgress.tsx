import { useEffect, useState, useSyncExternalStore } from 'react'
import { CircleAlert, FileSearch, RefreshCw, X } from 'lucide-react'
import { getActiveSiteTasks } from '../api'
import OperationDetails from '../components/OperationDetails'
import type { TaskKind } from '../siteTaskRunner'
import { siteTaskRunner } from '../siteTasks'
import { canForgetUnknownTask } from '../checkinRecovery'
import { siteErrorMessage } from './siteShared'
import { createSiteTaskDiscovery, routeTaskSummary, siteTaskCompletionKey, siteTaskNoticeState, siteTaskLabels, siteTaskRecovery, type SiteTaskScope } from './siteTaskObservation'
import './maintenanceCheckins.css'

const discovery = createSiteTaskDiscovery(getActiveSiteTasks, siteTaskRunner)
export function useSiteTasks() { return useSyncExternalStore(siteTaskRunner.subscribe, siteTaskRunner.snapshot) }
export function useSiteTaskCompletion(kind?: TaskKind) { return siteTaskCompletionKey(useSiteTasks(), kind) }

// Mounted once in the authenticated App shell. This component has no UI.
export default function SiteTaskObserver() {
  useEffect(discovery.mount, [])
  return null
}

// Unfinished work belongs to its originating page's operation notices, with
// recovery for unknown identities. Finished success history is never rendered.
export function SiteTaskNotice(scope: SiteTaskScope) {
  const items = useSiteTasks()
  const discoveryState = useSyncExternalStore(discovery.subscribe, discovery.snapshot)
  const { discovering, error } = discoveryState
  const { active, unknown, failed, unread, expanded: autoExpanded, nextNoticeAt } = siteTaskNoticeState(items, scope, discoveryState)
  const [actionError, setActionError] = useState('')
  const [checking, setChecking] = useState(false)
  const [dismissed, setDismissed] = useState<string | null>(null)
  const problems = [...unknown, ...failed]
  const current = unknown[0] || unread.at(-1) || failed.at(-1)
  const cancelFailure = active.find((item) => item.cancelError)
  const unresolvedSignature = [
    ...unknown.map((item) => `unknown:${item.target.key}:${item.taskId || ''}:${item.message || ''}`),
    ...active.map((item) => `active:${item.target.key}`),
  ].sort().join('|')
  useEffect(() => { setDismissed(null) }, [unresolvedSignature])
  useEffect(() => {
    // Absolute deadlines belong to the result, so remounts and unrelated
    // discovery updates cannot restart its seven-second notification window.
    const expired = items.filter((item) => item.resultNotice && !item.resultNotice.acknowledged && item.resultNotice.until <= Date.now())
    if (expired.length) siteTaskRunner.acknowledgeResults(expired)
    if (nextNoticeAt === undefined) return
    const timer = setTimeout(() => siteTaskRunner.acknowledgeResults(items.filter((item) => item.resultNotice && item.resultNotice.until <= Date.now())), Math.max(0, nextNoticeAt - Date.now()))
    return () => clearTimeout(timer)
  }, [items, nextNoticeAt])
  if (!active.length && !current && !error) return null
  const expanded = autoExpanded && dismissed !== unresolvedSignature
  const act = async (operation: () => Promise<unknown>) => {
    setActionError('')
    try { await operation() } catch (reason) { setActionError(siteErrorMessage(reason)) }
  }
  const recheck = async () => {
    setActionError('')
    setChecking(true)
    try {
      const pendingTask = unknown.find((item) => item.taskId)
      if (pendingTask?.taskId) await siteTaskRunner.resume(pendingTask.target.key)
      else await discovery.refresh()
    } catch (reason) {
      setActionError(siteErrorMessage(reason))
    } finally {
      setChecking(false)
    }
  }
  const closeNotice = () => {
    if (unresolvedSignature) setDismissed(unresolvedSignature)
    if (failed.length) siteTaskRunner.acknowledgeResults(failed)
    if (discoveryState.error && !discoveryState.errorAcknowledged) discovery.acknowledgeError()
  }
  const tone = unknown.length || active.length || error || current?.status === 'partial' ? 'warning' : 'error'
  const summary = [
    active.length ? `${active.length} 项操作进行中，离开页面后仍会继续。` : '',
    unknown.length ? `${unknown.length} 项结果待确认；已阻止重复操作，请先核实上游记录。` : '',
    failed.length ? `${failed.length} 项操作失败或部分完成。` : '',
    error ? '暂时无法读取活动任务。' : '',
  ].filter(Boolean).join(' ')
  const detail = actionError || (error ? siteErrorMessage(error) : cancelFailure ? `${cancelFailure.target.title} 取消未确认：${siteErrorMessage(cancelFailure.cancelError)}` : current ? `${current.target.title} · ${siteTaskLabels[current.target.kind]}${current.message ? `：${siteErrorMessage(current.message)}` : ''}` : '')
  const detailContent = <>
    <p className="operation-details-summary">{summary}</p>
    {problems.length > 0 && <ul className="maintenance-page-notice__results" aria-label="逐项操作结果">{problems.map((item) => {
      const recovery = siteTaskRecovery(item)
      const failedRoutes = routeTaskSummary(item).filter((route) => route.status === 'failed')
      return <li key={`${item.target.key}:${item.taskId || ''}`} data-status={item.status}>
        <span><strong>{item.target.title}</strong>{item.target.detail && item.target.detail !== siteTaskLabels[item.target.kind] && <span> · {item.target.detail}</span>} · {siteTaskLabels[item.target.kind]}：{item.status === 'unknown' ? '结果待确认' : item.status === 'partial' ? '部分完成' : '失败'}{item.message && <> · {siteErrorMessage(item.message)}</>}{failedRoutes.length > 0 && <span className="maintenance-page-notice__route-errors"> · 渠道问题：{failedRoutes.map((route) => `${route.name}${route.error ? `（${siteErrorMessage(route.error)}）` : ''}`).join('、')}</span>}</span>
        {recovery && <a className="text-button" href={recovery.href}>{recovery.text}</a>}
      </li>
    })}</ul>}
    {error && <span>活动任务读取失败：{siteErrorMessage(error)}。重新检查后可继续操作。</span>}
    {actionError && <span>{actionError}</span>}
    {cancelFailure && <span>{cancelFailure.target.title} 取消未确认：{siteErrorMessage(cancelFailure.cancelError)}</span>}
    {(active.length > 0 || unknown.length > 0 || error) && <div className="maintenance-page-notice__actions">
      {active.length > 0 && <button className="secondary-button" type="button" disabled={active.every((item) => item.cancelling || item.cancelRequested)} onClick={() => void act(() => Promise.all(active.map((item) => siteTaskRunner.cancel(item.target.key))))}>取消进行中操作</button>}
      {(unknown.length > 0 || error) && <button className="secondary-button" type="button" disabled={checking || discovering} onClick={() => void recheck()}><RefreshCw size={14} className={checking || discovering ? 'spin' : undefined} aria-hidden="true" />{checking || discovering ? '正在检查…' : '重新检查结果'}</button>}
      {unknown[0]?.target.kind === 'checkin' && <a className="secondary-button" href="#/checkins">去核实签到记录</a>}
      {unknown[0] && canForgetUnknownTask(unknown[0].target.kind) && <button className="secondary-button" type="button" onClick={() => {
        if (window.confirm('请先核实上游操作结果。移除此记录后可重新发起，可能重复已经完成的操作。确认已核实并移除？')) siteTaskRunner.forgetUnknown(unknown[0].target.key)
      }}>已核实，解除锁定</button>}
    </div>}
  </>
  if (!expanded) {
    const reopenLabel = unknown.length ? `待确认操作（${unknown.length}）` : active.length ? `进行中操作（${active.length}）` : ''
    return <div className="maintenance-results">
      {reopenLabel
        ? <button className="maintenance-task-reopen" type="button" onClick={() => setDismissed(null)} title="展开任务提示"><CircleAlert size={15} aria-hidden="true" /><span>{reopenLabel}</span></button>
        : <OperationDetails label={`查看结果（${problems.length || '活动任务读取失败'}）`} ariaLabel="查看逐项操作结果">{detailContent}</OperationDetails>}
    </div>
  }
  return <div className={`operation-notice operation-notice--${tone} maintenance-page-notice`}>
    <span className="operation-notice__content" role={tone === 'error' ? 'alert' : 'status'} aria-live={tone === 'error' ? 'assertive' : 'polite'}>
      <span className="maintenance-page-notice__text" title={[summary, detail].filter(Boolean).join('\n')}>
        <span>{summary}</span>{detail && <span>{detail}</span>}
      </span>
    </span>
    <div className="maintenance-page-notice__tools">
      <OperationDetails label={<FileSearch size={16} aria-hidden="true" />} ariaLabel="查看逐项操作结果" title="查看逐项结果" className="maintenance-page-notice__details">{detailContent}</OperationDetails>
      <button className="maintenance-page-notice__dismiss" type="button" onClick={closeNotice} aria-label="关闭提示" title={unknown.length || active.length ? '收起提示（待确认状态仍保留）' : '关闭提示'}><X size={16} aria-hidden="true" /></button>
    </div>
  </div>
}
