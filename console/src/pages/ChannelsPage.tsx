import { useResourceListNavigation } from './useResourceListNavigation'
import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import { Check, ClipboardPaste, Copy, FileSearch, FileUp, FlaskConical, GitCompareArrows, GitFork, Layers3, Pencil, Plus, Power, RefreshCw, Route, Search, Settings2, Sparkles, Trash2, X } from 'lucide-react'
import { APIRequestError, createChannel, deleteChannel, deleteChannels, fetchChannelModelsPreview, fetchOAuthUsage, getAuthTokens, getChannelEditor, getChannelRouteDiagnostics, getChannels, importOAuthCredentials, peekChannels, restoreChannelSiteSync, setChannelsEnabled, updateChannel, updateChannelPriority } from '../api'
import type { AuthToken, Channel, ChannelBodyRuleAction, ChannelEditorSnapshot, ChannelHeaderRuleAction, ChannelModel, ChannelMutation, ChannelRequestRules, ChannelRouteDiagnostic, ChannelURL, OAuthUsageSummary } from '../types'
import { EmptyState, ErrorState, LoadingState, OperationNotice, PageHeader, Pagination } from './shared'
import { Link, useLocation, useNavigate } from 'react-router-dom'
import { Modal, siteErrorMessage, StatusBadge } from './siteShared'
import ChannelKeysModal from './ChannelKeysModal'
import ChannelOAuthRecoveryPanel from './ChannelOAuthRecoveryPanel'
import useOAuthEditorDraft from './useOAuthEditorDraft'
import { parseChannelKeyBatch } from './channelKeyBatch'
import HelpTip from '../components/HelpTip'
import useReadSnapshot from '../components/useReadSnapshot'
import { attemptStateLabel, boundedRouteText, healthObservationLabel, modelRouteURL, repeatedScopeParameter, routeWarningLabel, stickyForwardLabel, validObjectId, validRouteQuery, validRouteText, weightReferenceLabel, type ModelRouteScope } from './modelRoutes'
import { channelDiagnosisCloseURL, channelDiagnosisURL, channelDiagnosticState, channelEditorTarget, readChannelDiagnosis } from './routeNavigation'
import './channelRoutingPresentation.css'
import './resourceListRefinement.css'
import SourceMenu from '../components/SourceMenu'
import { SiteTaskNotice, useSiteTaskCompletion } from './SiteTaskProgress'
import SiteSyncPreviewModal from './SiteSyncPreviewModal'
import ResourceDetails, { DetailList, DetailURL, detailDate } from './ResourceDetails'
import { browserImportId } from '../browserImportTypes'
import { applyPageSelection, countSelected, withoutSelectedIDs } from './channelSelection'
import { batchNoticeTone, countBatchOutcomes, type NoticeTone } from './batchOutcome'
import { beginChannelRead, channelReadKey, channelReadView, settleChannelRead, setChannelEnabledSnapshot, updateChannelRead, type ChannelReadState } from './channelReadSnapshot'
import { channelConflictFieldLabels, parseChannelConfigConflict, type ChannelConfigConflict } from './configConflict'

const routeDiagnosticProtocols = [
  { value: 'openai', label: 'OpenAI' },
  { value: 'anthropic', label: 'Anthropic' },
  { value: 'codex', label: 'Codex' },
  { value: 'gemini', label: 'Gemini' },
]

export default function ChannelsPage() {
  const taskCompletion = useSiteTaskCompletion('model_refresh')
  const location = useLocation()
  const navigate = useNavigate()
  const query = useMemo(() => new URLSearchParams(location.search), [location.search])
  const diagnosis = useMemo(() => readChannelDiagnosis(location.search), [location.search])
  const querySearch = query.get('search') || ''
  const focusChannelValue = query.get('focus_channel_id') || ''
  const focusChannelInvalid = query.has('focus_channel_id') && (!validObjectId(focusChannelValue) || !validRouteQuery(location.search) || repeatedScopeParameter(query))
  const focusChannelID = channelEditorTarget(location.search)
  const syncAccountID = /^\d+$/u.test(query.get('sync_account_id') || '') ? browserImportId(Number(query.get('sync_account_id'))) : 0
  const navigation = useResourceListNavigation('channels', { search: querySearch, status: 'all', source: 'all', sort: 'priority', page: 1, pageSize: 50 }, query.has('search') ? { search: querySearch, page: 1 } : {})
  const { page, pageSize, search, status, source, sort } = navigation.view
  const setPage = useCallback((value: number) => navigation.setView((view) => view.page === value ? view : ({ ...view, page: value })), [navigation.setView])
  const setPageSize = (value: number) => navigation.setView((view) => ({ ...view, pageSize: value, page: 1 }))
  const [searchDraft, setSearchDraft] = useState(search)
  const setSearch = useCallback((value: string) => navigation.setView((view) => ({ ...view, search: value, page: 1 })), [navigation.setView])
  const setStatus = (value: string) => navigation.setView((view) => ({ ...view, status: value, page: 1 }))
  const setSource = (value: string) => navigation.setView((view) => ({ ...view, source: value, page: 1 }))
  const setSort = (value: string) => navigation.setView((view) => ({ ...view, sort: value, page: 1 }))
  const filters = useMemo(() => ({ search, status, source, sort, limit: pageSize, offset: (page - 1) * pageSize }), [page, pageSize, search, sort, source, status])
  const readKey = channelReadKey(filters)
  const activeScope = useRef(readKey)
  activeScope.current = readKey
  const [readState, setReadState] = useState<ChannelReadState>(() => {
    const cached = peekChannels(filters)
    return { key: readKey, generation: 0, data: cached, loading: !cached, error: '' }
  })
  const visibleKey = searchDraft.trim() === search ? readKey : JSON.stringify([readKey, 'draft', searchDraft.trim()])
  const snapshot = channelReadView(readState, visibleKey)
  const channels = snapshot.data?.data || []
  const total = snapshot.data?.count || 0
  const enabledTotal = snapshot.data?.enabled_count
  const readReady = Boolean(snapshot.data)
  const loading = snapshot.loading && !readReady
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [noticeTone, setNoticeTone] = useState<NoticeTone>('success')
  const [busyId, setBusyId] = useState<number | null>(null)
  const [copyBusyId, setCopyBusyId] = useState<number | null>(null)
  const [selected, setSelected] = useState<Set<number>>(new Set())
  const [batchBusy, setBatchBusy] = useState(false)
	const [editing, setEditing] = useState<number | 'new' | null>(null)
	const [keyHealthChannel, setKeyHealthChannel] = useState<number | null>(null)
  const [sourceMenuOpen, setSourceMenuOpen] = useState(false)
  const [details, setDetails] = useState<Channel | null>(null)
  const [syncOpen, setSyncOpen] = useState(false)
  const [syncSeed, setSyncSeed] = useState(0)
  const [refreshing, setRefreshing] = useState(false)
  const importInput = useRef<HTMLInputElement>(null)
  const focusedChannelRef = useRef('')
  const activeRead = useRef<{ controller: AbortController; timer: number } | null>(null)
  const loadSequence = useRef(0)
  useEffect(() => { if (syncAccountID) { setSyncSeed(syncAccountID); setSyncOpen(true) } }, [syncAccountID])

  // Every read and mutation refresh belongs to its complete scope. A scope
  // projection hides old rows during render, before effects begin the next read.
  const load = useCallback(async (signal?: AbortSignal, options: { silent?: boolean; force?: boolean; discard?: boolean } = {}) => {
    if (signal?.aborted || activeScope.current !== readKey) return
    const sequence = ++loadSequence.current
    if (activeRead.current) {
      window.clearTimeout(activeRead.current.timer)
      activeRead.current.controller.abort()
    }
    const controller = new AbortController()
    const aborted = () => controller.abort()
    signal?.addEventListener('abort', aborted, { once: true })
    setReadState((current) => beginChannelRead(options.discard ? { ...current, key: '', data: undefined } : current, readKey, sequence, options.discard ? undefined : peekChannels(filters)))
    setError('')
    const timer = window.setTimeout(() => {
      if (sequence === loadSequence.current && activeScope.current === readKey) {
        setReadState((current) => settleChannelRead(current, readKey, sequence, undefined, '读取超过 12 秒，请重试当前范围。'))
      }
      controller.abort()
    }, 12_000)
    activeRead.current = { controller, timer }
    try {
      const result = await getChannels(filters, controller.signal, { force: options.force })
      if (!controller.signal.aborted && sequence === loadSequence.current && activeScope.current === readKey) {
        setReadState((current) => settleChannelRead(current, readKey, sequence, result))
      }
    } catch (reason) {
      if (!controller.signal.aborted && sequence === loadSequence.current && activeScope.current === readKey) {
        setReadState((current) => settleChannelRead(current, readKey, sequence, undefined, reason instanceof Error ? reason.message : '渠道加载失败'))
      }
    } finally {
      window.clearTimeout(timer)
      signal?.removeEventListener('abort', aborted)
      if (activeRead.current?.controller === controller) activeRead.current = null
    }
  }, [filters, readKey])
  const latestLoad = useRef(load)
  latestLoad.current = load
  // A write invalidates reads started before its acknowledgement, including
  // those now observed under a different filter. Reconfirm the current scope.
  const reloadAfterWrite = useCallback((discard = true) => latestLoad.current(undefined, { force: true, discard }), [])

  useEffect(() => () => {
    if (activeRead.current) {
      window.clearTimeout(activeRead.current.timer)
      activeRead.current.controller.abort()
    }
  }, [])
  useEffect(() => { setSelected(new Set()) }, [search, source, status])

  useEffect(() => {
    const controller = new AbortController()
    void load(controller.signal)
    return () => controller.abort()
  }, [load])
  useEffect(() => {
    if (!taskCompletion) return
    const controller = new AbortController()
    const timer = setTimeout(() => void load(controller.signal, { silent: true, force: true }), 100)
    return () => { clearTimeout(timer); controller.abort() }
  }, [taskCompletion, load])

  // 分页在服务端，删完末页整页后 offset 会越界，请求返回 0 行，
  // 页面显示「没有匹配的渠道」而汇总仍写着渠道总数。回退到最后一个有效页。
  useEffect(() => {
    if (!readReady) return
    const pages = Math.max(1, Math.ceil(total / pageSize))
    if (page > pages) setPage(pages)
  }, [page, pageSize, readReady, total])

  useEffect(() => { setSearchDraft(search) }, [navigation.entryKey])
  useEffect(() => { if (readReady) return navigation.restore() }, [readReady, navigation.restore])
  useEffect(() => {
    const nextSearch = searchDraft.trim()
    if (nextSearch === search) return
    const timer = window.setTimeout(() => {
      setPage(1)
      setSearch(nextSearch)
    }, 250)
    return () => window.clearTimeout(timer)
  }, [search, searchDraft])
  useEffect(() => {
    if (diagnosis.requested) { setEditing(null); return }
    if (!focusChannelID) { setEditing(null); return }
    const identity = `${navigation.entryKey}:${focusChannelID}`
    if (focusedChannelRef.current === identity) return
    focusedChannelRef.current = identity
    setEditing(navigation.intentConsumed(`channel-editor:${focusChannelID}`) ? null : focusChannelID)
  }, [diagnosis.requested, focusChannelID, navigation.entryKey, navigation.intentConsumed])
  useEffect(() => {
    if (editing) setSourceMenuOpen(false)
  }, [editing])

  const closeEditor = () => {
    if (typeof editing === 'number' && editing === focusChannelID) navigation.consumeIntent(`channel-editor:${editing}`)
    setEditing(null)
  }

  const summary = useMemo(() => ({
    enabled: channels.filter((item) => item.enabled).length,
    cooldown: channels.filter(isCooling).length,
    models: channels.reduce((sum, item) => sum + item.models.filter((model) => !model.disabled).length, 0),
  }), [channels])

  const toggleChannel = async (channel: Channel) => {
    setBusyId(channel.id)
    setError('')
    try {
      await setChannelsEnabled([channel.id], !channel.enabled)
      setSelected((current) => withoutSelectedIDs(current, [channel.id]))
      setReadState((current) => updateChannelRead(current, readKey, (result) => setChannelEnabledSnapshot(result, channel.id, !channel.enabled, status)))
      await reloadAfterWrite(activeScope.current !== readKey)
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : '渠道状态更新失败')
    } finally {
      setBusyId(null)
    }
  }

  const removeChannel = async (channel: Channel) => {
    if (!window.confirm(`删除渠道"${channel.name}"？该渠道将立即退出路由。`)) return
    setBusyId(channel.id); setError('')
    try {
      await deleteChannel(channel.id)
      setSelected((current) => withoutSelectedIDs(current, [channel.id]))
      await reloadAfterWrite()
    }
    catch (reason) { setError(reason instanceof Error ? reason.message : '渠道删除失败') }
    finally { setBusyId(null) }
  }

  const toggleSelected = (id: number) => setSelected((current) => {
    if (!readReady || batchBusy || !channels.some((item) => item.id === id)) return current
    const next = new Set(current)
    if (next.has(id)) next.delete(id); else next.add(id)
    return next
  })
  const allPageSelected = channels.length > 0 && channels.every((channel) => selected.has(channel.id))
  const pageSelectedCount = countSelected(selected, channels.map((channel) => channel.id))
  const toggleAllPage = () => setSelected((current) => {
    if (!readReady || batchBusy) return current
    const allSelected = channels.length > 0 && channels.every((channel) => current.has(channel.id))
    return applyPageSelection(current, channels.map((channel) => channel.id), !allSelected)
  })

  const runBatch = async (action: 'enable' | 'disable' | 'delete') => {
    const ids = [...selected]
    if (!ids.length || !readReady || batchBusy) return
    if (action === 'delete' && !window.confirm(`删除选中的 ${ids.length} 个渠道？这些渠道将立即退出路由。`)) return
    setBatchBusy(true); setError(''); setNotice('')
    try {
      if (action === 'delete') await deleteChannels(ids)
      else await setChannelsEnabled(ids, action === 'enable')
      setNotice(action === 'delete' ? `已删除 ${ids.length} 个渠道` : `已${action === 'enable' ? '启用' : '禁用'} ${ids.length} 个渠道`)
      setNoticeTone('success')
      setSelected(new Set())
      await reloadAfterWrite()
    } catch (reason) { setError(reason instanceof Error ? reason.message : '批量操作失败') }
    finally { setBatchBusy(false) }
  }

  const copyChannel = async (channel: Channel) => {
    if (channel.auth_type !== 'api_key' || copyBusyId !== null) return
    setCopyBusyId(channel.id); setError(''); setNotice('')
    try {
      const snapshot = await getChannelEditor(channel.id)
      if (!snapshot?.channel || snapshot.channel.id !== channel.id || snapshot.channel.auth_type !== 'api_key' || !Array.isArray(snapshot.keys)) {
        throw new Error('渠道详情读取不完整，未执行复制。请刷新列表后重试。')
      }
      const payload = snapshotToMutation(snapshot, `${channel.name} 副本`)
      const created = await createChannel(payload)
      if (!created?.id || !created.name) throw new Error('渠道已提交，但返回的新渠道信息不完整。请刷新列表确认结果。')
      setNotice(`已创建渠道副本“${created.name}”，复用了源渠道 API Key 和配置`)
      setNoticeTone('success')
      const listScopeChanges = source !== 'manual' || status === 'cooldown' || page !== 1
      if (source !== 'manual') setSource('manual')
      if (status === 'cooldown') setStatus('all')
      if (page !== 1) setPage(1)
      if (!listScopeChanges) await reloadAfterWrite(false)
    } catch (reason) { setError(reason instanceof Error ? reason.message : '渠道复制失败') }
    finally { setCopyBusyId(null) }
  }

  const saveChannelPriority = async (channel: Channel, priority: number, expectedRevision: number) => {
    const updated = await updateChannelPriority(channel.id, priority, expectedRevision)
    setNotice(`已更新渠道"${updated.name}"优先级为 ${updated.priority}`)
    setNoticeTone('success')
    await reloadAfterWrite(false)
    return updated
  }

  const restoreSiteSync = async (channel: Channel) => {
    if (!window.confirm(`恢复"${channel.name}"的自动同步？下一次同步会按上游模型覆盖当前手动修改。`)) return
    setBusyId(channel.id); setError(''); setNotice('')
    try {
      await restoreChannelSiteSync(channel.id)
      setNotice(`已恢复"${channel.name}"的自动同步`)
      setNoticeTone('success')
      await reloadAfterWrite()
    } catch (reason) { setError(reason instanceof Error ? reason.message : '恢复自动同步失败') }
    finally { setBusyId(null) }
  }

  const importCredentials = async (files: FileList | null) => {
    if (!files?.length) return
    setError(''); setNotice('')
    try {
      const result = await importOAuthCredentials(Array.from(files))
      setNotice(`凭证导入完成：新建 ${result.created || 0}，跳过 ${result.skipped || 0}，失败 ${result.failed || 0}`)
      setNoticeTone(batchNoticeTone(countBatchOutcomes([
        ...Array.from({ length: (result.created || 0) + (result.skipped || 0) }, () => 'success'),
        ...Array.from({ length: result.failed || 0 }, () => 'failed'),
      ])))
      await reloadAfterWrite()
    } catch (reason) { setError(reason instanceof Error ? reason.message : '凭证导入失败') }
    finally { if (importInput.current) importInput.current.value = '' }
  }

  return (
    <div className="workspace-page channels-routing-page">
      <PageHeader
      icon={GitFork}
      title="渠道分发"
      tone="amber"
        actions={<>
          <input ref={importInput} className="visually-hidden" type="file" accept="application/json,.json" multiple onChange={(event) => void importCredentials(event.target.files)} />
          <SourceMenu
            open={sourceMenuOpen}
            onOpenChange={setSourceMenuOpen}
            label="其他来源"
            icon={<Layers3 size={16} />}
            items={[
              { label: '导入 OAuth', icon: <FileUp size={15} />, onSelect: () => importInput.current?.click() },
              { label: '手工渠道', icon: <Plus size={15} />, onSelect: () => setEditing('new') },
            ]}
          />
		  <button className="primary-button" type="button" onClick={() => { setSyncSeed(0); setSyncOpen(true) }}><RefreshCw size={16} />同步站点渠道</button>
          <button className="icon-button icon-button--surface" type="button" disabled={refreshing} title="刷新渠道" onClick={async () => { setRefreshing(true); try { await load(undefined, { silent: true, force: true }) } finally { setRefreshing(false) } }} aria-label="刷新渠道"><RefreshCw size={17} className={refreshing ? 'spin' : undefined} /></button>
        </>}
      />

      <SiteTaskNotice kinds={['model_refresh']} />
      {focusChannelInvalid && <div className="channel-route-recovery" role="alert"><span>渠道 ID 或 URL 参数无效，请重新选择渠道。</span><button className="text-button" type="button" onClick={() => navigate('/channels', { replace: true })}>返回渠道列表</button></div>}
      {notice && <OperationNotice tone={noticeTone} onDismiss={() => setNotice('')}>{notice}</OperationNotice>}

      <section className="compact-summary channels-summary" aria-label="渠道摘要">
        <span><strong>{readReady ? total : '—'}</strong>渠道总数</span><span><strong>{enabledTotal ?? '—'}</strong>全部启用</span><span><strong>{readReady ? summary.enabled : '—'}</strong>本页启用</span><span><strong>{readReady ? summary.cooldown : '—'}</strong>冷却中</span><span><strong>{readReady ? summary.models : '—'}</strong>可用模型映射</span>
      </section>

      <div className="filter-bar">
        <label className="selection-toggle"><input type="checkbox" checked={allPageSelected} disabled={!readReady || batchBusy} onChange={toggleAllPage} aria-label={`选择当前页全部渠道（${channels.length} 条）`} /><span>全选本页</span></label>
        <label className="search-field"><Search size={16} /><input value={searchDraft} onChange={(event) => setSearchDraft(event.target.value)} placeholder="搜索渠道名称" aria-label="搜索渠道名称" /></label>
        <select value={status} onChange={(event) => { setPage(1); setStatus(event.target.value) }} aria-label="渠道状态">
          <option value="all">全部状态</option><option value="enabled">已启用</option><option value="disabled">已停用</option><option value="cooldown">冷却中</option>
        </select>
        <select value={source} onChange={(event) => { setPage(1); setSource(event.target.value) }} aria-label="渠道来源">
          <option value="all">全部来源</option><option value="site_sync">站点同步</option><option value="manual">手工添加</option><option value="auth">AUTH 添加</option>
        </select>
        <select value={sort} onChange={(event) => { setPage(1); setSort(event.target.value) }} aria-label="渠道排序">
          <option value="priority">优先级</option><option value="newest">新建优先</option><option value="name">名称 A-Z</option><option value="enabled">启用优先</option><option value="models">模型数量</option>
        </select>
      </div>

      {selected.size > 0 && <div className="batch-toolbar" aria-label="渠道批量操作"><div className="batch-selection-summary"><div><strong>已选择 {selected.size} 项</strong><span>当前页 {pageSelectedCount} 项{selected.size > pageSelectedCount ? ` · 另外 ${selected.size - pageSelectedCount} 项` : ''}</span></div><button className="text-button" type="button" onClick={() => setSelected(new Set())}>清空选择</button></div><div><button type="button" onClick={() => void runBatch('enable')} disabled={batchBusy || !readReady}><Power size={14} />启用</button><button type="button" onClick={() => void runBatch('disable')} disabled={batchBusy || !readReady}><Power size={14} />禁用</button><button className="danger-button" type="button" onClick={() => void runBatch('delete')} disabled={batchBusy || !readReady}><Trash2 size={14} />删除</button></div></div>}

      {(error || snapshot.error) && channels.length > 0 && <OperationNotice tone="error">{error || snapshot.error}</OperationNotice>}
      {loading ? <LoadingState label="正在加载渠道" /> : (error || snapshot.error) && channels.length === 0 ? <ErrorState message={error || snapshot.error} retry={() => void load(undefined, { force: true })} /> : channels.length === 0 ? <EmptyState label="没有符合条件的渠道" /> : (
        <div className="channel-list">
          {channels.map((channel) => <ChannelRow channel={channel} routeScope={query.has('model') || query.has('client_protocol') || query.has('token_id') ? diagnosis.scope : undefined} selected={selected.has(channel.id)} busy={busyId === channel.id || (batchBusy && selected.has(channel.id))} copyBusy={copyBusyId !== null} copying={copyBusyId === channel.id} select={() => toggleSelected(channel.id)} toggle={() => void toggleChannel(channel)} copy={() => void copyChannel(channel)} edit={() => setEditing(channel.id)} remove={() => void removeChannel(channel)} manageKeys={() => setKeyHealthChannel(channel.id)} restoreSync={() => void restoreSiteSync(channel)} details={() => setDetails(channel)} savePriority={(priority, expectedRevision) => saveChannelPriority(channel, priority, expectedRevision)} key={channel.id} />)}
        </div>
      )}
      {readReady && <Pagination page={page} pageSize={pageSize} total={total} onPage={setPage} pageSizes={[50, 100]} onPageSize={(size) => { setPage(1); setPageSize(size) }} />}
      {editing && !diagnosis.requested && <ChannelEditor key={editing} channelId={editing === 'new' ? undefined : editing} close={closeEditor} saved={() => { closeEditor(); void reloadAfterWrite() }} />}
	      {syncOpen && <SiteSyncPreviewModal initialAccountId={syncSeed} close={() => setSyncOpen(false)} onApplied={() => void reloadAfterWrite()} />}
	      {keyHealthChannel !== null && <ChannelKeysModal channelId={keyHealthChannel} close={() => setKeyHealthChannel(null)} changed={() => void reloadAfterWrite()} />}
        {diagnosis.requested && <ChannelRouteDiagnosticsModal key={diagnosis.channelId} channelId={diagnosis.channelId} channel={channels.find((item) => String(item.id) === diagnosis.channelId)} scope={diagnosis.scope} scopeError={diagnosis.error} close={() => navigate(channelDiagnosisCloseURL(location.search), { replace: true })} />}
      {details && <ResourceDetails title="渠道详情" close={() => setDetails(null)} facts={[
        { label: '名称', value: details.name },
        { label: '渠道 ID', value: `#${details.id}` },
        { label: '状态', value: details.enabled ? isCooling(details) ? '已启用 · 存在冷却' : '已启用' : '已停用' },
        { label: '来源', value: details.source === 'site_sync' ? '站点同步' : details.source === 'manual' ? '手工添加' : details.source || '未知' },
        { label: '同步归属', value: details.site_sync_ownership === 'manual' ? '手动接管' : details.site_sync_ownership === 'projected' ? '自动投影' : '不适用' },
        { label: '关联账号', value: details.site_account_id ? <a href={`#/accounts?focus_account_id=${details.site_account_id}`} onClick={() => setDetails(null)}>账号 #{details.site_account_id}</a> : '未关联' },
      ]} groups={[
        { title: '连接与模型', facts: [
          { label: '认证类型', value: details.auth_type || '未知' },
          { label: '协议转换', value: protocolMode(details.protocol_transform_mode) },
          { label: '地址与声明协议', wide: true, value: <DetailList values={details.urls.map((url) => <><DetailURL value={url.url} /><small>{url.exact ? '精确地址' : '基础地址'} · {url.protocols?.length ? url.protocols.join(' / ') : '自动协商'}</small></>)} /> },
          { label: '模型与映射', wide: true, value: <DetailList values={details.models.map((model) => <><code>{model.model}</code>{model.redirect_model && <> → <code>{model.redirect_model}</code></>}{model.disabled && <small>已停用</small>}</>)} /> },
        ] },
        { title: '路由与限额', facts: [
          { label: '基础优先级', value: details.priority },
          { label: '有效优先级', value: details.effective_priority?.toFixed(1) ?? '未知' },
          { label: '窗口成功率', value: details.success_rate === undefined ? '未知' : formatChannelSuccessRate(details.success_rate) },
          { label: '成本倍率', value: details.auth_type === 'api_key' ? `按最终选中的 Key 倍率计算；渠道默认 ${details.cost_multiplier ?? 1}x` : `${details.cost_multiplier ?? 1}x` },
          { label: 'RPM 限制', value: details.rpm_limit || '不限' },
          { label: '最大并发', value: details.max_concurrency || '不限' },
          { label: '每日费用软限额', value: details.daily_cost_limit ? `${details.daily_cost_limit.toFixed(2)} USD` : '不限' },
          { label: 'Key 数量', value: details.auth_type === 'api_key' ? `总数 ${details.key_count} · 有效 ${details.effective_key_count ?? '未知'}（排除禁用或冷却中的 Key）` : '不适用' },
        ] },
        { title: '运行与健康', facts: [
          { label: '冷却范围', value: isCooling(details) ? cooldownSummary(details) : '当前没有冷却' },
          { label: '渠道冷却结束', value: details.cooldown_until ? detailDate(details.cooldown_until) : '当前没有渠道冷却' },
          { label: '可用时段', value: details.available_time_start && details.available_time_end ? `${details.available_time_start}–${details.available_time_end}` : '未设置时段限制' },
          { label: '代理方式', value: details.proxy_url ? '自定义代理已配置' : '使用默认代理设置' },
          { label: '自动健康检测', wide: true, value: details.scheduled_check_enabled === undefined ? '未知' : details.scheduled_check_enabled ? `已启用 · ${details.scheduled_check_model || '检测模型未设置'}` : '已停用' },
        ] },
      ]} />}
    </div>
  )
}

function ChannelRouteDiagnosticsModal({ channelId, channel, scope, scopeError, close }: { channelId: string; channel?: Channel; scope: ModelRouteScope; scopeError: string; close: () => void }) {
  const navigate = useNavigate()
  const { model, clientProtocol: protocol, tokenId: tokenIdValue } = scope
  const [modelDraft, setModelDraft] = useState(model)
  const [modelInvalid, setModelInvalid] = useState(false)
  const modelErrorId = useId()
  useEffect(() => { setModelDraft(model); setModelInvalid(false) }, [model])
  const models = useMemo(() => [...new Set((channel?.models || []).map((item) => item.model).filter((name) => name.trim()))], [channel])
  const tokenId = Number(tokenIdValue)
  const readDiagnostic = useCallback((signal: AbortSignal) => getChannelRouteDiagnostics(Number(channelId), model, protocol, tokenId, signal), [channelId, model, protocol, tokenId])
  const observation = useReadSnapshot(`channel-route:${channelId}:${model}:${protocol}:${tokenIdValue}`, readDiagnostic, Boolean(model.trim()) && !scopeError && validObjectId(channelId))
  const readTokens = useCallback((signal: AbortSignal) => getAuthTokens('today', signal), [])
  const tokenObservation = useReadSnapshot('channel-route-tokens', readTokens)
  const tokens = tokenObservation.data?.tokens || []
  const snapshot = observation.data
  const loading = observation.loading
  const error = observation.error
  const refresh = observation.refresh

  const strategyLabel = snapshot?.route_strategy === 'sticky' ? '粘性轮询' : '均衡轮询'
  const state = channelDiagnosticState({ channelId, model, loading, error, stale: observation.stale, target: snapshot?.target })
  const target = snapshot?.target && String(snapshot.target.channel_id) === channelId ? snapshot.target : undefined
  const changeScope = (patch: Partial<ModelRouteScope>) => {
    const href = channelDiagnosisURL({ ...scope, ...patch, error: '' }, channelId)
    if (href) navigate(href, { replace: true })
  }
  const globalURL = modelRouteURL({ ...scope, targetChannelId: channelId })
  return (
    <Modal title={`${target?.channel_name || channel?.name || `渠道 #${channelId || '无效 ID'}`} · 渠道诊断`} close={close} wide>
      <div className="route-diagnostic-panel channel-diagnostic-workspace" data-channel-id={channelId}>
        {scopeError ? <div className="channel-route-recovery" role="alert"><span>{scopeError}</span><Link to="/channels">返回渠道列表重新选择</Link></div> : <>
        <div className="channel-diagnostic-toolbar">
        <div className="route-diagnostic-controls">
          <form className="channel-diagnostic-model-form" onSubmit={(event) => { event.preventDefault(); if (!validRouteText(modelDraft, 512)) { setModelInvalid(true); return } changeScope({ model: modelDraft }) }}><label><span>请求模型</span><input aria-label="渠道诊断请求模型" value={modelDraft} aria-invalid={modelInvalid || undefined} aria-describedby={modelInvalid ? modelErrorId : undefined} onChange={(event) => { setModelDraft(boundedRouteText(event.target.value, 512)); setModelInvalid(false) }} onKeyDown={(event) => { if (event.key === 'Enter' && event.nativeEvent.isComposing) event.preventDefault() }} spellCheck={false} /></label><button className="secondary-button" type="submit">查看</button>{modelInvalid && <p id={modelErrorId} role="alert">请求模型最多 512 个字符，且不能包含控制字符。</p>}</form>
          <label><span>客户端协议</span><select aria-label="客户端协议" value={protocol} onChange={(event) => changeScope({ clientProtocol: event.target.value })}>{routeDiagnosticProtocols.map((item) => <option value={item.value} key={item.value}>{item.label}</option>)}</select></label>
          <label><span>访问令牌</span><select aria-label="访问令牌" value={tokenIdValue} onChange={(event) => changeScope({ tokenId: event.target.value })}><option value="">全局视角</option>{tokenIdValue && !tokens.some((token) => String(token.id) === tokenIdValue) && <option value={tokenIdValue}>所选令牌未载入 · #{tokenIdValue}</option>}{tokens.map((token) => <option value={token.id} key={token.id}>{authTokenLabel(token)}</option>)}</select></label>
          <button className="secondary-button" type="button" onClick={() => void refresh()} disabled={loading || !model}><RefreshCw className={loading ? 'spin' : ''} size={15} />{loading ? '诊断中' : '重新诊断'}</button>
        </div>
        <div className="channel-diagnostic-toolbar-footer">
        {models.length > 0 && <label className="channel-diagnostic-model-choice">渠道配置模型<select aria-label="选择渠道配置模型" value={models.includes(model) ? model : ''} onChange={(event) => changeScope({ model: event.target.value })}><option value="" disabled>选择配置名；保留当前请求名</option>{models.map((name) => <option key={name} value={name}>{name}{channel?.models.find((item) => item.model === name)?.disabled ? ' · 已停用' : ''}</option>)}</select></label>}
        <div className="channel-diagnostic-links"><Link className="channel-route-workspace-link" to={globalURL}><Route size={15} />模型路由</Link><HelpTip label="渠道与模型诊断" text="两个入口共用当前请求的路由求值。渠道诊断查看指定渠道及其候选池；模型路由查看完整相关渠道。请求模型、协议与令牌保持，不改成统一名称，也不会自动探测。" /><Link to="/channels">返回渠道列表</Link></div>
        </div>
        </div>
        {tokenObservation.error && <p className="inline-error" role="alert">访问令牌清单读取失败，当前范围保持。<button className="text-button" type="button" onClick={tokenObservation.refresh}>重试令牌清单</button></p>}
        {snapshot?.route_strategy === 'sticky' && snapshot.sticky ? (
          <div className="route-diagnostic-sticky">
            <div><small>最近成功渠道</small><strong title={snapshot.sticky.channel_name}>{snapshot.sticky.channel_name || `#${snapshot.sticky.channel_id}`}</strong><span>有效至 {formatDiagnosticTime(snapshot.sticky.expires_at)}</span><span>{stickyForwardLabel(snapshot.sticky.forward_status)}</span></div>
          </div>
        ) : snapshot?.route_strategy === 'sticky' && !tokenId ? <div className="route-diagnostic-note"><span>粘性轮询：选择访问令牌后查看当前命中</span><HelpTip label="粘性轮询" text="同一「访问令牌 + 模型」会优先沿用上次成功渠道；全局视角只展示候选和日志占比。" /></div> : null}
        {state.message && state.status !== 'error' && state.status !== 'not-found' && state.status !== 'empty' && <p className="channel-route-recovery" role={state.status === 'stale' ? 'alert' : 'status'}>{state.message}{state.status === 'stale' && <button className="text-button" type="button" onClick={refresh}>重试当前范围</button>}</p>}
        {state.status === 'loading' && !snapshot ? <LoadingState label="正在计算候选池" /> : state.status === 'error' || state.status === 'not-found' ? <ErrorState message={state.message} retry={() => void refresh()} /> : state.status === 'empty' ? <EmptyState label={state.message} /> : snapshot ? (
          <>
            <dl className="route-diagnostic-summary">
              <div><dt>当前策略</dt><dd>{strategyLabel}</dd></div>
              <div><dt>候选渠道</dt><dd>{snapshot.candidates.length}</dd></div>
              <div><dt>今日已保存上游尝试</dt><dd>{snapshot.actual_total_requests}</dd></div>
              <div className={target?.attemptable ? 'is-success' : 'is-warning'}><dt>当前尝试状态</dt><dd>{attemptStateLabel(target?.attempt_status || '')}</dd></div>
            </dl>
            {snapshot.warnings.length > 0 && <ul className="route-diagnostic-readable-reasons">{snapshot.warnings.map((code) => <li key={code}>{routeWarningLabel(code)}</li>)}</ul>}
            {snapshot.summary.length > 0 && <details className="route-diagnostic-callout"><summary>{snapshot.summary[0]}</summary><ul>{snapshot.summary.slice(1).map((text, index) => <li key={index}>{text}</li>)}</ul></details>}
            {target && <section className="channel-diagnostic-target" aria-labelledby={`${modelErrorId}-target`}><h3 id={`${modelErrorId}-target`}>当前渠道</h3><RouteDiagnosticChannelCard diagnostic={target} actualTotal={snapshot.actual_total_requests} highlight /></section>}
            <section className="route-diagnostic-candidates">
              <header><h3 id={`${modelErrorId}-candidates`}>候选池 · 优先级层</h3><HelpTip label="候选池说明" text="列表表示当前候选池。权重按启用 Key 数减当前冷却数计算；模型范围内 Key 与尝试能力另行检查。低层份额是故障转移时的条件参考。历史占比来自本机今日保存的精确模型与协议上游尝试。" /></header>
              {snapshot.candidates.length ? <div className="route-diagnostic-list" role="region" aria-labelledby={`${modelErrorId}-candidates`} tabIndex={0}>{snapshot.candidates.map((item) => <RouteDiagnosticChannelCard diagnostic={item} actualTotal={snapshot.actual_total_requests} key={item.channel_id} />)}</div> : <EmptyState label="当前模型没有可用候选渠道" />}
            </section>
          </>
        ) : <EmptyState label="暂无路由诊断数据" />}
        </>}
      </div>
    </Modal>
  )
}

function RouteDiagnosticChannelCard({ diagnostic, actualTotal, highlight = false }: { diagnostic: ChannelRouteDiagnostic; actualTotal: number; highlight?: boolean }) {
  const blockingCount = diagnostic.reasons.filter((reason) => reason.blocking).length
  return (
    <article className={`route-diagnostic-channel${highlight ? ' is-highlight' : ''}`}>
      <header>
        <div className="channel-diagnostic-identity"><strong title={diagnostic.channel_name}>{diagnostic.channel_name}</strong><small>#{diagnostic.channel_id}</small></div>
        <div className="route-diagnostic-shares">
          <span>{weightReferenceLabel(diagnostic)}</span>
          <span className={actualTotal > 0 ? '' : 'is-muted'}>{diagnostic.actual_known ? `已保存尝试 ${(diagnostic.actual_share * 100).toFixed(1)}%` : '历史未知'}</span>
        </div>
      </header>
      <dl className="route-diagnostic-metrics">
        <div><dt>优先级层</dt><dd>{diagnostic.candidate && diagnostic.candidate_position ? `第 ${diagnostic.candidate_position} 层` : '未排序'}</dd></div>
        <div><dt title="可用 Key / 允许当前模型的启用 Key">可用 / 模型 Key</dt><dd>{diagnostic.active_key_count}/{diagnostic.model_eligible_key_count}</dd></div>
        <div><dt>轮询权重</dt><dd>{diagnostic.routing_weight}</dd></div>
        <div><dt>尝试状态</dt><dd>{attemptStateLabel(diagnostic.attempt_status)}</dd></div>
        <div className="channel-diagnostic-health"><dt>健康观察</dt><dd>{healthObservationLabel(diagnostic)}</dd></div>
        <div><dt title="当前 RPM / 限制">RPM</dt><dd>{diagnostic.rpm_limit ? `${diagnostic.current_rpm}/${diagnostic.rpm_limit}` : '不限'}</dd></div>
        <div><dt title="当前并发 / 限制">并发</dt><dd>{diagnostic.max_concurrency ? `${diagnostic.active_concurrency}/${diagnostic.max_concurrency}` : '不限'}</dd></div>
      </dl>
      {diagnostic.reasons.length > 0 && (
        <details className={`route-diagnostic-reasons${blockingCount ? ' is-blocking' : ''}`}><summary>{blockingCount ? `${blockingCount} 项阻断` : `${diagnostic.reasons.length} 项说明`}</summary><ul className="route-diagnostic-readable-reasons">{diagnostic.reasons.map((reason, index) => <li key={`${reason.code}:${index}`}>{({ admission: '准入', candidate: '候选', attempt: '尝试' } as Record<string, string>)[reason.stage] || '观察'} · {reason.message}</li>)}</ul></details>
      )}
    </article>
  )
}

function authTokenLabel(token: AuthToken) {
  return `${token.description || token.token_hint || '未命名令牌'} · #${token.id}`
}

function formatDiagnosticTime(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })
}

function formatChannelSuccessRate(value: number) {
  // The admin API contract stores this as a 0-1 ratio. Some imported/synthetic
  // channel payloads already carry a percentage, so normalize both at the view boundary.
  const ratio = value > 1 ? value / 100 : value
  const percent = Math.min(100, Math.max(0, ratio)) * 100
  return `${percent.toFixed(1).replace(/\.0$/, '')}%`
}

function ChannelRow({ channel, routeScope, selected, busy, copyBusy, copying, select, toggle, copy, edit, remove, manageKeys, restoreSync, details, savePriority }: { channel: Channel; routeScope?: ModelRouteScope; selected: boolean; busy: boolean; copyBusy: boolean; copying: boolean; select: () => void; toggle: () => void; copy: () => void; edit: () => void; remove: () => void; manageKeys: () => void; restoreSync: () => void; details: () => void; savePriority: (priority: number, expectedRevision: number) => Promise<Channel> }) {
  const cooling = isCooling(channel)
  const activeModels = channel.models.filter((model) => !model.disabled)
  const protocols = Array.from(new Set(channel.urls.flatMap((url) => url.protocols?.length ? url.protocols : ['auto'])))
  const diagnosisHref = channelDiagnosisURL(routeScope || { model: activeModels[0]?.model || '', clientProtocol: 'openai', tokenId: '' }, String(channel.id))
  return (
    <article className={`channel-row${selected ? ' row-selected' : ''}`}>
      <div className="channel-identity">
        <input className="row-selector" type="checkbox" checked={selected} onChange={select} aria-label={`选择 ${channel.name}`} />
        <div className="channel-identity-copy"><div className="channel-name"><strong title={channel.name}>{channel.name}</strong><small>#{channel.id}</small></div><div className="channel-identity-status">{channel.auth_type === 'api_key' ? <button type="button" className={`channel-key-health-link${channel.key_health_issue_count ? ' has-issues' : ''}`} onClick={manageKeys} aria-label={`管理 ${channel.name} 的 Key`} title={`查看每个 Key 的状态、复检或清理${channel.key_health_issue_count ? `；${channel.key_health_issue_count} 需关注` : ''}`}>{channel.key_count} Keys · 健康管理{Boolean(channel.key_health_issue_count) && <em>{channel.key_health_issue_count} 需关注</em>}</button> : <span>{channel.auth_type}</span>}{cooling && <span className="channel-identity-cooldown text-warning" title={cooldownSummary(channel)}>冷却中</span>}{channel.site_sync_ownership === 'manual' && <span className="site-sync-badge" title="该渠道已手动接管站点同步">手动接管</span>}</div></div>
      </div>
      <div className="channel-endpoints">{channel.urls[0]?.url ? <a className="site-base-link" href={channel.urls[0].url} target="_blank" rel="noreferrer" title={`在新标签页打开 ${channel.urls[0].url}`}><strong>{channel.urls[0].url}</strong></a> : <strong>未配置 URL</strong>}<span title={channel.urls.map((item) => item.url).join('\n')}>{channel.urls.length} URL · {protocols.join(' / ')}</span></div>
      <div className="channel-routing">
        <ChannelPriorityEditor channel={channel} disabled={busy} savePriority={savePriority} />
        {channel.effective_priority !== undefined && <span title="健康度排序使用的有效优先级；失败率或首字延迟可能使它低于基础优先级">有效 <strong>{channel.effective_priority.toFixed(1)}</strong></span>}
        <span title={channel.auth_type === 'api_key' ? `实际费用按最终选中的 Key 倍率计算；渠道默认倍率为 ${channel.cost_multiplier ?? 1}x` : '实际费用按渠道倍率计算'}>倍率 <strong>{channel.auth_type === 'api_key' ? '按 Key' : `${channel.cost_multiplier ?? 1}x`}</strong></span>
        {channel.success_rate !== undefined && <span title="统计窗口内的上游成功率">成功率 <strong>{formatChannelSuccessRate(channel.success_rate)}</strong></span>}
        <small>{protocolMode(channel.protocol_transform_mode)}</small>
        {channel.available_time_start && channel.available_time_end && <small title="窗口外不会参与路由或定时巡检">时段 {channel.available_time_start}–{channel.available_time_end}</small>}
      </div>
      <div className="channel-models"><strong>{activeModels.length} 模型</strong><span title={activeModels.map((item) => item.model).join(', ')}>{activeModels.slice(0, 2).map((item) => item.model).join(' · ') || '未配置'}</span></div>
      <div className="channel-limits"><span>RPM {channel.rpm_limit || '不限'}</span><span>并发 {channel.max_concurrency || '不限'}</span>{channel.auth_type === 'api_key' && <span title="有效 Key 会排除禁用或处于冷却中的 Key">Key {channel.effective_key_count ?? channel.key_count}/{channel.key_count}</span>}{cooling && <small className="text-warning" title={cooldownSummary(channel)}>存在冷却</small>}</div>
      <div className="row-actions">
        {channel.site_sync_ownership === 'manual' ? <button className="icon-button icon-button--surface" type="button" onClick={restoreSync} disabled={busy} aria-label={`恢复 ${channel.name} 自动同步`} title="恢复自动同步"><RefreshCw size={16} /></button> : <span aria-hidden="true" />}
        <button className="icon-button icon-button--surface resource-details-trigger channel-details-action" type="button" onClick={details} aria-label={`查看 ${channel.name} 详情`} title="查看详情"><FileSearch size={16} aria-hidden="true" /></button>
        <a className="icon-button icon-button--surface" href={`#/models?channel=${channel.id}&model=${encodeURIComponent(activeModels[0]?.model || '')}&view=probe`} aria-label={`测试 ${channel.name}`} title="模型测试"><FlaskConical size={16} /></a>
        <a className="icon-button icon-button--surface channel-diagnosis-link" href={diagnosisHref ? `#${diagnosisHref}` : undefined} aria-disabled={!diagnosisHref || undefined} aria-label={`渠道诊断 ${channel.name}`} title="渠道诊断：查看该渠道的候选资格与排除原因"><GitCompareArrows size={16} /></a>
        <button className={`icon-button icon-button--surface resource-power-button ${channel.enabled ? 'is-on' : ''}`} type="button" onClick={toggle} disabled={busy} aria-label={channel.enabled ? `停用 ${channel.name}` : `启用 ${channel.name}`} aria-pressed={channel.enabled} title={channel.enabled ? '已启用 · 点击停用渠道' : '已停用 · 点击启用渠道'}><Power className={busy ? 'spin' : ''} size={16} /></button>
        {channel.auth_type === 'api_key' && <button className="icon-button icon-button--surface" type="button" onClick={copy} disabled={busy || copyBusy} aria-label={`复制 ${channel.name} 的配置并复用 API Key`} title="新建渠道副本（复用 API Key）">{copying ? <RefreshCw className="spin" size={16} /> : <Copy size={16} />}</button>}
        <button className="icon-button icon-button--surface" type="button" onClick={edit} aria-label={`编辑 ${channel.name}`} title="编辑"><Pencil size={16} /></button>
        <button className="icon-button icon-button--surface danger-button" type="button" onClick={remove} disabled={busy} aria-label={`删除 ${channel.name}`} title="删除"><Trash2 size={16} /></button>
      </div>
    </article>
  )
}

function ChannelPriorityEditor({ channel, disabled, savePriority }: {
  channel: Channel
  disabled: boolean
  savePriority: (priority: number, expectedRevision: number) => Promise<Channel>
}) {
  const [editing, setEditing] = useState(false)
  const [draft, setDraft] = useState(String(channel.priority))
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [conflict, setConflict] = useState<ChannelConfigConflict | null>(null)
  const inputRef = useRef<HTMLInputElement | null>(null)

  useEffect(() => {
    if (!editing) setDraft(String(channel.priority))
  }, [channel.priority, editing])
  useEffect(() => {
    if (editing) inputRef.current?.select()
  }, [editing])

  const begin = () => {
    if (disabled || !channel.revision) return
    setDraft(String(channel.priority))
    setError('')
    setConflict(null)
    setEditing(true)
  }
  const cancel = () => {
    setEditing(false)
    setDraft(String(channel.priority))
    setError('')
    setConflict(null)
  }
  const save = async (expectedRevision: number) => {
    const value = Number(draft)
    if (!/^-?\d+$/u.test(draft.trim()) || !Number.isSafeInteger(value)) {
      setError('优先级必须是整数')
      return
    }
    if (value === channel.priority) {
      cancel()
      return
    }
    setSaving(true)
    setError('')
    try {
      const updated = await savePriority(value, expectedRevision)
      setDraft(String(updated.priority))
      setEditing(false)
      setConflict(null)
    } catch (reason) {
      const nextConflict = reason instanceof APIRequestError && reason.status === 409 ? parseChannelConfigConflict(reason.data) : null
      if (nextConflict) {
        setConflict(nextConflict)
        setError(`渠道已在其他窗口更新（当前 revision ${nextConflict.current_revision}），当前优先级草稿仍保留。`)
      } else {
        setError(reason instanceof Error ? reason.message : '优先级保存失败')
      }
    } finally {
      setSaving(false)
    }
  }

  if (!editing) {
    return <span className="channel-priority-control">
      <button className="channel-priority-value" type="button" disabled={disabled || !channel.revision} onClick={begin} aria-label={`编辑 ${channel.name} 的优先级，当前 ${channel.priority}`} title={channel.revision ? '基础优先级越大越优先；相同优先级按有效 Key 数量平滑轮询。点击行内编辑。' : '渠道 revision 尚未载入，无法安全行内保存'}>
        优先级 <strong>{channel.priority}</strong><Pencil size={11} aria-hidden="true" />
      </button>
      {error && <span className="channel-priority-error" role="alert">{error}</span>}
    </span>
  }

  return <div className="channel-priority-editor">
    <form onSubmit={(event) => { event.preventDefault(); void save(conflict?.current_revision ?? channel.revision ?? 0) }}>
      <input
        ref={inputRef}
        type="number"
        step="1"
        value={draft}
        onChange={(event) => { setDraft(event.target.value); setError('') }}
        onKeyDown={(event) => { if (event.key === 'Escape') cancel() }}
        aria-label={`${channel.name} 的新优先级`}
        disabled={saving}
      />
      <button className="icon-button icon-button--surface" type="submit" disabled={saving || !channel.revision} aria-label="保存优先级" title="保存优先级"><Check size={14} /></button>
      <button className="icon-button icon-button--surface" type="button" disabled={saving} onClick={cancel} aria-label="取消编辑优先级" title="取消"><X size={14} /></button>
    </form>
    {(error || conflict) && <span className="channel-priority-error" role="alert">
      {error}
      {conflict && <><span>当前 revision {conflict.current_revision}。</span><button className="text-button" type="button" disabled={saving} onClick={() => void save(conflict.current_revision)}>采用最新 revision 并重试</button></>}
    </span>}
  </div>
}

interface EditorForm {
  name: string; authType: string; urls: string; models: ChannelModel[]; keys: string; keyStrategy: string
  priority: number; rpmLimit: number; maxConcurrency: number; costMultiplier: number | ''; dailyCostLimit: number
  protocolMode: string; proxyURL: string; enabled: boolean; websockets: boolean; retryOtherKeys: boolean
  availableTimeStart: string; availableTimeEnd: string; requestRules: RequestRulesForm; modelDiscoveryProtocol: string
}

interface KeyDraft {
  api_key: string
  note: string
  allowed_models: string[]
  model_scope_empty: boolean
  cost_multiplier: number | ''
}

function blankKeyDraft(defaultMultiplier: number | ''): KeyDraft {
  return {
    api_key: '', note: '', allowed_models: [], model_scope_empty: false,
    cost_multiplier: typeof defaultMultiplier === 'number' && Number.isFinite(defaultMultiplier) && defaultMultiplier >= 0 ? defaultMultiplier : 1,
  }
}

function requiredMultiplier(value: number | '', label: string): number {
  if (value === '' || !Number.isFinite(value) || value < 0) throw new Error(`${label}必须填写大于等于 0 的数字`)
  return value
}

interface HeaderRuleForm {
  action: ChannelHeaderRuleAction
  name: string
  value: string
}

interface BodyRuleForm {
  action: ChannelBodyRuleAction
  path: string
  value: string
}

interface RequestRulesForm {
  headers: HeaderRuleForm[]
  body: BodyRuleForm[]
}

const maxCustomRuleEntries = 32

function emptyRequestRules(): RequestRulesForm {
  return { headers: [], body: [] }
}

const blankEditor: EditorForm = {
  name: '', authType: 'api_key', urls: '', models: [], keys: '', keyStrategy: 'sequential', priority: 0,
  rpmLimit: 0, maxConcurrency: 0, costMultiplier: 1, dailyCostLimit: 0, protocolMode: 'auto', proxyURL: '',
  enabled: true, websockets: false, retryOtherKeys: false, availableTimeStart: '', availableTimeEnd: '', requestRules: emptyRequestRules(),
  modelDiscoveryProtocol: 'auto',
}

function OAuthUsagePanel({ usage, loading, error, refresh }: { usage: OAuthUsageSummary | null; loading: boolean; error: string; refresh: () => void }) {
  return <section className="oauth-usage-panel">
    <header><div><strong>OAuth 额度</strong><span>{usage ? `${oauthProviderLabel(usage.provider)}${usage.plan_type ? ` · ${usage.plan_type}` : ''}` : '读取当前账号的上游额度窗口'}</span></div><button className="text-button" type="button" onClick={refresh} disabled={loading}>{loading ? <RefreshCw className="spin" size={14} /> : <RefreshCw size={14} />}{loading ? '读取中' : '刷新额度'}</button></header>
    {loading && !usage ? <div className="oauth-usage-empty">正在向上游读取额度...</div> : error ? <div className="oauth-usage-error"><span>{error}</span><button className="text-button" type="button" onClick={refresh}>重试</button></div> : usage?.windows.length ? <div className="oauth-usage-list">{usage.windows.map((window, index) => {
      const used = Math.min(100, Math.max(0, window.used_percent))
      const remaining = Math.min(100, Math.max(0, window.remaining_percent))
      const level = used >= 90 ? 'critical' : used >= 70 ? 'warning' : 'normal'
      return <div className={`oauth-usage-row oauth-usage-row--${level}`} key={`${window.limit_name}-${window.kind}-${index}`}><div className="oauth-usage-row-head"><strong>{window.limit_name || '额度窗口'}{window.kind ? ` · ${window.kind}` : ''}</strong><span><b>{Math.round(remaining)}%</b> 剩余</span></div><div className="oauth-usage-track" role="progressbar" aria-label={`${window.limit_name || '额度窗口'}已使用额度`} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(used)}><i style={{ width: `${used}%` }} /></div><small><b>{Math.round(used)}% 已使用</b>{window.limit_window_seconds ? ` · 窗口 ${formatQuotaWindow(window.limit_window_seconds)}` : ' · 窗口时长未知'}{window.reset_at ? ` · 重置于 ${new Date(window.reset_at * 1000).toLocaleString()}` : ' · 重置时间未知'}</small></div>
    })}</div> : <div className="oauth-usage-empty">点击“刷新额度”读取上游窗口；读取时可能需要续期凭证。</div>}
    {loading && usage && <div className="oauth-usage-refreshing"><RefreshCw className="spin" size={13} />正在刷新，当前数据仍可继续参考</div>}
  </section>
}

function oauthProviderLabel(provider: string): string {
  if (provider === 'codex' || provider === 'codex_oauth') return 'Codex OAuth'
  if (provider === 'antigravity' || provider === 'antigravity_oauth') return 'Antigravity OAuth'
  return provider || 'OAuth'
}

function formatQuotaWindow(seconds: number): string {
  if (seconds >= 24 * 60 * 60) return `${Math.round(seconds / (24 * 60 * 60))} 天`
  if (seconds >= 60 * 60) return `${Math.round(seconds / (60 * 60))} 小时`
  return `${Math.max(1, Math.round(seconds / 60))} 分钟`
}

type KeyScopeMode = 'all' | 'restricted' | 'paused'

function KeyRowsEditor({ rows, models, defaultMultiplier, onChange }: { rows: KeyDraft[]; models: ChannelModel[]; defaultMultiplier: number | ''; onChange: (rows: KeyDraft[]) => void }) {
  const availableModels = models.filter((item) => item.model.trim() && !item.disabled)
  const availableModelNames = new Set(availableModels.map((item) => item.model.trim().toLowerCase()))
  const update = (index: number, patch: Partial<KeyDraft>) => onChange(rows.map((row, rowIndex) => rowIndex === index ? { ...row, ...patch } : row))
  const remove = (index: number) => onChange(rows.filter((_, rowIndex) => rowIndex !== index))
  const add = () => onChange([...rows, blankKeyDraft(defaultMultiplier)])
  // 批量粘贴：新增渠道和编辑已有渠道走的是同一个组件，所以两处同时具备。
  // 解析与去重在 channelKeyBatch.ts 里，有独立单测。
  const [batchOpen, setBatchOpen] = useState(false)
  const [batchText, setBatchText] = useState('')
  const [batchNotice, setBatchNotice] = useState('')
  const batchPreview = useMemo(() => parseChannelKeyBatch(batchText, rows.map((row) => row.api_key)), [batchText, rows])
  const applyBatch = () => {
    const { entries, duplicate, invalid } = parseChannelKeyBatch(batchText, rows.map((row) => row.api_key))
    if (!entries.length) {
      setBatchNotice(duplicate || invalid ? `没有新增：重复 ${duplicate} 把、无效 ${invalid} 条。` : '没有识别到 Key。')
      return
    }
    onChange([...rows, ...entries.map((entry) => ({ ...blankKeyDraft(defaultMultiplier), api_key: entry.api_key, note: entry.note }))])
    setBatchText('')
    const skipped = [duplicate ? `跳过重复 ${duplicate} 把` : '', invalid ? `忽略无效 ${invalid} 条` : ''].filter(Boolean)
    setBatchNotice(`已添加 ${entries.length} 把${skipped.length ? `，${skipped.join('，')}` : ''}。`)
  }
  const setScopeMode = (index: number, row: KeyDraft, mode: KeyScopeMode) => {
    if (mode === 'all') { update(index, { allowed_models: [], model_scope_empty: false }); return }
    if (mode === 'paused') { update(index, { model_scope_empty: true }); return }
    const retained = row.allowed_models.filter((model) => availableModelNames.has(model.trim().toLowerCase()))
    update(index, { model_scope_empty: false, allowed_models: retained.length ? retained : availableModels[0] ? [availableModels[0].model] : [] })
  }
  const toggleScopeModel = (index: number, row: KeyDraft, model: string) => {
    const normalized = model.trim().toLowerCase()
    const selected = row.allowed_models.some((item) => item.trim().toLowerCase() === normalized)
    if (selected && row.allowed_models.length === 1) return
    update(index, { allowed_models: selected ? row.allowed_models.filter((item) => item.trim().toLowerCase() !== normalized) : [...row.allowed_models, model] })
  }

  return <section className="key-editor-section">
    <header className="key-editor-header"><div><strong>渠道 API Keys</strong><span>{rows.length ? `${rows.length} 把 Key · 可单独限制模型和成本` : '还没有添加 Key'}</span></div><div className="key-editor-header-actions"><button className="text-button" type="button" aria-expanded={batchOpen} onClick={() => { setBatchOpen((open) => !open); setBatchNotice('') }}><ClipboardPaste size={14} />批量粘贴</button><button className="text-button" type="button" onClick={add}><Plus size={14} />添加 Key</button></div></header>
    <div className="key-editor-help">模型范围留空表示允许该渠道的全部模型；每把 Key 独立计费，新 Key 默认继承渠道默认倍率，0 表示免费。</div>
    {batchOpen && <div className="key-batch-panel">
      <label className="key-batch-field"><span>粘贴 Key 列表</span><textarea rows={4} value={batchText} onChange={(event) => { setBatchText(event.target.value); setBatchNotice('') }} placeholder={'每行一个，例如：\nsk-aaa\nsk-bbb | 主账号\nsk-ccc, sk-ddd | 备用'} aria-label="批量粘贴 API Key" /></label>
      <div className="key-batch-actions">
        <span className="key-batch-hint">每行一个；一行多把用逗号或分号分隔；Key 后面用 | 写备注。与已有 Key 重复的会自动跳过。</span>
        <div className="key-batch-buttons"><button className="secondary-button" type="button" onClick={() => { setBatchOpen(false); setBatchText(''); setBatchNotice('') }}>收起</button><button className="primary-button" type="button" disabled={!batchPreview.entries.length} onClick={applyBatch}><Plus size={14} />添加 {batchPreview.entries.length} 把</button></div>
      </div>
      {!batchNotice && (batchPreview.duplicate > 0 || batchPreview.invalid > 0) && <p className="key-batch-skip">将跳过重复 {batchPreview.duplicate} 把、忽略无效 {batchPreview.invalid} 条。</p>}
      {batchNotice && <p className="key-batch-notice" role="status">{batchNotice}</p>}
    </div>}
    {rows.length ? <div className="key-editor-list">{rows.map((row, index) => {
      const restricted = row.allowed_models.length > 0
      const paused = row.model_scope_empty
      const scopeMode: KeyScopeMode = paused ? 'paused' : restricted ? 'restricted' : 'all'
      const unavailableModels = row.allowed_models.filter((model) => model !== '*' && !availableModelNames.has(model.trim().toLowerCase()))
      return <article className="key-editor-row" key={index}>
        <div className="key-editor-row-head"><span className="key-editor-index">KEY {String(index + 1).padStart(2, '0')}</span><button className="icon-button icon-button--surface danger-button" type="button" onClick={() => remove(index)} aria-label={`删除第 ${index + 1} 个 Key`} title="删除 Key"><Trash2 size={15} /></button></div>
        <div className="key-editor-fields">
          <label>API Key<input required value={row.api_key} onChange={(event) => update(index, { api_key: event.target.value })} placeholder="sk-..." autoComplete="off" /></label>
          <label>备注<input value={row.note} onChange={(event) => update(index, { note: event.target.value })} placeholder="例如：主账号 / 备用" /></label>
          <label>Key 成本倍率<input required type="number" min="0" step="0.01" value={row.cost_multiplier} onChange={(event) => update(index, { cost_multiplier: event.target.value === '' ? '' : Number(event.target.value) })} aria-describedby={`key-multiplier-help-${index}`} /><small id={`key-multiplier-help-${index}`}>{row.cost_multiplier === 0 ? '免费，不计入有效费用' : '覆盖渠道默认倍率'}</small></label>
        </div>
        <div className="key-editor-scope">
          <div className="key-scope-mode" role="radiogroup" aria-label={`第 ${index + 1} 个 Key 的路由范围`}>
            <label><input type="radio" name={`key-scope-${index}`} checked={scopeMode === 'all'} onChange={() => setScopeMode(index, row, 'all')} /><span>全部模型</span></label>
            <label title={availableModels.length ? '只让这把 Key 服务选中的渠道模型' : '请先在下方勾选渠道模型'}><input type="radio" name={`key-scope-${index}`} checked={scopeMode === 'restricted'} disabled={!availableModels.length} onChange={() => setScopeMode(index, row, 'restricted')} /><span>指定模型</span></label>
            <label><input type="radio" name={`key-scope-${index}`} checked={scopeMode === 'paused'} onChange={() => setScopeMode(index, row, 'paused')} /><span>暂停路由</span></label>
          </div>
          {scopeMode === 'all' && <span className="key-scope-summary">可服务渠道内全部模型</span>}
          {scopeMode === 'paused' && <span className="key-scope-summary key-scope-summary--paused">不会参与任何请求{restricted ? ` · 恢复后仍限定 ${row.allowed_models.length} 个模型` : ''}</span>}
          {scopeMode === 'restricted' && <div className="key-model-scope" role="group" aria-label={`第 ${index + 1} 个 Key 的模型范围`}>{availableModels.map((item) => {
            const checked = row.allowed_models.some((model) => model.trim().toLowerCase() === item.model.trim().toLowerCase())
            return <label className={checked ? 'is-selected' : undefined} key={item.model}><input type="checkbox" checked={checked} disabled={checked && row.allowed_models.length === 1} onChange={() => toggleScopeModel(index, row, item.model)} /><span>{item.model}</span></label>
          })}</div>}
          {unavailableModels.length > 0 && <p className="key-scope-warning" role="alert">范围中有 {unavailableModels.length} 个模型未在下方选中：{unavailableModels.join('、')}。请重新勾选渠道模型，或将此 Key 改为“全部模型”。</p>}
        </div>
      </article>
    })}</div> : <button className="key-editor-empty" type="button" onClick={add}><Plus size={16} /><span><strong>添加第一把 Key</strong><small>每把 Key 都可以单独设置模型范围和倍率</small></span></button>}
  </section>
}

function ChannelEditor({ channelId, close, saved }: { channelId?: number; close: () => void; saved: () => void }) {
  const readEditor = useCallback(async (signal: AbortSignal) => {
    const data = await getChannelEditor(channelId!, signal)
    if (data.channel.id !== channelId) throw new Error('渠道配置身份不匹配，请重新读取目标渠道。')
    return data
  }, [channelId])
  const observation = useReadSnapshot(`channel-editor:${channelId}`, readEditor, Boolean(channelId))
  const snapshot = observation.data || null
  const [form, setForm] = useState<EditorForm>(blankEditor)
  const [keyRows, setKeyRows] = useState<KeyDraft[]>([])
  const loading = observation.loading && !snapshot
  const [saving, setSaving] = useState(false)
  const [discovering, setDiscovering] = useState(false)
  const [oauthUsage, setOAuthUsage] = useState<OAuthUsageSummary | null>(null)
  const [oauthUsageLoading, setOAuthUsageLoading] = useState(false)
  const [oauthUsageError, setOAuthUsageError] = useState('')
  const [selectedModelIndexes, setSelectedModelIndexes] = useState<Set<number>>(new Set())
  const [error, setError] = useState('')
  const [baseRevision, setBaseRevision] = useState(0)
  const [channelConflict, setChannelConflict] = useState<ChannelConfigConflict | null>(null)
  const [resolvingConflict, setResolvingConflict] = useState(false)
  const oauthDraft = useOAuthEditorDraft(channelId, snapshot, form, setForm, selectedModelIndexes, setSelectedModelIndexes)

  const applyEditorSnapshot = (data: ChannelEditorSnapshot) => {
    setKeyRows(data.keys.map((item) => ({
      api_key: item.api_key,
      note: item.note || '',
      allowed_models: item.allowed_models || [],
      model_scope_empty: Boolean(item.model_scope_empty),
      cost_multiplier: item.cost_multiplier ?? 1,
    })))
    setSelectedModelIndexes(new Set(data.channel.models.map((_, index) => index)))
    setForm({
      name: data.channel.name,
      authType: data.channel.auth_type || 'api_key',
      urls: data.channel.urls.map((item) => `${item.url}${item.protocols?.length ? ` | ${item.protocols.join(', ')}` : ''}`).join('\n'),
      models: data.channel.models,
      keys: data.keys.map((item) => `${item.api_key}${item.note ? ` | ${item.note}` : ''}`).join('\n'),
      keyStrategy: data.channel.key_strategy || data.keys[0]?.key_strategy || 'sequential',
      priority: data.channel.priority || 0,
      rpmLimit: data.channel.rpm_limit || 0,
      maxConcurrency: data.channel.max_concurrency || 0,
      costMultiplier: data.channel.cost_multiplier ?? 1,
      dailyCostLimit: data.channel.daily_cost_limit || 0,
      protocolMode: data.channel.protocol_transform_mode || 'auto',
      proxyURL: data.channel.proxy_url || '',
      enabled: data.channel.enabled,
      websockets: Boolean(data.channel.websockets),
      retryOtherKeys: Boolean(data.channel.retry_other_keys_on_failure),
      availableTimeStart: data.channel.available_time_start || '',
      availableTimeEnd: data.channel.available_time_end || '',
      requestRules: requestRulesToForm(data.channel.custom_request_rules),
      modelDiscoveryProtocol: 'auto',
    })
    setOAuthUsage(null)
    setOAuthUsageError('')
    setOAuthUsageLoading(false)
  }

  useEffect(() => {
    if (!snapshot) return
    applyEditorSnapshot(snapshot)
    setBaseRevision(snapshot.channel.revision || 0)
    setChannelConflict(null)
  }, [snapshot])

  const refreshOAuthUsage = async () => {
    if (!channelId || form.authType === 'api_key') return
    setOAuthUsageLoading(true); setOAuthUsageError('')
    try { setOAuthUsage(await fetchOAuthUsage(channelId)) } catch (reason) { setOAuthUsageError(reason instanceof Error ? reason.message : '额度读取失败') }
    finally { setOAuthUsageLoading(false) }
  }

  useEffect(() => {
    setSelectedModelIndexes((current) => new Set([...current].filter((index) => index >= 0 && index < form.models.length)))
  }, [form.models.length])

  const submit = async (event: React.FormEvent) => {
    event.preventDefault()
    if (channelConflict) { setError('请先核对最新版本并选择保留草稿或采用最新配置。'); return }
    if (saving || oauthDraft.isBlocked()) return
    setSaving(true); setError('')
    try {
      const models = normalizeEditorModels(form.models.filter((_, index) => selectedModelIndexes.has(index)))
      const selectedModelNames = new Set(models.map((item) => item.model.toLowerCase()))
      const scheduledCheckModel = (oauthDraft.channel() || snapshot?.channel)?.scheduled_check_model?.trim() || ''
      const customRequestRules = requestRulesToPayload(form.requestRules)
      const apiKeys = form.authType === 'api_key' ? keyRows.filter((item) => item.api_key.trim()).map((item, index) => ({
        api_key: item.api_key.trim(), note: item.note.trim(), allowed_models: item.allowed_models,
        model_scope_empty: item.model_scope_empty, cost_multiplier: requiredMultiplier(item.cost_multiplier, `第 ${index + 1} 把 Key 的成本倍率`),
      })) : []
      for (const [index, key] of apiKeys.entries()) {
        const unavailableModels = key.allowed_models.filter((model) => model !== '*' && !selectedModelNames.has(model.trim().toLowerCase()))
        if (unavailableModels.length) throw new Error(`第 ${index + 1} 把 Key 的模型范围包含未选中的渠道模型：${unavailableModels.join('、')}`)
      }
      const payload: ChannelMutation = {
        name: form.name.trim(), auth_type: form.authType,
        ...(channelId && baseRevision > 0 ? { expected_revision: baseRevision } : {}),
        ...(channelId && form.authType !== 'api_key' ? { expected_oauth_model_revision: oauthDraft.revision() || '' } : {}),
        urls: parseURLs(form.urls), models, api_keys: apiKeys,
        ...(form.authType === 'api_key' ? { key_strategy: form.keyStrategy } : {}),
        priority: Number(form.priority) || 0, rpm_limit: Number(form.rpmLimit) || 0,
        max_concurrency: Number(form.maxConcurrency) || 0, enabled: form.enabled, websockets: form.websockets,
        protocol_transform_mode: form.protocolMode, scheduled_check_enabled: snapshot?.channel.scheduled_check_enabled || false,
        scheduled_check_model: selectedModelNames.has(scheduledCheckModel.toLowerCase()) ? scheduledCheckModel : '', daily_cost_limit: Number(form.dailyCostLimit) || 0,
        cost_multiplier: requiredMultiplier(form.costMultiplier, '渠道默认成本倍率'), proxy_url: form.proxyURL.trim(), retry_other_keys_on_failure: form.retryOtherKeys,
        available_time_start: form.availableTimeStart, available_time_end: form.availableTimeEnd,
        custom_request_rules: customRequestRules, cooldown_detection_rules: snapshot?.channel.cooldown_detection_rules,
      }
      if ((payload.available_time_start && !payload.available_time_end) || (!payload.available_time_start && payload.available_time_end)) throw new Error('可用时段需要同时填写开始和结束时间')
      if (!payload.urls.length) throw new Error('至少填写一个上游 URL')
      if (!payload.models.some((item) => item.model && !item.disabled)) throw new Error('至少勾选一个启用模型')
      if (form.authType === 'api_key' && !payload.api_keys.length) throw new Error('至少填写一个 API Key')
      if (channelId) await updateChannel(channelId, payload); else await createChannel(payload)
      saved()
    } catch (reason) {
      const conflict = reason instanceof APIRequestError && reason.status === 409 ? parseChannelConfigConflict(reason.data) : null
      if (conflict) {
        setChannelConflict(conflict)
        setError('')
      } else {
        setError(reason instanceof Error ? reason.message : '渠道保存失败')
      }
      if (channelId && form.authType !== 'api_key' && reason instanceof APIRequestError && reason.status === 409) await oauthDraft.sync().catch(() => undefined)
    }
    finally { setSaving(false) }
  }

  const resolveChannelConflict = async (useLatest: boolean) => {
    if (!channelId || resolvingConflict) return
    setResolvingConflict(true); setError('')
    try {
      const latest = await getChannelEditor(channelId)
      if (latest.channel.id !== channelId) throw new Error('渠道配置身份不匹配，请重新读取目标渠道。')
      setBaseRevision(latest.channel.revision || 0)
      if (useLatest) applyEditorSnapshot(latest)
      if (form.authType !== 'api_key') await oauthDraft.sync()
      setChannelConflict(null)
      if (!useLatest) setError('已核对最新版本；你的草稿仍保留。再次保存代表确认覆盖草稿涉及的最新配置。')
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : '最新渠道配置读取失败，草稿仍保留')
    } finally {
      setResolvingConflict(false)
    }
  }

  const discoverModels = async () => {
    const urls = parseURLs(form.urls)
    const keys = keyRows.map((item) => item.api_key.trim()).filter(Boolean)
    if (!urls.length || !keys.length) { setError('请先填写上游 URL 和 API Key'); return }
    setDiscovering(true); setError('')
    try {
      const protocol = form.modelDiscoveryProtocol === 'auto' ? undefined : form.modelDiscoveryProtocol
      const result = await fetchChannelModelsPreview({ urls, api_keys: keys, protocol })
      const models = result.models.filter((item) => item.model.trim())
      if (!models.length) throw new Error('上游没有返回可用模型')
      setForm((current) => ({ ...current, models: mergeDiscoveredModels(current.models, models) }))
    } catch (reason) { setError(reason instanceof Error ? reason.message : '模型获取失败') }
    finally { setDiscovering(false) }
  }

  return <Modal title={channelId ? '编辑渠道' : '添加渠道'} close={close} wide>
    {loading ? <LoadingState label="正在加载渠道配置" /> : channelId && !snapshot ? <ErrorState message={observation.error.includes('channel_not_found') ? `渠道 #${channelId} 不存在或已删除，请重新选择。` : observation.error || '渠道配置暂不可用，请重新读取。'} retry={observation.refresh} /> : <form className="console-form channel-editor-form" onSubmit={submit}>
      {error && <div className="modal-error inline-error">{error}</div>}
      {channelConflict && <div className="oauth-draft-conflict" role="alert">
        <p>渠道配置已在其他窗口更新（当前 revision {channelConflict.current_revision}）。涉及：{channelConflictFieldLabels(channelConflict.changed_fields).join('、') || '配置版本'}。当前草稿和 Key 输入均已保留。</p>
        <div><button type="button" className="secondary-button" disabled={resolvingConflict} onClick={() => void resolveChannelConflict(false)}>{resolvingConflict ? '核对中' : '保留草稿并核对最新版本'}</button><button type="button" className="secondary-button" disabled={resolvingConflict} onClick={() => void resolveChannelConflict(true)}>使用最新配置</button></div>
      </div>}
      {oauthDraft.syncing && <p role="status" className="form-help">正在核对刷新后的渠道配置，当前草稿已保留。</p>}
      {oauthDraft.error && <div className="oauth-draft-conflict" role="alert"><p>{oauthDraft.error}</p><button type="button" className="secondary-button" onClick={() => void oauthDraft.sync().catch(() => undefined)}>重新核对渠道配置</button></div>}
      {oauthDraft.conflict && <div className="oauth-draft-conflict" role="alert"><p>模型草稿与最新配置同时发生变化，请选择要保存的模型。其他草稿内容均已保留。</p><div><button type="button" className="secondary-button" onClick={() => oauthDraft.chooseModels(true)}>使用最新模型</button><button type="button" className="secondary-button" onClick={() => oauthDraft.chooseModels(false)}>保留模型草稿</button></div></div>}
      <div className="form-grid">
        <label>渠道名称<input required value={form.name} onChange={(event) => setForm({ ...form, name: event.target.value })} /></label>
        <label>认证类型<select value={form.authType} onChange={(event) => setForm({ ...form, authType: event.target.value })} disabled={Boolean(channelId && snapshot?.channel.auth_type !== 'api_key')}><option value="api_key">API Key</option><option value="codex_oauth">Codex OAuth</option><option value="antigravity_oauth">Antigravity OAuth</option></select></label>
        <label>协议转换<select value={form.protocolMode} onChange={(event) => setForm({ ...form, protocolMode: event.target.value })}><option value="auto">自动协商</option><option value="local">本地转换</option><option value="upstream">上游原生</option></select></label>
        <label>Key 分配<select value={form.keyStrategy} onChange={(event) => setForm({ ...form, keyStrategy: event.target.value })} disabled={form.authType !== 'api_key'}><option value="sequential">顺序</option><option value="round_robin">轮询</option></select></label>
        <label>优先级<input type="number" value={form.priority} onChange={(event) => setForm({ ...form, priority: Number(event.target.value) })} /></label>
        <label>渠道默认倍率<input required type="number" min="0" step="0.01" value={form.costMultiplier} onChange={(event) => setForm({ ...form, costMultiplier: event.target.value === '' ? '' : Number(event.target.value) })} /><small>{form.authType === 'api_key' ? '新 Key 的初始值，实际费用按 Key 计算' : form.costMultiplier === 0 ? '免费，不计入有效费用' : '用于该 OAuth 渠道的有效费用'}</small></label>
        <label>RPM 限制<input type="number" min="0" value={form.rpmLimit} onChange={(event) => setForm({ ...form, rpmLimit: Number(event.target.value) })} /></label>
        <label>最大并发<input type="number" min="0" value={form.maxConcurrency} onChange={(event) => setForm({ ...form, maxConcurrency: Number(event.target.value) })} /></label>
        <label>每日费用限额<input type="number" min="0" step="0.01" value={form.dailyCostLimit} onChange={(event) => setForm({ ...form, dailyCostLimit: Number(event.target.value) })} /></label>
        <label>可用开始<input type="time" value={form.availableTimeStart} onChange={(event) => setForm({ ...form, availableTimeStart: event.target.value })} /></label>
        <label>可用结束<input type="time" value={form.availableTimeEnd} onChange={(event) => setForm({ ...form, availableTimeEnd: event.target.value })} /></label>
        <label>渠道代理<input value={form.proxyURL} onChange={(event) => setForm({ ...form, proxyURL: event.target.value })} placeholder="留空使用环境代理" /></label>
      </div>
      {channelId && form.authType !== 'api_key' && <ChannelOAuthRecoveryPanel key={`${channelId}:${form.authType}`} channelId={channelId} authType={form.authType} disabled={saving || oauthDraft.syncing || Boolean(oauthDraft.error) || Boolean(oauthDraft.conflict)} onBusy={oauthDraft.setCredentialBusy} onSettled={oauthDraft.sync} />}
      {channelId && form.authType !== 'api_key' && <OAuthUsagePanel usage={oauthUsage} loading={oauthUsageLoading} error={oauthUsageError} refresh={() => void refreshOAuthUsage()} />}
      <div className="form-help">可用时段按服务器本地时间判断；留空表示全天，开始晚于结束时按跨午夜窗口处理。窗口外渠道不会参与路由或定时巡检。</div>
      <label className="textarea-field">上游 URL<textarea required rows={3} value={form.urls} onChange={(event) => setForm({ ...form, urls: event.target.value })} placeholder="每行一个；可写 URL | anthropic, openai" /></label>
      {form.authType === 'api_key' ? <KeyRowsEditor rows={keyRows} models={form.models.filter((_, index) => selectedModelIndexes.has(index))} defaultMultiplier={form.costMultiplier} onChange={setKeyRows} /> : <div className="form-help">OAuth 渠道不在这里手填密钥，请使用顶部"导入凭证"导入 Codex 或 Antigravity 凭证文件。</div>}
      {form.authType === 'api_key' && <div className="model-discovery-action">
        <div>
          <strong>自动获取模型</strong>
          <span>获取结果作为候选模型加入列表；勾选需要保留的模型后再保存渠道。</span>
        </div>
        <div className="model-discovery-controls">
          <label>发现协议<select value={form.modelDiscoveryProtocol} onChange={(event) => setForm({ ...form, modelDiscoveryProtocol: event.target.value })}><option value="auto">自动尝试</option><option value="openai">OpenAI</option><option value="anthropic">Anthropic</option><option value="codex">Codex</option><option value="gemini">Gemini</option></select></label>
          <button className="secondary-button" type="button" onClick={() => void discoverModels()} disabled={discovering || !form.urls.trim() || !keyRows.some((row) => row.api_key.trim())}>{discovering ? <RefreshCw className="spin" size={15} /> : <Sparkles size={15} />}{discovering ? '获取中' : '获取模型'}</button>
        </div>
      </div>}
      <EditableModelList models={form.models} selected={selectedModelIndexes} onSelectionChange={setSelectedModelIndexes} onChange={(models) => setForm((current) => ({ ...current, models }))} />
      <CustomRequestRulesEditor value={form.requestRules} onChange={(requestRules) => setForm((current) => ({ ...current, requestRules }))} />
      <div className="checkbox-grid"><label className="checkbox-field"><input type="checkbox" checked={form.enabled} onChange={(event) => setForm({ ...form, enabled: event.target.checked })} />启用渠道</label><label className="checkbox-field"><input type="checkbox" checked={form.websockets} onChange={(event) => setForm({ ...form, websockets: event.target.checked })} />WebSocket</label><label className="checkbox-field"><input type="checkbox" checked={form.retryOtherKeys} onChange={(event) => setForm({ ...form, retryOtherKeys: event.target.checked })} />失败时尝试其他 Key</label></div>
      <footer><button className="secondary-button" type="button" onClick={close}>取消</button><button className="primary-button" type="submit" disabled={saving || oauthDraft.blocked}>{saving ? <RefreshCw className="spin" size={15} /> : null}{saving ? '保存中' : '保存渠道'}</button></footer>
    </form>}
  </Modal>
}

function CustomRequestRulesEditor({ value, onChange }: { value: RequestRulesForm; onChange: (value: RequestRulesForm) => void }) {
  const ruleCount = value.headers.length + value.body.length
  const updateHeader = (index: number, patch: Partial<HeaderRuleForm>) => onChange({ ...value, headers: value.headers.map((rule, itemIndex) => itemIndex === index ? { ...rule, ...patch } : rule) })
  const updateBody = (index: number, patch: Partial<BodyRuleForm>) => onChange({ ...value, body: value.body.map((rule, itemIndex) => itemIndex === index ? { ...rule, ...patch } : rule) })

  return <details className="advanced-request-settings">
    <summary><span className="advanced-request-summary"><Settings2 size={16} /><span><strong>高级请求设置</strong><small>请求头覆盖、参数覆盖与安全透传</small></span></span><span className="advanced-request-count">{ruleCount ? `${ruleCount} 条规则` : '未配置'}</span></summary>
    <div className="advanced-request-content">
      <p className="form-help">低频高级选项，默认不改变请求。普通请求头会按安全策略透传；协议转换选择"上游原生"可进行协议级透传。认证头由系统托管，不能通过这里覆盖。</p>
      <section className="advanced-rule-group">
        <header><div><strong>请求头规则</strong><small>按顺序删除、覆盖或追加上游请求头，最多 {maxCustomRuleEntries} 条</small></div><button className="text-button" type="button" disabled={value.headers.length >= maxCustomRuleEntries} title={value.headers.length >= maxCustomRuleEntries ? `最多添加 ${maxCustomRuleEntries} 条请求头规则` : '添加请求头规则'} onClick={() => onChange({ ...value, headers: [...value.headers, { action: 'override', name: '', value: '' }] })}><Plus size={14} />添加请求头</button></header>
        {value.headers.length === 0 ? <div className="advanced-rule-empty">未配置请求头规则</div> : <div className="advanced-rule-list">{value.headers.map((rule, index) => <div className="advanced-rule-row" key={`header-${index}`}>
          <select value={rule.action} onChange={(event) => updateHeader(index, { action: event.target.value as ChannelHeaderRuleAction })} aria-label={`第 ${index + 1} 条请求头动作`}><option value="override">覆盖</option><option value="append">追加</option><option value="remove">删除</option></select>
          <input value={rule.name} onChange={(event) => updateHeader(index, { name: event.target.value })} placeholder="请求头名称，例如 X-Api-Version" aria-label={`第 ${index + 1} 条请求头名称`} />
          <input value={rule.value} onChange={(event) => updateHeader(index, { value: event.target.value })} placeholder={rule.action === 'remove' ? '留空删除整个请求头；填写值可删除逗号分隔项' : '请求头值'} aria-label={`第 ${index + 1} 条请求头值`} />
          <button className="icon-button icon-button--surface danger-button" type="button" onClick={() => onChange({ ...value, headers: value.headers.filter((_, itemIndex) => itemIndex !== index) })} aria-label={`删除第 ${index + 1} 条请求头规则`} title="删除规则"><Trash2 size={15} /></button>
        </div>)}</div>}
      </section>
      <section className="advanced-rule-group">
        <header><div><strong>JSON 参数规则</strong><small>使用点号路径覆盖或删除请求体字段，最多 {maxCustomRuleEntries} 条</small></div><button className="text-button" type="button" disabled={value.body.length >= maxCustomRuleEntries} title={value.body.length >= maxCustomRuleEntries ? `最多添加 ${maxCustomRuleEntries} 条参数规则` : '添加 JSON 参数规则'} onClick={() => onChange({ ...value, body: [...value.body, { action: 'override', path: '', value: '' }] })}><Plus size={14} />添加参数</button></header>
        {value.body.length === 0 ? <div className="advanced-rule-empty">未配置参数规则</div> : <div className="advanced-rule-list">{value.body.map((rule, index) => <div className="advanced-rule-row advanced-rule-row--body" key={`body-${index}`}>
          <select value={rule.action} onChange={(event) => updateBody(index, { action: event.target.value as ChannelBodyRuleAction, ...(event.target.value === 'remove' ? { value: '' } : {}) })} aria-label={`第 ${index + 1} 条参数动作`}><option value="override">覆盖</option><option value="remove">删除</option></select>
          <input value={rule.path} onChange={(event) => updateBody(index, { path: event.target.value })} placeholder="参数路径，例如 thinking.budget_tokens" aria-label={`第 ${index + 1} 条参数路径`} />
          <textarea rows={1} value={rule.value} disabled={rule.action === 'remove'} onChange={(event) => updateBody(index, { value: event.target.value })} placeholder={'JSON 值，例如 "text"、8192 或 {"enabled":true}'} aria-label={`第 ${index + 1} 条参数值`} />
          <button className="icon-button icon-button--surface danger-button" type="button" onClick={() => onChange({ ...value, body: value.body.filter((_, itemIndex) => itemIndex !== index) })} aria-label={`删除第 ${index + 1} 条参数规则`} title="删除规则"><Trash2 size={15} /></button>
        </div>)}</div>}
      </section>
    </div>
  </details>
}

function requestRulesToForm(raw?: ChannelRequestRules): RequestRulesForm {
  if (!raw) return emptyRequestRules()
  return {
    headers: Array.isArray(raw.headers) ? raw.headers.map((rule) => ({ action: rule.action, name: rule.name || '', value: rule.value || '' })) : [],
    body: Array.isArray(raw.body) ? raw.body.map((rule) => ({ action: rule.action, path: rule.path || '', value: rule.action === 'remove' ? '' : jsonEditorValue(rule.value) })) : [],
  }
}

function jsonEditorValue(value: unknown): string {
  if (typeof value === 'undefined') return ''
  try { return JSON.stringify(value) } catch { return '' }
}

function requestRulesToPayload(form: RequestRulesForm): ChannelRequestRules | undefined {
  if (form.headers.length > maxCustomRuleEntries) throw new Error(`请求头规则最多 ${maxCustomRuleEntries} 条`)
  if (form.body.length > maxCustomRuleEntries) throw new Error(`参数规则最多 ${maxCustomRuleEntries} 条`)
  const headers = form.headers.map((rule, index) => {
    const name = rule.name.trim()
    if (!name) throw new Error(`请求头规则 ${index + 1} 的名称不能为空`)
    return { action: rule.action, name, ...(rule.value ? { value: rule.value } : {}) }
  })
  const body = form.body.map((rule, index) => {
    const path = rule.path.trim()
    if (!path) throw new Error(`参数规则 ${index + 1} 的路径不能为空`)
    if (rule.action === 'remove') return { action: rule.action, path }
    const raw = rule.value.trim()
    if (!raw) throw new Error(`参数规则 ${index + 1} 需要填写 JSON 值`)
    let parsed: unknown
    try { parsed = JSON.parse(raw) } catch { throw new Error(`参数规则 ${index + 1} 的值不是有效 JSON`) }
    return { action: rule.action, path, value: parsed }
  })
  if (!headers.length && !body.length) return undefined
  return { ...(headers.length ? { headers } : {}), ...(body.length ? { body } : {}) }
}

function EditableModelList({ models, selected, onSelectionChange, onChange }: { models: ChannelModel[]; selected: Set<number>; onSelectionChange: (selected: Set<number>) => void; onChange: (models: ChannelModel[]) => void }) {
  const [query, setQuery] = useState('')
  const visibleIndexes = useMemo(() => {
    const needle = query.trim().toLowerCase()
    return models.reduce<number[]>((indexes, item, index) => {
      if (!needle || item.model.toLowerCase().includes(needle) || (item.redirect_model || '').toLowerCase().includes(needle)) indexes.push(index)
      return indexes
    }, [])
  }, [models, query])
  const update = (index: number, patch: Partial<ChannelModel>) => onChange(models.map((item, itemIndex) => itemIndex === index ? { ...item, ...patch } : item))
  const remove = (index: number) => {
    onChange(models.filter((_, itemIndex) => itemIndex !== index))
    onSelectionChange(new Set([...selected].filter((itemIndex) => itemIndex !== index).map((itemIndex) => itemIndex > index ? itemIndex - 1 : itemIndex)))
  }
  const removeUnselected = () => {
    if (selected.size === models.length) return
    onChange(models.filter((_, index) => selected.has(index)))
    onSelectionChange(new Set(Array.from({ length: selected.size }, (_, index) => index)))
  }
  const add = () => {
    setQuery('')
    onChange([...models, { model: '', redirect_model: '' }])
    onSelectionChange(new Set(selected).add(models.length))
  }
  const allVisibleSelected = visibleIndexes.length > 0 && visibleIndexes.every((index) => selected.has(index))
  const toggleVisible = () => {
    const next = new Set(selected)
    if (allVisibleSelected) visibleIndexes.forEach((index) => next.delete(index))
    else visibleIndexes.forEach((index) => next.add(index))
    onSelectionChange(next)
  }
  const unselectedCount = models.length - selected.size
  return <section className="selection-panel discovered-model-panel">
    <header><div><strong>渠道模型</strong><span>{models.length ? `${models.length} 个候选，已勾选 ${selected.size} 个；保存时只提交勾选模型` : '尚未配置模型'}</span></div><div className="model-list-actions"><button className="text-button" type="button" onClick={toggleVisible} disabled={!visibleIndexes.length}>{allVisibleSelected ? '取消当前结果' : '全选搜索结果'}</button>{selected.size > 0 && <button className="text-button" type="button" onClick={() => onSelectionChange(new Set())}>清空选择</button>}{unselectedCount > 0 && <button className="text-button danger-text-button" type="button" onClick={removeUnselected}><Trash2 size={14} />移除未选 ({unselectedCount})</button>}<button className="text-button" type="button" onClick={add}><Plus size={14} />添加模型</button></div></header>
    {models.length ? <><div className="model-selection-toolbar"><label className="search-field selection-search"><Search size={15} /><input value={query} onChange={(event) => setQuery(event.target.value)} placeholder="搜索模型或映射名称" aria-label="搜索渠道模型" /><span>{visibleIndexes.length}/{models.length}</span></label><small>已跨搜索保留 {selected.size} 个勾选</small></div>{visibleIndexes.length ? <div className="editable-model-list">{visibleIndexes.map((index) => { const item = models[index]; return <div className="editable-model-row" key={index}><input type="checkbox" checked={selected.has(index)} onChange={() => { const next = new Set(selected); if (next.has(index)) next.delete(index); else next.add(index); onSelectionChange(next) }} aria-label={`保存模型 ${item.model || index + 1}`} /><input value={item.model} onChange={(event) => update(index, { model: event.target.value })} placeholder="对外模型名" aria-label={`第 ${index + 1} 个对外模型`} /><span aria-hidden="true">→</span><input value={item.redirect_model || ''} onChange={(event) => update(index, { redirect_model: event.target.value })} placeholder="映射到上游模型（可选）" aria-label={`第 ${index + 1} 个上游映射`} /><button className="icon-button icon-button--surface danger-button" type="button" onClick={() => remove(index)} aria-label={`删除模型 ${item.model || index + 1}`} title="删除模型"><Trash2 size={15} /></button></div> })}</div> : <span className="selection-empty">没有匹配"{query.trim()}"的模型，已勾选的其他模型仍会保留。</span>}</> : <span className="selection-empty">填写 URL 和 API Key 后点击"获取模型"，也可以直接添加模型。</span>}
  </section>
}

function mergeDiscoveredModels(existing: ChannelModel[], discovered: ChannelModel[]): ChannelModel[] {
  const result = [...existing]
  const seen = new Set(existing.map((item) => item.model.trim().toLowerCase()).filter(Boolean))
  for (const item of discovered) {
    const model = item.model.trim()
    if (!model || seen.has(model.toLowerCase())) continue
    seen.add(model.toLowerCase())
    result.push({ model, redirect_model: item.redirect_model || '' })
  }
  return result
}

function normalizeEditorModels(models: ChannelModel[]): ChannelModel[] {
  const seen = new Set<string>()
  return models.map((item) => ({
    model: item.model.trim(),
    redirect_model: item.redirect_model?.trim() || '',
    disabled: Boolean(item.disabled),
  })).filter((item) => {
    const key = item.model.toLowerCase()
    if (!key || seen.has(key)) return false
    seen.add(key)
    return true
  })
}

function parseURLs(value: string): ChannelURL[] { return splitRows(value).map((row) => { const [url, protocolText] = row.split('|').map((item) => item.trim()); return { url, ...(protocolText ? { protocols: protocolText.split(',').map((item) => item.trim()).filter(Boolean) } : {}) } }).filter((item) => item.url) }
function parseKeys(value: string): ChannelMutation['api_keys'] { return splitRows(value).map((row) => { const [api_key, note = ''] = row.split('|').map((item) => item.trim()); return { api_key, note } }).filter((item) => item.api_key) }
function splitRows(value: string): string[] { return value.split('\n').map((item) => item.trim()).filter(Boolean) }

function isCooling(channel: Channel): boolean {
  return Boolean(channel.cooldown_remaining_ms || channel.key_cooldowns?.some((item) => item.cooldown_remaining_ms) || channel.model_cooldowns?.some((item) => item.cooldown_remaining_ms))
}

function cooldownSummary(channel: Channel): string {
  const keyCount = channel.key_cooldowns?.filter((item) => Boolean(item.cooldown_remaining_ms)).length || 0
  const modelCount = channel.model_cooldowns?.filter((item) => Boolean(item.cooldown_remaining_ms)).length || 0
  const parts = [channel.cooldown_remaining_ms ? '渠道冷却' : '', keyCount ? `${keyCount} 个 Key 冷却` : '', modelCount ? `${modelCount} 个模型冷却` : ''].filter(Boolean)
  return parts.length ? parts.join('；') : '存在冷却状态'
}

function protocolMode(mode: string): string {
  if (mode === 'local') return '本地协议转换'
  if (mode === 'upstream') return '上游原生协议'
  return '自动协议协商'
}

function snapshotToMutation(snapshot: ChannelEditorSnapshot, name: string): ChannelMutation {
  const channel = snapshot.channel
  return {
    name,
    auth_type: channel.auth_type,
    api_keys: snapshot.keys.map((item) => ({ api_key: item.api_key, note: item.note, allowed_models: item.allowed_models, model_scope_empty: item.model_scope_empty, cost_multiplier: item.cost_multiplier, disabled: item.disabled })),
    key_strategy: channel.key_strategy || snapshot.keys[0]?.key_strategy || 'sequential',
    urls: channel.urls,
    priority: channel.priority || 0,
    rpm_limit: channel.rpm_limit || 0,
    max_concurrency: channel.max_concurrency || 0,
    models: channel.models,
    enabled: channel.enabled,
    websockets: Boolean(channel.websockets),
    protocol_transform_mode: channel.protocol_transform_mode || 'auto',
    scheduled_check_enabled: Boolean(channel.scheduled_check_enabled),
    scheduled_check_model: channel.scheduled_check_model || '',
    available_time_start: channel.available_time_start || '',
    available_time_end: channel.available_time_end || '',
    daily_cost_limit: channel.daily_cost_limit || 0,
    cost_multiplier: channel.cost_multiplier ?? 1,
    proxy_url: channel.proxy_url || '',
    retry_other_keys_on_failure: Boolean(channel.retry_other_keys_on_failure),
    custom_request_rules: channel.custom_request_rules,
    cooldown_detection_rules: channel.cooldown_detection_rules,
  }
}
