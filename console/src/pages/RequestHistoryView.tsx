import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  Activity,
  ArrowUpRight,
  Bookmark,
  Check,
  ChevronDown,
  Clock3,
  Copy,
  Database,
  Download,
  ListTree,
  RefreshCw,
  RotateCcw,
  Search,
  ShieldCheck,
  Square,
  Trash2,
} from 'lucide-react'
import { useLocation, useNavigate } from 'react-router-dom'
import { exportRequestTraces, getAuthTokenOptions, getRequestTrace, getRequestTraces, getRequestTraceQuality, getRequestTraceStats } from '../api'
import HelpTip from '../components/HelpTip'
import ReadFeedback from '../components/ReadFeedback'
import useReadSnapshot from '../components/useReadSnapshot'
import type {
  AuthToken,
  RequestAttempt,
  RequestAttemptOutcome,
  RequestOutcome,
  RequestTrace,
  RequestTracePercentiles,
  RequestTraceQuality,
  RequestTraceQualityGroup,
  RequestTraceStats,
} from '../types'
import { ErrorState, formatNumber, formatTime, LoadingState, Pagination } from './shared'
import { Modal } from './siteShared'
import {
  attemptChannelLabel,
  attemptCommitmentLabel,
  attemptCredentialLabel,
  attemptModelLabel,
  buildRequestDiagnostic,
  buildRequestTimeline,
  clientSuccessRate,
  cooldownLabel,
  finalStatusHint,
  finalStatusLabel,
  formatRate,
  reasonLabel,
  readRequestHistoryScope,
  requestCacheHistoryDiagnostic,
  requestAttemptSummary,
  requestChannelObservation,
  requestModelObservation,
  retryLabel,
  upstreamSuccessRate,
  writeRequestHistoryScope,
} from './requestHistory'
import type { RequestHistoryScope } from './requestHistory'
import {
  firstAttemptRate,
  formatQualityLatency,
  formatQualityRate,
  qualityCoverageLabel,
  qualityGroupLabel,
  qualityGroupScope,
  qualityUpstreamLogsHref,
} from './requestQuality'
import { routeProtocols, tokenOptions } from './modelRoutes'
import { createRequestTraceLoader, RequestTracePendingError } from './requestTraceLoader'
import {
  SavedRequestFiltersStore,
  savedRequestFilterScope,
  savedRequestFilterSummary,
  type SavedRequestFilter,
} from './savedRequestFilters'
import { requestTraceExportFilename, requestTraceExportNotice, serializeRequestTraceExport } from './requestTraceExport'
import '../requestHistoryPresentation.css'

const PAGE_SIZE = 20

let savedFiltersStore: SavedRequestFiltersStore | undefined
function requestFiltersStore() {
  if (!savedFiltersStore) savedFiltersStore = new SavedRequestFiltersStore()
  return savedFiltersStore
}

export default function RequestHistoryView({ autoRefreshSeconds }: { autoRefreshSeconds: number }) {
  const location = useLocation()
  const navigate = useNavigate()
  const params = new URLSearchParams(location.search)
  const requestId = params.get('request')?.trim() || ''
  const scope = useMemo(() => readRequestHistoryScope(location.search), [location.search])
  const { range, authTokenId: token, outcome, upstreamFailuresOnly, model, clientProtocol, search: searchQuery, page } = scope
  const [search, setSearch] = useState(searchQuery)
  const [modelDraft, setModelDraft] = useState(model)
  const [tokenSearch, setTokenSearch] = useState('')
  const [savedFiltersOpen, setSavedFiltersOpen] = useState(false)
  const [savedFilters, setSavedFilters] = useState<SavedRequestFilter[]>(() => requestFiltersStore().read())
  const [savedFilterName, setSavedFilterName] = useState('')
  const [savedFilterNotice, setSavedFilterNotice] = useState('')
  const [exporting, setExporting] = useState(false)
  const [exportNotice, setExportNotice] = useState('')
  const [exportError, setExportError] = useState('')
  const exportController = useRef<AbortController | null>(null)
  const detailLoaderRef = useRef<ReturnType<typeof createRequestTraceLoader> | null>(null)
  if (!detailLoaderRef.current) detailLoaderRef.current = createRequestTraceLoader(getRequestTrace)
  const detailLoader = detailLoaderRef.current
  useEffect(() => () => detailLoader.clear(), [detailLoader])
  const setFilters = useCallback((patch: Partial<RequestHistoryScope>, replace = false) => {
    const next = new URLSearchParams(location.search)
    next.delete('request')
    navigate(`/logs${writeRequestHistoryScope({ ...scope, page: 1, ...patch, error: '' }, next.toString())}`, { replace })
  }, [location.search, navigate, scope])
  useEffect(() => { setSearch(searchQuery) }, [searchQuery])
  useEffect(() => { setModelDraft(model) }, [model])

  useEffect(() => {
    if (search === searchQuery) return
    const timer = window.setTimeout(() => {
      setFilters({ search: search.trim() }, true)
    }, 300)
    return () => window.clearTimeout(timer)
  }, [search, searchQuery, setFilters])
  const readTokens = useCallback((signal: AbortSignal) => getAuthTokenOptions(signal), [])
  const tokenSnapshot = useReadSnapshot('history-tokens', readTokens)
  const tokens = tokenOptions(tokenSnapshot.data || [], tokenSearch, token)
  const filters = useMemo(() => ({
    range, search: searchQuery, outcome, auth_token_id: token,
    model, client_protocol: clientProtocol, upstream_failures_only: upstreamFailuresOnly,
  }), [clientProtocol, model, outcome, range, searchQuery, token, upstreamFailuresOnly])
  const readHistory = useCallback((signal: AbortSignal) => getRequestTraces({
    ...filters, limit: PAGE_SIZE, offset: (page - 1) * PAGE_SIZE,
  }, signal), [filters, page])
  const readStats = useCallback((signal: AbortSignal) => getRequestTraceStats(filters, signal), [filters])
  const readQuality = useCallback((signal: AbortSignal) => getRequestTraceQuality(filters, signal), [filters])
  const history = useReadSnapshot(writeRequestHistoryScope(scope), readHistory, !scope.error)
  const summary = useReadSnapshot(writeRequestHistoryScope({ ...scope, page: 1 }), readStats, !scope.error)
  const quality = useReadSnapshot(`quality:${writeRequestHistoryScope({ ...scope, page: 1 })}`, readQuality, !scope.error)
  const requests = history.data?.data || []
  const total = history.data?.count || 0
  const loading = history.loading && !history.data
  const refreshing = history.loading && Boolean(history.data)
  const error = history.error

  const reading = useRef({ history: false, summary: false, quality: false })
  reading.current = { history: history.loading, summary: summary.loading, quality: quality.loading }
  useEffect(() => {
    if (autoRefreshSeconds <= 0 || scope.error || requestId) return
    const refresh = () => {
      if (document.visibilityState !== 'visible') return
      // Poll each region independently. A slow read must reach its own deadline
      // rather than being cancelled again on every polling interval.
      if (!reading.current.history) {
        reading.current.history = true
        history.refresh()
      }
      if (!reading.current.summary) {
        reading.current.summary = true
        summary.refresh()
      }
      if (!reading.current.quality) {
        reading.current.quality = true
        quality.refresh()
      }
    }
    const timer = window.setInterval(refresh, autoRefreshSeconds * 1000)
    document.addEventListener('visibilitychange', refresh)
    return () => {
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', refresh)
    }
  }, [autoRefreshSeconds, history.refresh, quality.refresh, requestId, scope.error, summary.refresh])

  const openRequest = (id: string) => {
    const next = new URLSearchParams(params)
    next.set('view', 'requests')
    next.set('request', id)
    navigate(`/logs?${next.toString()}`)
  }

  const closeRequest = () => {
    const next = new URLSearchParams(params)
    next.set('view', 'requests')
    next.delete('request')
    navigate(`/logs?${next.toString()}`, { replace: true })
  }

  const clearFilters = () => {
    navigate('/logs?view=requests&range=today')
  }

  useEffect(() => () => exportController.current?.abort(), [])

  const toggleExport = async () => {
    if (exporting) {
      exportController.current?.abort()
      return
    }
    const controller = new AbortController()
    exportController.current = controller
    setExporting(true)
    setExportNotice('')
    setExportError('')
    const capturedToken = filters.auth_token_id
    try {
      const exported = await exportRequestTraces(filters, controller.signal)
      if (controller.signal.aborted) {
        setExportNotice('已取消导出，未创建文件。')
        return
      }
      const blob = new Blob([serializeRequestTraceExport(exported)], { type: 'application/json;charset=utf-8' })
      const url = URL.createObjectURL(blob)
      const anchor = document.createElement('a')
      try {
        anchor.href = url
        anchor.download = requestTraceExportFilename(exported)
        document.body.appendChild(anchor)
        anchor.click()
      } finally {
        anchor.remove()
        window.setTimeout(() => URL.revokeObjectURL(url), 0)
      }
      setExportNotice(`${requestTraceExportNotice(exported)}${capturedToken ? ` 导出开始时令牌：#${capturedToken}。` : ' 导出开始时令牌：全部。'}`)
    } catch (reason) {
      if (controller.signal.aborted) setExportNotice('已取消导出，未创建文件。')
      else setExportError(reason instanceof Error ? reason.message : '请求日志导出失败')
    } finally {
      if (exportController.current === controller) {
        exportController.current = null
        setExporting(false)
      }
    }
  }

  const hasFilters = Boolean(token || model || clientProtocol || outcome || upstreamFailuresOnly || searchQuery || range !== 'today' || scope.error)

  return <>
    <div className="filter-bar filter-bar--wide request-filter-bar">
      <div className="request-filter-row request-filter-row--primary">
        <select value={range} onChange={(event) => setFilters({ range: event.target.value as RequestHistoryScope['range'] })} aria-label="完整请求时间范围" data-primary-filter="true">
          <option value="today">今日</option>
          <option value="this_week">本周</option>
          <option value="this_month">本月</option>
        </select>
        <select value={outcome} onChange={(event) => setFilters({ outcome: event.target.value as RequestOutcome | '' })} aria-label="最终结果" data-primary-filter="true">
          <option value="">全部结果</option>
          <option value="success">成功</option>
          <option value="error">失败</option>
          <option value="canceled">已取消</option>
        </select>
        <select value={upstreamFailuresOnly ? '1' : ''} onChange={(event) => setFilters({ upstreamFailuresOnly: event.target.value === '1' })} aria-label="上游尝试状态" data-primary-filter="true">
          <option value="">全部过程</option>
          <option value="1">包含失败尝试</option>
        </select>
        <label className="search-field request-search">
          <Search size={14} />
          <input value={search} onChange={(event) => setSearch(event.target.value)} placeholder="搜索请求 ID / 模型" aria-label="搜索完整请求" />
        </label>
        <label className="search-field request-token-search" data-advanced-filter="true"><Search size={14} /><input value={tokenSearch} onChange={(event) => setTokenSearch(event.target.value)} placeholder="查找令牌" aria-label="搜索历史令牌" /></label>
        <select value={token} onChange={(event) => setFilters({ authTokenId: event.target.value })} aria-label="完整请求访问令牌" data-advanced-filter="true">
          <option value="">全部令牌</option>
          {token && !tokens.some((item) => String(item.id) === token) && <option value={token}>所选令牌未载入 · #{token}</option>}
          {tokens.map((item) => <option value={item.id} key={item.id}>{authTokenOptionLabel(item)}</option>)}
        </select>
        <select value={clientProtocol} onChange={(event) => setFilters({ clientProtocol: event.target.value })} aria-label="历史客户端协议" data-advanced-filter="true">
          <option value="">全部协议</option>
          {clientProtocol && !routeProtocols.some((item) => item.value === clientProtocol) && <option value={clientProtocol}>无效协议</option>}
          {routeProtocols.map((item) => <option key={item.value} value={item.value}>{item.label}</option>)}
        </select>
        <span className="filter-count request-filter-count">{total} 个请求</span>
        <SavedFilterMenu
          filters={savedFilters}
          open={savedFiltersOpen}
          name={savedFilterName}
          notice={savedFilterNotice}
          currentScope={scope}
          toggle={() => {
            setSavedFiltersOpen((value) => !value)
            setSavedFilterNotice('')
            if (!savedFiltersOpen) setSavedFilters(requestFiltersStore().read())
          }}
          changeName={(value) => { setSavedFilterName(value); setSavedFilterNotice('') }}
          save={() => {
            const result = requestFiltersStore().save(savedFilterName, scope)
            setSavedFilters(result.filters)
            setSavedFilterNotice(result.error || `已保存“${result.filter!.name}”`)
            if (!result.error) setSavedFilterName('')
          }}
          apply={(filter) => {
            setFilters(savedRequestFilterScope(filter))
            setSavedFiltersOpen(false)
            setSavedFilterNotice('')
          }}
          remove={(filter) => {
            const result = requestFiltersStore().remove(filter.id)
            setSavedFilters(result.filters)
            setSavedFilterNotice(result.error || `已删除“${filter.name}”`)
          }}
        />
      </div>
      <div className="request-filter-row request-filter-row--exact">
        <div className="request-model-controls"><form className="request-model-filter" onSubmit={(event) => { event.preventDefault(); setFilters({ model: modelDraft }) }}>
          <input value={modelDraft} onChange={(event) => setModelDraft(event.target.value)} placeholder="完整请求模型（精确匹配）" aria-label="精确请求模型" spellCheck={false} />
          <button type="submit" className="secondary-button">筛选模型</button>
        </form></div>
        <div className="request-filter-actions">
          {hasFilters && <button className="icon-button icon-button--surface" type="button" title="清除筛选" aria-label="清除完整请求筛选" onClick={clearFilters}><RotateCcw size={16} /></button>}
          <button className={`secondary-button request-export-button${exporting ? ' is-cancelling' : ''}`} type="button" aria-busy={exporting} disabled={Boolean(scope.error)} onClick={() => void toggleExport()} title="按当前筛选从第一页起导出全部可导出行；不受当前页码影响">
            {exporting ? <Square size={14} /> : <Download size={15} />}{exporting ? '取消导出' : '导出脱敏日志'}
          </button>
          <button className="icon-button icon-button--surface" type="button" disabled={history.loading || Boolean(scope.error)} onClick={() => { history.refresh(); summary.refresh(); quality.refresh() }} aria-label="刷新完整请求" title={autoRefreshSeconds > 0 ? `已启用自动刷新：每 ${autoRefreshSeconds} 秒` : '刷新完整请求'}><RefreshCw className={refreshing ? 'spin' : undefined} size={16} /></button>
        </div>
      </div>
    </div>
    {exportNotice && <p className="request-export-notice" role="status" aria-live="polite">{exportNotice}</p>}
    {exportError && <p className="inline-error request-export-error" role="alert">请求日志导出失败：{exportError}<button className="text-button" type="button" onClick={() => void toggleExport()}>重试导出</button></p>}

    {tokenSnapshot.error && <p className="inline-error" role="alert">令牌清单读取失败，当前历史范围保持。<button className="text-button" type="button" onClick={tokenSnapshot.refresh}>重试令牌清单</button></p>}
    {!scope.error && <RequestStatsStrip stats={summary.error ? undefined : summary.data} loading={summary.loading} />}
    {summary.error && <div className="request-summary-error" role="alert"><span>请求汇总读取失败：{summary.error}</span><button className="text-button" type="button" onClick={summary.refresh}>重试请求汇总</button></div>}
    {!scope.error && <RequestQualityPanel
      quality={quality.data}
      loading={quality.loading}
      error={quality.error}
      retry={quality.refresh}
      range={range}
      model={model}
      clientProtocol={clientProtocol}
      authTokenId={token}
      applyGroup={(group) => {
        const exact = qualityGroupScope(group)
        setFilters({ model: exact.model || '', clientProtocol: exact.clientProtocol || '' })
      }}
    />}
    {error && history.data && <div className="request-summary-error" role="alert"><span>列表刷新失败，显示上次读取的请求：{error}</span><button className="text-button" type="button" onClick={history.refresh}>重试请求列表</button></div>}
    {scope.error ? <div className="inline-error" role="alert">{scope.error}<button className="secondary-button" type="button" onClick={clearFilters}>清除无效筛选</button></div> : loading ? <LoadingState label="正在加载完整请求" /> : error && !history.data ? <ErrorState message={error} retry={history.refresh} /> : <>
      {requests.length === 0 ? <div className="content-state content-state--empty request-empty">当前筛选条件下暂无已保存请求</div> : (
        <div className="records-panel request-ledger" aria-label="完整请求列表">
          <div className="request-ledger-head" aria-hidden="true">
            <span>渠道 / 请求时间</span>
            <span>模型与协议</span>
            <span>传输与尝试</span>
            <span>耗时</span>
            <span />
          </div>
          {requests.map((request) => {
            const channel = requestChannelObservation(request)
            const process = requestAttemptSummary(request)
            return <button
              className={`request-ledger-row request-ledger-row--${request.outcome}${process.has_failure ? ' request-ledger-row--retry-error' : ''}`}
              type="button"
              key={request.request_id}
              onClick={() => openRequest(request.request_id)}
              aria-label={`查看${channel.label}的请求 ${request.request_id} 详情；${process.label}`}
            >
              <span className="request-ledger-cell request-ledger-result">
                <strong className="request-channel-name" title={channel.title}>{channel.label}</strong>
                <span className="request-ledger-meta"><RequestOutcomeBadge outcome={request.outcome} /> <RequestCacheBadge trace={request} /> <time>{formatTime(request.started_at)}</time></span>
              </span>
              <span className="request-ledger-cell request-model-cell">
                <strong title={request.model}>{request.model || '未记录模型'}</strong>
                <RequestActualModel trace={request} />
                <span title={finalStatusHint(request.final_status)}>{request.client_protocol || '—'} → {finalStatusLabel(request.final_status)}</span>
              </span>
              <span className="request-ledger-cell">
                <strong>{transportLabel(request.transport)}{request.is_streaming ? ' · 流式' : ''}</strong>
                <span>{request.attempt_count} 次尝试 · 上游 {request.upstream_attempt_count} 次{request.truncated ? ' · 明细截断' : ''}</span>
                <RequestAttemptSequence summary={process} truncated={request.truncated} />
              </span>
              <span className="request-ledger-cell request-ledger-timing">
                <strong>{formatSeconds(request.duration)}</strong>
                <span>等待 {formatSeconds(request.wait_duration)}</span>
              </span>
              <span className="request-ledger-open" aria-hidden="true"><ArrowUpRight size={16} /></span>
            </button>
          })}
        </div>
      )}
      <Pagination page={page} pageSize={PAGE_SIZE} total={total} onPage={(page) => setFilters({ page })} />
    </>}

    {requestId && <RequestDetailModal requestId={requestId} close={closeRequest} loader={detailLoader} />}
  </>
}

function SavedFilterMenu({ filters, open, name, notice, currentScope, toggle, changeName, save, apply, remove }: {
  filters: SavedRequestFilter[]
  open: boolean
  name: string
  notice: string
  currentScope: RequestHistoryScope
  toggle: () => void
  changeName: (value: string) => void
  save: () => void
  apply: (filter: SavedRequestFilter) => void
  remove: (filter: SavedRequestFilter) => void
}) {
  return <div className="saved-filter-control">
    <button
      className="secondary-button saved-filter-trigger"
      type="button"
      aria-expanded={open}
      aria-controls="saved-request-filter-menu"
      onClick={toggle}
    >
      <Bookmark size={15} />已保存筛选{filters.length > 0 ? ` ${filters.length}` : ''}
    </button>
    {open && <section
      className="saved-filter-menu"
      id="saved-request-filter-menu"
      aria-label="已保存的请求筛选"
      onKeyDown={(event) => { if (event.key === 'Escape') toggle() }}
    >
      <header><strong>可保存的安全筛选</strong><span>最多 8 条 · 不保存搜索词和秘密</span></header>
      <form onSubmit={(event) => { event.preventDefault(); save() }}>
        <label htmlFor="saved-filter-name">名称</label>
        <div>
          <input
            id="saved-filter-name"
            value={name}
            maxLength={40}
            placeholder="例如：本周失败排查"
            onChange={(event) => changeName(event.target.value)}
            disabled={Boolean(currentScope.error)}
            autoFocus
          />
          <button className="secondary-button" type="submit" disabled={Boolean(currentScope.error)}>保存当前</button>
        </div>
      </form>
      {filters.length > 0 ? <ul>
        {filters.map((filter) => <li key={filter.id}>
          <button className="saved-filter-apply" type="button" onClick={() => apply(filter)}>
            <strong>{filter.name}</strong>
            <span>{savedRequestFilterSummary(filter)}</span>
          </button>
          <button className="icon-button icon-button--surface" type="button" aria-label={`删除已保存筛选 ${filter.name}`} title="删除此筛选" onClick={() => remove(filter)}><Trash2 size={15} /></button>
        </li>)}
      </ul> : <p className="saved-filter-empty">尚未保存筛选。当前范围会继续保留在页面地址中。</p>}
      {notice && <p className={notice.startsWith('已') ? 'saved-filter-notice' : 'inline-error'} role="status">{notice}</p>}
    </section>}
  </div>
}

function RequestAttemptSequence({ summary, truncated }: { summary: ReturnType<typeof requestAttemptSummary>; truncated: boolean }) {
  if (!summary.events.length) {
    return <span className={`request-process-summary${summary.has_failure ? ' request-process-summary--failure' : ''}`} title={summary.title}>
      <span aria-hidden="true">{summary.has_failure ? '!' : '·'}</span>{summary.label}
    </span>
  }
  return <span className={`request-attempt-sequence${summary.has_failure ? ' request-attempt-sequence--failure' : ''}`} title={summary.title} aria-label={`尝试过程：${summary.label}`}>
    {summary.events.map((attempt) => {
      const outcome = attemptOutcomeLabel(attempt.outcome)
      const status = attempt.status_code > 0 ? `HTTP ${attempt.status_code}` : '无 HTTP 状态'
      const label = attempt.upstream ? '上游' : '本地'
      const title = `尝试 #${attempt.number} · ${formatTime(attempt.started_at)} · ${label} ${outcome} · ${status}`
      return <span className={`request-attempt-step request-attempt-step--${attempt.outcome}`} key={`${attempt.number}-${attempt.started_at}`} title={title}>
        <time dateTime={new Date(attempt.started_at > 10_000_000_000 ? attempt.started_at : attempt.started_at * 1000).toISOString()}>{formatAttemptClock(attempt.started_at)}</time>
        <strong>{attempt.status_code > 0 ? attempt.status_code : outcome}</strong>
        <small>{outcome}</small>
      </span>
    })}
    {truncated && <span className="request-attempt-truncated" title="已保存时间线只包含前 128 条事件；摘要计数保留全部尝试">部分</span>}
  </span>
}

function formatAttemptClock(timestamp: number): string {
  const value = timestamp > 10_000_000_000 ? timestamp : timestamp * 1000
  return new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false }).format(new Date(value))
}

function RequestActualModel({ trace }: { trace: RequestTrace }) {
  const observation = requestModelObservation(trace)
  return <span className={`request-actual-model${observation.actualModel ? '' : ' request-actual-model--empty'}`} title={observation.title}>
    {observation.actualModel ? <><small>{observation.label}</small><code>{observation.actualModel}</code></> : observation.label}
  </span>
}

function RequestStatsStrip({ stats, loading }: { stats?: RequestTraceStats; loading: boolean }) {
  return <div className="request-stats-strip" aria-label="完整请求汇总" aria-busy={loading}>
    <RequestStat label="已保存请求" value={stats ? formatNumber(stats.requests) : '—'} detail="当前筛选范围" icon={Database} />
    <RequestStat label="最终成功" value={stats ? formatNumber(stats.successes) : '—'} detail="客户端结果" icon={ShieldCheck} />
    <RequestStat label="最终失败" value={stats ? formatNumber(stats.errors) : '—'} detail="客户端结果" icon={Activity} tone="danger" />
    <RequestStat label="已取消" value={stats ? formatNumber(stats.canceled) : '—'} detail="独立计数，不进入成功率" icon={Clock3} tone="warning" />
    <RequestStat label="客户端成功率" value={stats ? formatRate(clientSuccessRate(stats)) : '—'} detail="成功 ÷（成功 + 失败），取消除外" icon={ListTree} />
    <RequestStat label="上游成功率" value={stats ? formatRate(upstreamSuccessRate(stats)) : '—'} detail={stats ? `${formatNumber(stats.upstream_successes)} / ${formatNumber(stats.upstream_attempts)} 次上游成功` : '按已记录的上游尝试计算'} icon={ArrowUpRight} />
  </div>
}

function RequestStat({ label, value, detail, icon: Icon, tone = 'default' }: {
  label: string
  value: string
  detail: string
  icon: typeof Database
  tone?: 'default' | 'warning' | 'danger'
}) {
  return <article className={`request-stat-card request-stat-card--${tone}`} title={`${label}：${detail}`}>
    <span aria-hidden="true"><Icon size={15} /></span>
    <div><small>{label}</small><strong>{value}</strong></div>
  </article>
}

function RequestQualityPanel({ quality, loading, error, retry, range, model, clientProtocol, authTokenId, applyGroup }: {
  quality?: RequestTraceQuality
  loading: boolean
  error: string
  retry: () => void
  range: RequestHistoryScope['range']
  model: string
  clientProtocol: string
  authTokenId: string
  applyGroup: (group: RequestTraceQualityGroup) => void
}) {
  const [expanded, setExpanded] = useState(false)
  const firstSuccesses = quality ? qualityCount(quality.first_attempt_successes) : 0
  const firstFailures = quality ? qualityCount(quality.first_attempt_failures) : 0
  const firstCanceled = quality ? qualityCount(quality.first_attempt_canceled) : 0
  const firstNoUpstream = quality ? qualityCount(quality.first_attempt_no_upstream) : 0
  const firstDecided = firstSuccesses + firstFailures
  const rate = quality ? firstAttemptRate(quality) : null
  const groups = quality?.groups || []
  const groupLimit = quality && quality.group_limit > 0 ? quality.group_limit : groups.length

  return <section className="request-quality-panel" aria-label="请求质量分析" aria-busy={loading}>
    <header className="request-quality-head">
      <div className="request-quality-heading">
        <span aria-hidden="true"><Activity size={17} /></span>
        <div>
          <h3>请求质量<HelpTip label="请求质量口径" text={`首试成功率只在成功或失败已决样本上计算；质量样本不足时显示 —，不会把未知记录显示成确认 100% 健康。旧记录缺少质量标量时单列未知，不进入任何成功率、错误分类或分位数。首试取消 ${formatNumber(firstCanceled)} 次、首试零上游 ${formatNumber(firstNoUpstream)} 次。`} /></h3>
          <p>{quality ? qualityCoverageLabel(quality) : loading ? '正在读取请求质量证据' : '质量数据暂不可用'}</p>
          {!expanded && quality && <span className="request-quality-summary">首试 {formatQualityRate(rate)} · 救回 {formatNumber(quality.recovered_requests)} · 最终失败 {formatNumber(quality.final_errors)}</span>}
        </div>
      </div>
      <div className="request-quality-actions">
        <a className="secondary-button" href={qualityUpstreamLogsHref(range, model, authTokenId)}>
          同范围上游日志 <ArrowUpRight size={14} />
        </a>
        <button
          className="icon-button icon-button--surface request-quality-toggle"
          type="button"
          aria-expanded={expanded}
          aria-controls="request-quality-details"
          aria-label={expanded ? '收起请求质量详情' : '展开请求质量详情'}
          title={expanded ? '收起请求质量详情' : '展开请求质量详情'}
          onClick={() => setExpanded((value) => !value)}
        >
          <ChevronDown className={expanded ? 'is-expanded' : undefined} size={17} aria-hidden="true" />
        </button>
      </div>
    </header>

    <ReadFeedback
      label="请求质量"
      read={{ data: quality, loading, error, refresh: retry }}
      retryLabel="重试请求质量"
      showLoading={false}
      busyLabel="正在重试质量读取。"
    />

    <div id="request-quality-details" className={`request-quality-details${expanded ? ' is-expanded' : ''}`}>
    {!quality ? loading ? <div className="request-quality-loading" role="status"><RefreshCw className="spin" size={15} />正在聚合首试、救回、错误分类与延迟分位数</div> : null : <>
      <div className="request-quality-metrics">
        <QualityMetric
          label="首试成功"
          value={formatQualityRate(rate)}
          detail={firstDecided > 0
            ? `${formatNumber(firstSuccesses)} 成功 · ${formatNumber(firstFailures)} 失败`
            : '没有已决首试样本'}
          tone={rate === null ? 'unknown' : rate >= 0.8 ? 'default' : 'warning'}
        />
        <QualityMetric label="故障救回" value={formatNumber(quality.recovered_requests)} detail="首试失败后最终成功" />
        <QualityMetric label="最终失败" value={formatNumber(quality.final_errors)} detail={`${formatNumber(quality.final_successes)} 个最终成功`} tone={quality.final_errors > 0 ? 'danger' : 'default'} />
        <QualityMetric label="最终取消" value={formatNumber(quality.final_canceled)} detail="独立计数，不进入成功率" tone={quality.final_canceled > 0 ? 'warning' : 'default'} />
        <QualityMetric label="上游 401 / 429 / 超时" value={`${formatNumber(quality.upstream_401)} / ${formatNumber(quality.upstream_429)} / ${formatNumber(quality.upstream_timeouts)}`} detail="尝试维度，可跨请求重复计数" tone={quality.upstream_401 + quality.upstream_429 + quality.upstream_timeouts > 0 ? 'danger' : 'default'} />
        <QualityMetric label="缓存命中 / 零上游" value={`${formatNumber(quality.cache_hits)} / ${formatNumber(quality.no_upstream_requests)}`} detail="本地完成，不虚构上游 TTFB" />
      </div>

      {quality.unknown_requests > 0 && <p className="request-quality-legacy-note">
        旧记录缺少质量标量，已排除在成功率、错误分类与分位数之外。
      </p>}

      <div className="request-quality-latency-heading">
        <span><Clock3 size={14} aria-hidden="true" />成功请求延迟分位数</span>
        <HelpTip label="延迟分位数口径" text={`按最近成功样本计算，每类最多 ${formatNumber(Math.max(0, quality.latency.sample_limit))} 个样本；TTFB 与 TTFT 不互相替代。`} />
      </div>
      <div className="request-quality-latency" aria-label="成功请求延迟分位数">
        <QualityLatencyCard label="成功总时延" latency={quality.latency.success_duration} hint="最终客户端成功请求从开始到完成" />
        <QualityLatencyCard label="上游 TTFB" latency={quality.latency.upstream_ttfb} hint="最终成功上游尝试的首个响应体或流事件" />
        <QualityLatencyCard label="客户端 TTFT" latency={quality.latency.client_ttft} hint="网关写出首个非空响应体或事件的耗时" />
      </div>
      {quality.latency.truncated && <p className="request-quality-truncated" role="note">
        当前窗口超过每类 {formatNumber(Math.max(0, quality.latency.sample_limit))} 个样本上限，分位数已按最近成功样本截断。
      </p>}

      <section className="request-quality-groups" aria-label="模型与协议质量组">
        <header>
          <div><ListTree size={16} /><h4>模型 × 协议质量组</h4></div>
          <span>{formatNumber(groups.length)} / {formatNumber(groupLimit)} 组{quality.groups_truncated ? ' · 已截断' : ''}</span>
        </header>
        {groups.length > 0 ? <div className="request-quality-group-scroll">
          <table>
            <caption className="visually-hidden">按精确模型和客户端协议聚合的请求质量，可选择一组回到当前时间范围的请求</caption>
            <thead>
              <tr>
                <th scope="col">模型 × 协议</th>
                <th scope="col">请求 / 已知</th>
                <th scope="col">首试成功</th>
                <th scope="col">救回</th>
                <th scope="col">最终失败 / 取消</th>
                <th scope="col">401 / 429 / 超时</th>
                <th scope="col">总时延 P50</th>
                <th scope="col">TTFB P50</th>
                <th scope="col">TTFT P50</th>
              </tr>
            </thead>
            <tbody>
              {groups.map((group) => {
                const groupScope = qualityGroupScope(group)
                const filterable = Boolean(groupScope.model || groupScope.clientProtocol)
                const active = filterable && model === group.model && clientProtocol === group.client_protocol
                const groupFirstSuccesses = qualityCount(group.first_attempt_successes)
                const groupFirstFailures = qualityCount(group.first_attempt_failures)
                const groupFirstDecided = groupFirstSuccesses + groupFirstFailures
                return <tr key={`${group.model}\u0000${group.client_protocol}`} className={active ? 'is-active' : undefined}>
                  <th scope="row">
                    <button
                      className="request-quality-group-filter"
                      type="button"
                      disabled={!filterable}
                      aria-pressed={active}
                      aria-label={filterable ? `筛选质量组：${qualityGroupLabel(group)}` : `${qualityGroupLabel(group)}缺少可精确筛选的模型或协议`}
                      title={filterable ? '将这一组的精确模型与协议应用到当前时间范围' : '组缺少可精确筛选的模型或协议'}
                      onClick={() => applyGroup(group)}
                    >
                      <strong>{qualityGroupLabel(group)}</strong>
                      <span>{filterable ? active ? '当前范围 · 点击保持' : '筛选此组' : '无精确筛选身份'}</span>
                    </button>
                  </th>
                  <td><strong>{formatNumber(group.requests)}</strong><small>{formatNumber(group.known_requests)} 已知</small></td>
                  <td><strong>{formatQualityRate(firstAttemptRate(group))}</strong><small>{formatNumber(groupFirstSuccesses)} / {formatNumber(groupFirstDecided)} 已决</small></td>
                  <td><strong>{formatNumber(group.recovered_requests)}</strong><small>最终成功</small></td>
                  <td><strong>{formatNumber(group.final_errors)}</strong><small>{formatNumber(group.final_canceled)} 取消</small></td>
                  <td><strong>{formatNumber(group.upstream_401)} / {formatNumber(group.upstream_429)} / {formatNumber(group.upstream_timeouts)}</strong><small>尝试计数</small></td>
                  <td><strong>{formatQualityLatency(group.latency.success_duration.p50)}</strong><small>{formatNumber(group.latency.success_duration.samples)} 样本</small></td>
                  <td><strong>{formatQualityLatency(group.latency.upstream_ttfb.p50)}</strong><small>{formatNumber(group.latency.upstream_ttfb.samples)} 样本</small></td>
                  <td><strong>{formatQualityLatency(group.latency.client_ttft.p50)}</strong><small>{formatNumber(group.latency.client_ttft.samples)} 样本</small></td>
                </tr>
              })}
            </tbody>
          </table>
        </div> : <div className="request-quality-group-empty">
          <ListTree size={17} />
          <div><strong>{quality.requests > 0 ? '当前范围没有可分组的新质量记录' : '当前范围尚无请求样本'}</strong><span>{quality.unknown_requests > 0 ? '旧记录质量未知，不能用模型名或最终结果反推首试与延迟。' : '质量组只由已保存的请求摘要生成。'}</span></div>
        </div>}
        {quality.groups_truncated && <p className="request-quality-truncated" role="note">质量组超过 {formatNumber(groupLimit)} 个，仅显示前 {formatNumber(groups.length)} 组；请缩小时间或模型范围后重试。</p>}
      </section>
    </>}
    </div>
  </section>
}

function QualityMetric({ label, value, detail, tone = 'default' }: {
  label: string
  value: string
  detail: string
  tone?: 'default' | 'warning' | 'danger' | 'unknown'
}) {
  return <article className={`request-quality-metric request-quality-metric--${tone}`} title={`${label}：${detail}`}>
    <small>{label}</small>
    <strong>{value}</strong>
    <span>{detail}</span>
  </article>
}

function QualityLatencyCard({ label, latency, hint }: {
  label: string
  latency: RequestTracePercentiles
  hint: string
}) {
  return <article className="request-quality-latency-card" title={`${label}：${hint}`}>
    <header><strong>{label}</strong><span>{formatNumber(latency.samples)} 样本</span></header>
    <div>
      <span><small>P50</small><strong>{formatQualityLatency(latency.p50)}</strong></span>
      <span><small>P90</small><strong>{formatQualityLatency(latency.p90)}</strong></span>
      <span><small>P95</small><strong>{formatQualityLatency(latency.p95)}</strong></span>
    </div>
  </article>
}

function qualityCount(value: number): number {
  return Number.isSafeInteger(value) && value > 0 ? value : 0
}

function RequestDetailModal({ requestId, close, loader }: {
  requestId: string
  close: () => void
  loader: ReturnType<typeof createRequestTraceLoader>
}) {
  const initialDetail = () => {
    const trace = loader.peek(requestId) || null
    return { requestId, trace, loading: !trace, error: '', pending: false }
  }
  const [detail, setDetail] = useState(initialDetail)
  // Scope during render as well as in the effect: old detail must never flash
  // under the next ID, while a cached detail should render on the first frame.
  const { trace, loading, error, pending } = detail.requestId === requestId ? detail : initialDetail()
  const [retryKey, setRetryKey] = useState(0)
  const [copied, setCopied] = useState(false)
  const cacheDiagnostic = trace ? requestCacheHistoryDiagnostic(trace) : null
  const modelObservation = trace ? requestModelObservation(trace) : null
  const channelObservation = trace ? requestChannelObservation(trace) : null

  useEffect(() => {
    const saved = loader.peek(requestId) || null
    setDetail({ requestId, trace: saved, loading: !saved, error: '', pending: false })
    if (saved) return
    const controller = new AbortController()
    void loader.load(requestId, controller.signal)
      .then((result) => {
        if (!controller.signal.aborted) setDetail({ requestId, trace: result, loading: false, error: '', pending: false })
      })
      .catch((reason) => {
        if (!controller.signal.aborted) {
          const awaitingTrace = reason instanceof RequestTracePendingError
          setDetail({ requestId, trace: null, loading: false, pending: awaitingTrace,
            error: awaitingTrace ? '' : reason instanceof Error ? reason.message : '请求详情加载失败' })
        }
      })
    return () => controller.abort()
  }, [loader, requestId, retryKey])

  useEffect(() => setCopied(false), [requestId])

  const copyDiagnostic = async () => {
    if (!trace) return
    const text = JSON.stringify(buildRequestDiagnostic(trace), null, 2)
    const fallbackCopy = () => {
      const textarea = document.createElement('textarea')
      textarea.value = text
      textarea.setAttribute('readonly', 'true')
      textarea.style.position = 'fixed'
      textarea.style.opacity = '0'
      document.body.appendChild(textarea)
      textarea.select()
      const copiedByFallback = document.execCommand('copy')
      textarea.remove()
      if (!copiedByFallback) throw new Error('clipboard unavailable')
    }
    try {
      if (navigator.clipboard?.writeText) {
        try { await navigator.clipboard.writeText(text) }
        catch { fallbackCopy() }
      } else fallbackCopy()
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1600)
    } catch {
      setCopied(false)
    }
  }

  return <Modal title="完整请求" id={requestId} close={close} wide>
    <div className="request-detail">
      {loading ? <div className="request-detail-state"><LoadingState label="正在加载请求时间线" /></div> : pending ? (
        <div className="request-detail-state request-detail-pending" role="status">
          <Clock3 size={22} />
          <strong>请求记录尚未就绪</strong>
          <span>已自动检查，请求仍在执行或记录尚未保存，请稍后重新检查</span>
          <button className="secondary-button" type="button" onClick={() => setRetryKey((value) => value + 1)}><RefreshCw size={15} />重新检查</button>
        </div>
      ) : error ? (
        <div className="request-detail-state"><ErrorState message={error} retry={() => setRetryKey((value) => value + 1)} /></div>
      ) : trace ? (
        <>
          <header className="request-detail-hero">
            <div>
              <span className={`request-outcome-mark request-outcome-mark--${trace.outcome}`}><RequestOutcomeBadge outcome={trace.outcome} /></span>
              <strong>{trace.model || '未记录模型'}</strong>
              <code>{trace.request_id}</code>
            </div>
            <button className="secondary-button request-copy-diagnostic" type="button" onClick={() => void copyDiagnostic()}>
              {copied ? <Check size={15} /> : <Copy size={15} />}{copied ? '已复制' : '复制诊断 JSON'}
            </button>
          </header>

          {modelObservation && <div className="request-detail-actual-model" title={modelObservation.title}>
            <span>{modelObservation.label}</span><code>{modelObservation.actualModel || '—'}</code>
          </div>}
          <div className="request-detail-facts">
            {channelObservation && <span className="request-detail-channel" title={channelObservation.title}><small>实际渠道</small><strong>{channelObservation.label}</strong></span>}
            <RequestFact label="开始时间" value={formatTime(trace.started_at)} />
            <RequestFact label="最终状态" value={finalStatusLabel(trace.final_status)} title={finalStatusHint(trace.final_status)} />
            <RequestFact label="客户端协议" value={trace.client_protocol || '—'} />
            <RequestFact label="传输" value={`${transportLabel(trace.transport)}${trace.is_streaming ? ' · 流式' : ' · 非流式'}`} />
            <RequestFact label="总耗时" value={formatSeconds(trace.duration)} />
            <RequestFact label="全局等待" value={formatSeconds(trace.wait_duration)} />
            {cacheDiagnostic && <RequestFact label="请求缓存" value={cacheDiagnostic.label} title={cacheDiagnostic.reasonLabel} />}
          </div>

          {trace.outcome === 'canceled' && <div className="request-detail-alert request-detail-alert--warning"><Clock3 size={16} /><div><strong>客户端已取消</strong><span>取消独立计数，不进入客户端成功率分母。</span></div></div>}
          {cacheDiagnostic && <div className={`request-cache-diagnostic request-cache-diagnostic--${cacheDiagnostic.status}`} role="note">
            <span aria-hidden="true"><Database size={17} /></span>
            <div><strong>{cacheDiagnostic.label} · {cacheDiagnostic.reasonLabel}</strong><p>{cacheDiagnostic.explanation}</p></div>
          </div>}
          {trace.truncated && <div className="request-detail-alert"><ListTree size={16} /><div><strong>时间线已截断</strong><span>仅保存前 128 条事件；下方计数仍反映全部真实尝试。</span></div></div>}

          <section className="request-timeline-section">
            <header>
              <div><ListTree size={17} /><h3>尝试时间线</h3></div>
              <span>{trace.attempt_count} 次尝试 · {trace.upstream_attempt_count} 次已发上游 · {trace.upstream_success_count} 次上游成功</span>
            </header>
            {trace.attempts?.length ? <RequestTimeline trace={trace} /> : <div className="request-timeline-empty"><Activity size={18} /><div><strong>{cacheDiagnostic?.status === 'hit' ? '缓存命中，未执行上游尝试' : '没有可用的时间线事件'}</strong><span>{cacheDiagnostic?.status === 'hit' ? '命中请求复用已保存响应，空白上游时间线是预期结果。' : '不根据空白明细推断成功；最终结果以上方保存的请求摘要为准。'}</span></div></div>}
          </section>
        </>
      ) : null}
    </div>
  </Modal>
}

function RequestTimeline({ trace }: { trace: RequestTrace }) {
  const timeline = buildRequestTimeline(trace)
  return <ol className="request-timeline">
    {timeline.map((entry, index) => <RequestTimelineEvent
      attempt={entry.attempt}
      offsetSeconds={entry.offset_seconds}
      gapSeconds={entry.gap_seconds}
      first={index === 0}
      key={`${entry.attempt.number}-${entry.attempt.started_at}`}
    />)}
  </ol>
}

function RequestTimelineEvent({ attempt, offsetSeconds, gapSeconds, first }: {
  attempt: RequestAttempt
  offsetSeconds: number
  gapSeconds: number | null
  first: boolean
}) {
  return <li className={`request-timeline-event request-timeline-event--${attempt.outcome}`}>
    <span className="request-timeline-marker" aria-hidden="true">{attempt.number}</span>
    <article>
      <header>
        <div>
          <strong>尝试 #{attempt.number}</strong>
          <span>{first ? `请求开始后 ${formatSeconds(offsetSeconds)}` : `距上次结束 ${formatSeconds(gapSeconds ?? 0)}`}</span>
        </div>
        <AttemptOutcomeBadge outcome={attempt.outcome} />
      </header>
      <div className="request-timeline-route">
        <span><strong>{attemptChannelLabel(attempt)}</strong><small>{attemptCredentialLabel(attempt)}</small></span>
        <span><strong>{attemptModelLabel(attempt)}</strong><small>{attempt.upstream_protocol || '—'} · {transportLabel(attempt.transport)}</small></span>
        <span><strong>{attempt.status_code ? finalStatusLabel(attempt.status_code) : '无 HTTP 状态'}</strong><small>{attempt.upstream ? '已发往上游' : '未发往上游'} · {attemptCommitmentLabel(attempt)}</small></span>
        <span><strong>{formatSeconds(attempt.duration)}</strong><small>首字 {formatSeconds(attempt.first_byte_time)}</small></span>
      </div>
      <div className="request-timeline-signals">
        {attempt.endpoint && <code title={attempt.endpoint}>{attempt.endpoint}</code>}
        {attempt.reason && <span title={`固定原因码：${attempt.reason}`}>原因 <code>{reasonLabel(attempt.reason)}</code></span>}
        {attempt.retry && attempt.retry !== 'none' && <span title={`重试策略码：${attempt.retry}`}>重试 <code>{retryLabel(attempt.retry)}</code></span>}
        {attempt.cooldown && attempt.cooldown !== 'none' && <span title={`冷却策略码：${attempt.cooldown}`}>冷却 <code>{cooldownLabel(attempt.cooldown)}</code>{attempt.cooldown_until ? ` 至 ${formatTime(attempt.cooldown_until)}` : ''}</span>}
      </div>
    </article>
  </li>
}

function RequestFact({ label, value, title }: { label: string; value: string; title?: string }) {
  return <span title={title}><small>{label}</small><strong>{value}</strong></span>
}

function RequestOutcomeBadge({ outcome }: { outcome: RequestOutcome }) {
  return <span className={`status-badge ${outcome === 'success' ? 'status-badge--success' : outcome === 'canceled' ? 'status-badge--warning' : 'status-badge--danger'}`}>{outcomeLabel(outcome)}</span>
}

function RequestCacheBadge({ trace }: { trace: RequestTrace }) {
  const diagnostic = requestCacheHistoryDiagnostic(trace)
  if (!diagnostic) return null
  return <span className={`request-cache-badge request-cache-badge--${diagnostic.status}`} title={diagnostic.reasonLabel}>{diagnostic.label}</span>
}

function AttemptOutcomeBadge({ outcome }: { outcome: RequestAttemptOutcome }) {
  const tone = outcome === 'success' ? 'success' : outcome === 'canceled' || outcome === 'capability' || outcome === 'skipped' ? 'warning' : 'danger'
  return <span className={`status-badge status-badge--${tone}`}>{attemptOutcomeLabel(outcome)}</span>
}

function outcomeLabel(outcome: RequestOutcome): string {
  if (outcome === 'success') return '成功'
  if (outcome === 'canceled') return '已取消'
  return '失败'
}

function attemptOutcomeLabel(outcome: RequestAttemptOutcome): string {
  if (outcome === 'success') return '成功'
  if (outcome === 'canceled') return '已取消'
  if (outcome === 'capability') return '能力探测'
  if (outcome === 'skipped') return '已跳过'
  return '失败'
}

function transportLabel(transport: string): string {
  return transport === 'websocket' ? 'WebSocket' : transport === 'http' ? 'HTTP' : transport || '—'
}

function authTokenOptionLabel(token: AuthToken): string {
  const name = token.description?.trim() || token.token_hint?.trim() || `令牌 #${token.id}`
  return `${name} · #${token.id}`
}

function formatSeconds(value: number): string {
  if (!Number.isFinite(value) || value < 0) return '—'
  return `${value.toFixed(value >= 10 ? 1 : 2)}s`
}
