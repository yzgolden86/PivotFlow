import { readResourceTarget, resolveResourceTarget } from './routeNavigation'
import { useResourceListNavigation } from './useResourceListNavigation'
import { useResourceTargetFocus } from './useResourceTargetFocus'
import ResourceNavigationStatus from './ResourceNavigationStatus'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Copy, ExternalLink, FileInput, FileSearch, Globe2, MoreHorizontal, Network, Pencil, Plus, Power, Radar, RefreshCw, Search, Trash2, UserPlus } from 'lucide-react'
import { createSite, deleteSite, getSiteInventory, isAbortError, peekSiteInventory, probeSite, updateSite } from '../api'
import type { Site, SiteAccount, SiteCascadeResult } from '../types'
import { EmptyState, ErrorState, LoadingState, OperationNotice, PageHeader, Pagination, SecretInput, SelectionSummary } from './shared'
import { Modal, siteConfiguredCheckinURL, StatusBadge, siteErrorMessage } from './siteShared'
import { siteCheckinMethodHint } from './siteCheckinMethod'
import { useLocation } from 'react-router-dom'
import { credentialLabel, credentialOptions, normalizeCredentialType, platformSupportsCheckin, type CredentialType } from '../siteCredentials'
import { buildSiteAccountIndex } from './siteAccountIndex'
import ResourceDetails, { DetailList, DetailURL, detailDate } from './ResourceDetails'
import { listWindow } from './listWindow'
import { batchNoticeTone, countBatchOutcomes, probeNotice, type NoticeTone } from './batchOutcome'
import { useSiteTaskCompletion } from './SiteTaskProgress'
import './resourceListRefinement.css'

type SiteForm = {
  name: string; base_url: string; platform: string; timezone: string; use_system_proxy: boolean; proxy_url: string; external_checkin_url: string; enabled: boolean
  addAccount: boolean; accountLabel: string; credentialType: CredentialType; credential: string; username: string; password: string; userId: number; refreshToken: string; expiresAt: string
  autoCheckin: boolean; autoRefresh: boolean
}
const emptyForm: SiteForm = {
  name: '', base_url: '', platform: 'unknown', timezone: 'Asia/Shanghai', use_system_proxy: true, proxy_url: '', external_checkin_url: '', enabled: true,
  addAccount: true, accountLabel: '主账号', credentialType: 'username_password', credential: '', username: '', password: '', userId: 0, refreshToken: '', expiresAt: '', autoCheckin: true, autoRefresh: true,
}

const PLATFORM_OPTIONS = [
  ['unknown', '自动识别'], ['new-api-family', 'New API 家族'], ['one-api', 'One API'], ['one-hub', 'OneHub'], ['done-hub', 'DoneHub'],
  ['veloera', 'Veloera'], ['anyrouter', 'AnyRouter'], ['sub2api', 'Sub2API'], ['voapi', 'VoAPI'], ['axon-hub', 'AxonHub'],
  ['openai-compatible', 'OpenAI Compatible'],
] as const

export default function SitesPage() {
  const taskCompletion = useSiteTaskCompletion()
  const initialInventory = peekSiteInventory()
  const location = useLocation()
  const query = useMemo(() => new URLSearchParams(location.search), [location.search])
  const querySearch = query.get('search') || ''
  const target = useMemo(() => readResourceTarget(location.search, 'site'), [location.search])
  const focusSiteId = target.id
  const [sites, setSites] = useState<Site[]>(() => initialInventory?.sites || [])
  const [accounts, setAccounts] = useState<SiteAccount[]>(() => initialInventory?.accounts || [])
  const navigation = useResourceListNavigation('sites', { search: querySearch, sort: 'newest', page: 1, pageSize: 50 }, query.has('search') ? { search: querySearch, page: 1 } : {})
  const { search, sort, page, pageSize } = navigation.view
  const setSearch = useCallback((value: string) => navigation.setView((view) => ({ ...view, search: value, page: 1 })), [navigation.setView])
  const setSort = useCallback((value: string) => navigation.setView((view) => ({ ...view, sort: value })), [navigation.setView])
  const setPage = useCallback((value: number) => navigation.setView((view) => view.page === value ? view : ({ ...view, page: value })), [navigation.setView])
  const setPageSize = (value: number) => navigation.setView((view) => ({ ...view, pageSize: value, page: 1 }))
  const [loading, setLoading] = useState(!initialInventory)
  const [error, setError] = useState('')
  const [inventoryLoading, setInventoryLoading] = useState(true)
  const [inventoryError, setInventoryError] = useState('')
  const inventoryRead = useRef<{ controller: AbortController; timer: number } | null>(null)
  const inventoryGeneration = useRef(0)
  const [notice, setNotice] = useState('')
  const [noticeTone, setNoticeTone] = useState<NoticeTone>('success')
  const [busyId, setBusyId] = useState<number | null>(null)
  const [selected, setSelected] = useState<Set<number>>(new Set())
  const [batchBusy, setBatchBusy] = useState(false)
  const [refreshing, setRefreshing] = useState(false)
  const [editing, setEditing] = useState<Site | null | undefined>(undefined)
  const [details, setDetails] = useState<Site | null>(null)
  const [form, setForm] = useState<SiteForm>(emptyForm)
  const [saving, setSaving] = useState(false)
  const rowRefs = useRef(new Map<number, HTMLElement>())
  useEffect(() => { setEditing(undefined); setDetails(null) }, [navigation.entryKey])

  const load = useCallback(async (signal?: AbortSignal, options: { silent?: boolean; force?: boolean } = {}) => {
    if (signal?.aborted) return
    inventoryRead.current?.controller.abort()
    if (inventoryRead.current) window.clearTimeout(inventoryRead.current.timer)
    const generation = ++inventoryGeneration.current
    const controller = new AbortController()
    const cancel = () => controller.abort()
    signal?.addEventListener('abort', cancel, { once: true })
    const current = () => !controller.signal.aborted && generation === inventoryGeneration.current
    if (!options.silent && !peekSiteInventory()) setLoading(true)
    setError(''); setInventoryError(''); setInventoryLoading(true)
    let confirmed = false
    const timer = window.setTimeout(() => {
      if (current()) {
        if (!confirmed) setInventoryError('读取超过 12 秒，请重试定位。')
        setError('读取超过 12 秒，请重试当前列表。'); setInventoryLoading(false); setLoading(false)
      }
      controller.abort()
    }, 12_000)
    inventoryRead.current = { controller, timer }
    try {
      const data = await getSiteInventory(controller.signal, { force: options.force })
      if (!current()) return
      confirmed = true
      setSites(data.sites); setAccounts(data.accounts); setInventoryLoading(false); setLoading(false)
      setSelected((selection) => new Set([...selection].filter((id) => data.sites.some((item) => item.id === id))))
    } catch (reason) {
      if (current() && !isAbortError(reason)) { setError(siteErrorMessage(reason)); if (!confirmed) setInventoryError(siteErrorMessage(reason)) }
    } finally {
      window.clearTimeout(timer); signal?.removeEventListener('abort', cancel)
      if (current()) { setInventoryLoading(false); setLoading(false) }
      if (inventoryRead.current?.controller === controller) inventoryRead.current = null
    }
  }, [])
  useEffect(() => () => { inventoryGeneration.current++; inventoryRead.current?.controller.abort(); if (inventoryRead.current) window.clearTimeout(inventoryRead.current.timer) }, [])

  useEffect(() => { const controller = new AbortController(); void load(controller.signal); return () => controller.abort() }, [load])
  useEffect(() => { if (!taskCompletion) return; const timer = setTimeout(() => void load(undefined, { silent: true, force: true }), 500); return () => clearTimeout(timer) }, [taskCompletion, load])
  const accountIndex = useMemo(() => buildSiteAccountIndex(accounts), [accounts])
  const visible = useMemo(() => {
    const filtered = sites.filter((site) => !search.trim() || [site.name, site.base_url, site.platform].some((value) => value.toLowerCase().includes(search.trim().toLowerCase())))
    return [...filtered].sort((left, right) => {
      if (sort === 'name') return left.name.localeCompare(right.name, 'zh-CN')
      if (sort === 'enabled') return Number(right.enabled) - Number(left.enabled) || left.name.localeCompare(right.name, 'zh-CN')
      if (sort === 'health') {
        const leftHealthy = accountIndex.get(left.id)?.healthy ?? 0
        const rightHealthy = accountIndex.get(right.id)?.healthy ?? 0
        return rightHealthy - leftHealthy || left.name.localeCompare(right.name, 'zh-CN')
      }
      return right.id - left.id
    })
  }, [accountIndex, search, sites, sort])
  const pagedVisible = useMemo(() => {
    const current = listWindow(visible.length, page, pageSize)
    return visible.slice(current.start, current.end)
  }, [page, pageSize, visible])
  const healthy = accounts.filter((account) => account.status === 'healthy').length

  useEffect(() => {
    if (inventoryLoading || inventoryError) return
    const pages = Math.max(1, Math.ceil(visible.length / pageSize))
    if (page > pages) setPage(pages)
  }, [inventoryLoading, inventoryError, page, pageSize, visible.length, setPage])

  const targetResult = resolveResourceTarget({ target, allIds: sites.map((item) => item.id), visibleIds: visible.map((item) => item.id), pageSize, loading: inventoryLoading, error: inventoryError })
  useResourceTargetFocus(target, targetResult, page, setPage, rowRefs, navigation, editing === undefined && !details)
  useEffect(() => {
    if (loading || (targetResult.status === 'found' && !navigation.hasHandled(`site:${target.id}`))) return
    return navigation.restore()
  }, [loading, navigation.hasHandled, navigation.restore, target.id, targetResult.status])

  const openForm = (site?: Site) => {
    setError('')
    setEditing(site || null)
    setForm(site ? {
      ...emptyForm, name: site.name, base_url: site.base_url, platform: site.platform, timezone: site.timezone,
      use_system_proxy: site.use_system_proxy, proxy_url: site.proxy_url || '', external_checkin_url: site.external_checkin_url || '', enabled: site.enabled, addAccount: false,
    } : { ...emptyForm })
  }

  const save = async (event: React.FormEvent) => {
    event.preventDefault(); setSaving(true); setError('')
    try {
      if (editing) {
        await updateSite(editing.id, {
          name: form.name, base_url: form.base_url, platform: form.platform, timezone: form.timezone,
          use_system_proxy: form.use_system_proxy, proxy_url: form.proxy_url, external_checkin_url: form.external_checkin_url, enabled: form.enabled,
        })
      } else {
		const credential = form.credentialType === 'username_password'
			? { username: form.username.trim(), password: form.password }
			: form.credentialType === 'api_key'
				? { api_key: form.credential }
				: form.credentialType === 'cookie'
					? { cookie: form.credential, user_id: form.userId }
				: { access_token: form.credential, ...(form.userId > 0 ? { user_id: form.userId } : {}), ...(form.platform === 'sub2api' && form.refreshToken.trim() ? { refresh_token: form.refreshToken.trim() } : {}), ...(form.platform === 'sub2api' && /^\d+$/.test(form.expiresAt.trim()) ? { expires_at: Number(form.expiresAt.trim()) } : {}) }
		await createSite({
			name: form.name, base_url: form.base_url, platform: form.platform, timezone: form.timezone,
			use_system_proxy: form.use_system_proxy, proxy_url: form.proxy_url, external_checkin_url: form.external_checkin_url, tags: [],
			...(form.addAccount ? { account: {
				label: form.accountLabel.trim() || '主账号', credential_type: form.credentialType, credential,
				enabled: true, auto_checkin: form.credentialType === 'api_key' || !platformSupportsCheckin(form.platform) ? false : form.autoCheckin,
				auto_refresh: form.credentialType === 'api_key' ? false : form.autoRefresh, timezone: form.timezone,
			} } : {}),
		})
      }
		setEditing(undefined); setNotice(editing ? '站点已更新' : form.addAccount ? '站点和主账号已添加' : '站点已添加'); setNoticeTone('success'); await load(undefined, { silent: true, force: true })
    } catch (reason) {
      setError(siteErrorMessage(reason))
    }
    finally { setSaving(false) }
  }

  // 级联会改动用户没直接点的行，必须说出来，不能静默变更。
  const siteToggleNotice = (wasEnabled: boolean, cascade?: SiteCascadeResult) => {
    const base = wasEnabled ? '站点已停用' : '站点已启用'
    if (!cascade || (!cascade.accounts && !cascade.channels)) return base
    const verb = cascade.enabled ? '恢复' : '停用'
    const parts: string[] = []
    if (cascade.accounts) parts.push(`${cascade.accounts} 个账号`)
    if (cascade.channels) parts.push(`${cascade.channels} 个渠道`)
    const tail = cascade.enabled ? '（此前手动停用的保持不变）' : ''
    return `${base}，已连带${verb} ${parts.join('、')}${tail}`
  }

  const execute = async (site: Site, action: 'probe' | 'toggle' | 'delete') => {
    if (action === 'delete' && !window.confirm(`永久删除站点“${site.name}”、全部账号及同步生成的渠道？手工渠道不受影响，此操作无法撤销。`)) return
    setBusyId(site.id); setError(''); setNotice('')
    try {
      if (action === 'probe') {
        const result = await probeSite(site.id)
        const nextNotice = probeNotice(result)
        setNotice(nextNotice.message)
        setNoticeTone(nextNotice.tone)
      }
      if (action === 'toggle') {
        const updated = await updateSite(site.id, { enabled: !site.enabled })
        setNotice(siteToggleNotice(site.enabled, updated.cascade))
        setNoticeTone('success')
      }
      if (action === 'delete') { await deleteSite(site.id); setNotice('站点已删除'); setNoticeTone('success') }
      await load(undefined, { silent: true, force: true })
    } catch (reason) { setError(siteErrorMessage(reason)) }
    finally { setBusyId(null) }
  }

  const toggleSelected = (id: number) => setSelected((current) => {
    const next = new Set(current)
    if (next.has(id)) next.delete(id); else next.add(id)
    return next
  })
  const allVisibleSelected = pagedVisible.length > 0 && pagedVisible.every((site) => selected.has(site.id))
  const toggleAllVisible = () => setSelected((current) => {
    const next = new Set(current)
    if (allVisibleSelected) pagedVisible.forEach((site) => next.delete(site.id)); else pagedVisible.forEach((site) => next.add(site.id))
    return next
  })

  const runBatch = async (action: 'proxy_on' | 'proxy_off' | 'enable' | 'disable' | 'delete') => {
    const targets = sites.filter((site) => selected.has(site.id))
    if (!targets.length) return
    if (action === 'delete' && !window.confirm(`永久删除选中的 ${targets.length} 个站点、全部账号及同步生成的渠道？手工渠道不受影响，此操作无法撤销。`)) return
    setBatchBusy(true); setError(''); setNotice('')
    const outcomes: string[] = []
    let cascadeAccounts = 0
    let cascadeChannels = 0
    await runLimited(targets, async (site) => {
      try {
        if (action === 'delete') await deleteSite(site.id)
        else if (action === 'proxy_on' || action === 'proxy_off') await updateSite(site.id, { use_system_proxy: action === 'proxy_on' })
        else {
          const updated = await updateSite(site.id, { enabled: action === 'enable' })
          cascadeAccounts += updated.cascade?.accounts || 0
          cascadeChannels += updated.cascade?.channels || 0
        }
        outcomes.push('success')
      } catch { outcomes.push('failed') }
    })
    const counts = countBatchOutcomes(outcomes)
    let summary = counts.failed ? `批量操作完成，${counts.success} 个成功，${counts.failed} 个失败` : `已处理 ${counts.success} 个站点`
    if (cascadeAccounts || cascadeChannels) {
      const verb = action === 'enable' ? '恢复' : '停用'
      const parts: string[] = []
      if (cascadeAccounts) parts.push(`${cascadeAccounts} 个账号`)
      if (cascadeChannels) parts.push(`${cascadeChannels} 个渠道`)
      summary += `，已连带${verb} ${parts.join('、')}`
    }
    setNotice(summary)
    setNoticeTone(batchNoticeTone(counts))
    if (action === 'delete') setSelected(new Set())
    await load(undefined, { silent: true, force: true })
    setBatchBusy(false)
  }

  const copySite = async (site: Site) => {
    try { await navigator.clipboard.writeText(site.base_url); setNotice(`已复制 ${site.name} 的站点地址`); setNoticeTone('success') }
    catch { setError('复制失败，请检查浏览器剪贴板权限') }
  }

  return <div className="workspace-page sites-resource-page">
    <PageHeader
      icon={Globe2}
      title="站点管理"
      tone="blue"
      actions={<><a className="secondary-button" href="#/browser-import"><FileInput size={16} />导入账号</a><button className="primary-button" type="button" onClick={() => openForm()}><Plus size={16} />添加站点</button><button className="icon-button icon-button--surface" type="button" disabled={refreshing} onClick={async () => { setRefreshing(true); try { await load(undefined, { silent: true, force: true }) } finally { setRefreshing(false) } }} aria-label="刷新站点"><RefreshCw size={17} className={refreshing ? 'spin' : undefined} /></button></>}
    />
    <section className="compact-summary"><span><strong>{sites.length}</strong>站点总数</span><span><strong>{sites.filter((site) => site.enabled).length}</strong>已启用</span><span><strong>{accounts.length}</strong>账号总数</span><span><strong>{healthy}</strong>健康账号</span></section>
    <div className="filter-bar"><label className="selection-toggle"><input type="checkbox" checked={allVisibleSelected} onChange={toggleAllVisible} aria-label="选择当前页站点" /><span>本页全选</span></label><label className="search-field"><Search size={16} /><input value={search} onChange={(event) => setSearch(event.target.value)} placeholder="搜索站点、地址或平台" aria-label="搜索站点" /></label><select value={sort} onChange={(event) => { setSort(event.target.value); setPage(1) }} aria-label="站点排序"><option value="newest">新建优先</option><option value="name">名称 A-Z</option><option value="enabled">启用优先</option><option value="health">健康账号数</option></select><span className="filter-count"><Globe2 size={14} />{visible.length} 个站点</span></div>
    {selected.size > 0 && <div className="batch-toolbar" aria-label="站点批量操作"><SelectionSummary selected={selected.size} matching={visible.filter((site) => selected.has(site.id)).length} clear={() => setSelected(new Set())} /><div><button type="button" onClick={() => void runBatch('proxy_on')} disabled={batchBusy}><Network size={14} />开启系统代理</button><button type="button" onClick={() => void runBatch('proxy_off')} disabled={batchBusy}><Network size={14} />关闭系统代理</button><button type="button" onClick={() => void runBatch('enable')} disabled={batchBusy}><Power size={14} />启用</button><button type="button" onClick={() => void runBatch('disable')} disabled={batchBusy}><Power size={14} />禁用</button><button className="danger-button" type="button" onClick={() => void runBatch('delete')} disabled={batchBusy}><Trash2 size={14} />删除</button></div></div>}
    {notice && <OperationNotice tone={noticeTone} onDismiss={() => setNotice('')}>{notice}</OperationNotice>}{error && sites.length > 0 && <OperationNotice tone="error">{error}</OperationNotice>}
    <ResourceNavigationStatus result={targetResult} clearFilters={() => { setSearch(''); navigation.resetHandled() }} retry={() => { navigation.resetHandled(); void load(undefined, { force: true }) }} />
    {loading ? <LoadingState label="正在加载站点资产" /> : error && !sites.length ? <ErrorState message={error} retry={() => void load()} /> : !visible.length ? <EmptyState label={sites.length ? '没有匹配的站点' : '尚未添加站点'} /> : <div className="site-list">{pagedVisible.map((site) => <SiteRow key={site.id} site={site} accounts={accountIndex.get(site.id)?.accounts ?? []} healthyCount={accountIndex.get(site.id)?.healthy ?? 0} selected={selected.has(site.id)} busy={busyId === site.id || (batchBusy && selected.has(site.id))} focused={site.id === focusSiteId} rowRef={(node) => { if (node) rowRefs.current.set(site.id, node); else rowRefs.current.delete(site.id) }} select={() => toggleSelected(site.id)} copy={() => void copySite(site)} edit={() => openForm(site)} details={() => setDetails(site)} execute={(action) => void execute(site, action)} />)}</div>}
    {(sites.length > 0 || (!inventoryLoading && !inventoryError)) && <Pagination label="站点分页" page={page} pageSize={pageSize} total={visible.length} onPage={setPage} pageSizes={[50, 100]} onPageSize={(size) => { setPage(1); setPageSize(size) }} />}
    {editing !== undefined && <Modal title={editing ? '编辑站点' : '添加站点'} close={() => setEditing(undefined)}>{error && <div className="inline-error modal-error">{error}</div>}<SiteFormView form={form} setForm={setForm} saving={saving} submit={save} editing={Boolean(editing)} /></Modal>}
    {details && <ResourceDetails title="站点详情" close={() => setDetails(null)} facts={[
      { label: '名称', value: details.name },
      { label: '站点 ID', value: `#${details.id}` },
      { label: '站点地址', value: <DetailURL value={details.base_url} /> },
      { label: '平台', value: details.platform || '未知' },
      { label: '状态', value: details.enabled ? '已启用' : '已停用' },
      { label: '时区', value: details.timezone || 'Asia/Shanghai' },
      { label: '代理方式', value: details.proxy_url ? '自定义代理已配置' : details.use_system_proxy ? '系统代理' : '直连' },
      { label: '账号', value: <DetailList empty="暂无账号" values={(accountIndex.get(details.id)?.accounts ?? []).map((account) => <><a href={`#/accounts?focus_account_id=${account.id}`} onClick={() => setDetails(null)}>{account.label}</a> · #{account.id} · <StatusBadge status={account.status} /> · {account.enabled ? '已启用' : '已停用'}</>)} /> },
      { label: '最近探测', value: <StatusBadge status={siteProbeDisplayStatus(details)} /> },
      { label: '探测说明', value: details.last_error ? siteErrorMessage(details.last_error) : '尚无说明' },
      { label: '签到方式', value: siteCheckinMethodHint(details) || '未知' },
      { label: '签到方式检查时间', value: detailDate(details.checkin_method_checked_at) },
      { label: '辅助签到地址', value: <DetailURL value={siteConfiguredCheckinURL(details)} /> },
      { label: '创建时间', value: detailDate(details.created_at) },
      { label: '更新时间', value: detailDate(details.updated_at) },
    ]} />}
  </div>
}

function SiteRow({ site, accounts, healthyCount, selected, busy, focused, rowRef, select, copy, edit, details, execute }: { site: Site; accounts: SiteAccount[]; healthyCount: number; selected: boolean; busy: boolean; focused: boolean; rowRef: (node: HTMLElement | null) => void; select: () => void; copy: () => void; edit: () => void; details: () => void; execute: (action: 'probe' | 'toggle' | 'delete') => void }) {
  const [moreOpen, setMoreOpen] = useState(false)
  // 只有显式配置了签到地址才显示入口：给每个 New API 系站点兜底生成个人页链接，
  // 会把手动配置的那几个真正需要人工签到的站点淹掉。
  const checkinURL = siteConfiguredCheckinURL(site)
  const probeMessage = site.last_error ? siteErrorMessage(site.last_error) : ''
  const checkinHint = siteCheckinMethodHint(site)
  return <article ref={rowRef} tabIndex={-1} data-site-id={site.id} className={`site-row${selected ? ' row-selected' : ''}${focused ? ' row-focus-highlight' : ''}`}>
    <div className="site-identity"><input className="row-selector" type="checkbox" checked={selected} onChange={select} aria-label={`选择 ${site.name}`} /><div className="site-identity-copy"><a className="entity-link" href={`#/sites?focus_site_id=${site.id}`} title={site.name}><strong>{site.name}</strong></a><span title={`#${site.id} · ${site.timezone || 'Asia/Shanghai'}`}>#{site.id} · {site.timezone || 'Asia/Shanghai'}</span></div></div>
    <div className="site-address"><a className="site-base-link" href={site.base_url} target="_blank" rel="noreferrer" title={`在新标签页打开 ${site.base_url}`}><strong>{site.base_url}</strong></a><span>{site.platform || 'unknown'} · {site.proxy_url ? '自定义代理' : site.use_system_proxy ? '系统代理' : '直连'}</span></div>
    <div className="site-account-summary" title={`${healthyCount} 个正常账号 / 共 ${accounts.length} 个账号`}><strong>{healthyCount}/{accounts.length}</strong></div>
    <div className="site-probe"><StatusBadge status={siteProbeDisplayStatus(site)} />{(probeMessage || checkinHint) && <span title={probeMessage || checkinHint}>{probeMessage}{probeMessage && checkinHint ? ' · ' : ''}{checkinHint}</span>}</div>
    <div className="row-actions">
      <div className="site-primary-actions">
        <button className="icon-button icon-button--surface resource-details-trigger site-details-action" type="button" onClick={details} aria-label={`查看 ${site.name} 详情`} title="查看详情"><FileSearch size={16} aria-hidden="true" /></button>
        <button className="icon-button icon-button--surface" type="button" onClick={() => execute('probe')} disabled={busy} aria-label={`探测 ${site.name}`} title="探测站点"><Radar className={busy ? 'spin' : ''} size={16} /></button>
        <button className={`icon-button icon-button--surface resource-power-button ${site.enabled ? 'is-on' : ''}`} type="button" onClick={() => execute('toggle')} disabled={busy} aria-label={site.enabled ? `停用 ${site.name}` : `启用 ${site.name}`} aria-pressed={site.enabled} title={site.enabled ? '已启用 · 点击停用站点' : '已停用 · 点击启用站点'}><Power size={16} /></button>
        <a className="icon-button icon-button--surface" href={`#/accounts?site_id=${site.id}&create=1`} aria-label={`为 ${site.name} 添加账号`} title="添加账号"><UserPlus size={16} /></a>
        <button className="icon-button icon-button--surface site-more-toggle" type="button" onClick={() => setMoreOpen((open) => !open)} aria-expanded={moreOpen} aria-controls={moreOpen ? `site-actions-${site.id}` : undefined} aria-label={moreOpen ? `收起 ${site.name} 更多操作` : `展开 ${site.name} 更多操作`} title={moreOpen ? '收起更多操作' : '更多操作'}><MoreHorizontal size={17} /></button>
      </div>
      {moreOpen && <div className="site-secondary-actions" id={`site-actions-${site.id}`} role="group" aria-label={`${site.name} 更多操作`}>
        {checkinURL && <a className="site-action-menu__item" href={checkinURL} target="_blank" rel="noreferrer" onClick={() => setMoreOpen(false)}><ExternalLink size={15} />辅助签到</a>}
        <button className="site-action-menu__item" type="button" onClick={() => { setMoreOpen(false); copy() }}><Copy size={15} />复制地址</button>
        <button className="site-action-menu__item" type="button" onClick={() => { setMoreOpen(false); edit() }}><Pencil size={15} />编辑站点</button>
        <button className="site-action-menu__item site-action-menu__item--danger" type="button" onClick={() => { setMoreOpen(false); execute('delete') }} disabled={busy}><Trash2 size={15} />删除站点</button>
      </div>}
    </div>
  </article>
}

function siteProbeDisplayStatus(site: Pick<Site, 'last_probe_status' | 'last_error'>): string {
  if (site.last_error === 'site_unreachable') return 'unreachable'
  if (site.last_probe_status === 'success') return 'recognized'
  if (site.last_probe_status === 'unsupported') return 'unrecognized'
  if (site.last_probe_status === 'failed') return 'probe_failed'
  return 'not_probed'
}

function SiteFormView({ form, setForm, saving, submit, editing }: { form: SiteForm; setForm: React.Dispatch<React.SetStateAction<SiteForm>>; saving: boolean; submit: (event: React.FormEvent) => void; editing: boolean }) {
  const field = (key: keyof SiteForm, value: string | boolean | number) => setForm((current) => ({ ...current, [key]: value }))
  const options = credentialOptions(form.platform)
  const supportsCheckin = platformSupportsCheckin(form.platform)
  const changePlatform = (platform: string) => setForm((current) => ({
    ...current,
    platform,
    credentialType: normalizeCredentialType(platform, current.credentialType),
    autoCheckin: platformSupportsCheckin(platform) ? current.autoCheckin : false,
    userId: platform === 'sub2api' ? 0 : current.userId,
  }))
  return <form className="console-form" onSubmit={submit}>
    <div className="form-grid"><label><span>站点名称</span><input required maxLength={191} value={form.name} onChange={(event) => field('name', event.target.value)} placeholder="例如：我的主力站" /></label><label><span>主站地址</span><input required type="url" value={form.base_url} onChange={(event) => field('base_url', event.target.value)} placeholder="https://example.com" /></label></div>
		<div className="form-grid"><label><span>平台类型</span><select value={form.platform} onChange={(event) => changePlatform(event.target.value)}>{PLATFORM_OPTIONS.map(([value, label]) => <option value={value} key={value}>{label}</option>)}</select></label><label><span>站点时区</span><input value={form.timezone} onChange={(event) => field('timezone', event.target.value)} placeholder="Asia/Shanghai" /></label></div>
	<div className="form-help">建议使用账号密码或系统访问令牌：系统会读取余额、签到、公告，并自动发现模型调用 Key。只填模型 API Key 时仅支持模型与路由。</div>
    <label className="checkbox-field"><input type="checkbox" checked={form.use_system_proxy} onChange={(event) => field('use_system_proxy', event.target.checked)} /><span>使用系统代理</span></label>
    <label><span>代理地址（可选）</span><input value={form.proxy_url} onChange={(event) => field('proxy_url', event.target.value)} placeholder="http://127.0.0.1:7890" /></label>
    <label><span>浏览器辅助签到地址（可选）</span><input type="url" value={form.external_checkin_url} onChange={(event) => field('external_checkin_url', event.target.value)} placeholder="需要人工点击签到时打开的页面" /></label>
    <div className="form-help">只给需要人工点击签到的站点填写；不填就不会在站点列表里出现签到入口。签到中心在自动签到被拦截时也会用这里的地址（New API 系与 Veloera 会回落到个人页），上游签到后回来重试即可识别“今日已签到”。</div>
	{!editing && <section className="embedded-form-section">
      <label className="checkbox-field"><input type="checkbox" checked={form.addAccount} onChange={(event) => field('addAccount', event.target.checked)} /><span>同时添加首个账号</span></label>
      {form.addAccount && <>
        <div className="form-grid"><label><span>账号名称</span><input value={form.accountLabel} onChange={(event) => field('accountLabel', event.target.value)} placeholder="主账号" /></label><label><span>添加方式</span><select value={form.credentialType} onChange={(event) => field('credentialType', event.target.value)}>{options.map((option) => <option value={option} key={option}>{credentialLabel(option, form.platform)}</option>)}</select></label></div>
        {form.credentialType === 'username_password' ? <div className="form-grid"><label><span>用户名</span><input required value={form.username} onChange={(event) => field('username', event.target.value)} autoComplete="username" /></label><label><span>密码</span><SecretInput required value={form.password} change={(value) => field('password', value)} autoComplete="current-password" /></label></div> : <label><span>{credentialLabel(form.credentialType, form.platform)}</span><SecretInput required value={form.credential} change={(value) => field('credential', value)} placeholder={form.platform === 'sub2api' && form.credentialType === 'access_token' ? '填写浏览器存储中的 auth token' : '凭证会加密保存'} /></label>}
        {!['api_key', 'username_password'].includes(form.credentialType) && form.platform !== 'sub2api' && <label><span>上游用户 ID{form.credentialType === 'cookie' ? '' : '（自动识别失败时填写）'}</span><input required={form.credentialType === 'cookie'} type="number" min="1" value={form.userId || ''} onChange={(event) => field('userId', Number(event.target.value))} placeholder="用户个人中心显示的数字 ID" /></label>}
        {form.platform === 'sub2api' && form.credentialType === 'access_token' && <><div className="form-grid"><label><span>Refresh Token（可选）</span><SecretInput value={form.refreshToken} change={(value) => field('refreshToken', value)} placeholder="用于访问令牌自动续期" /></label><label><span>访问令牌过期时间（可选）</span><input type="text" inputMode="numeric" pattern="[0-9]*" value={form.expiresAt} onChange={(event) => field('expiresAt', event.target.value.replace(/[^0-9]/g, ''))} placeholder="例如 1786982260314" /></label></div><div className="form-help">填写 Auth Token；如同时提供 Refresh Token，系统会在访问令牌即将过期前自动续期。很多站点只保留最后一次登录，续期后 Refresh Token 还会换新，浏览器和 PivotFlow 共用同一会话时会互相顶掉。建议给 PivotFlow 单独登录一个账号，或在站点后台关闭会话绑定。</div></>}
        {form.credentialType === 'api_key' ? <div className="form-help">模型 API Key 会用于模型发现和自动创建渠道，不会执行余额刷新、签到或公告同步。</div> : <div className="checkbox-grid"><label className="checkbox-field"><input type="checkbox" checked={form.autoCheckin} onChange={(event) => field('autoCheckin', event.target.checked)} disabled={!supportsCheckin} /><span>{supportsCheckin ? '自动签到' : '该平台不支持签到'}</span></label><label className="checkbox-field"><input type="checkbox" checked={form.autoRefresh} onChange={(event) => field('autoRefresh', event.target.checked)} /><span>自动刷新余额</span></label></div>}
      </>}
    </section>}
    {editing && <>
      <label className="checkbox-field"><input type="checkbox" checked={form.enabled} onChange={(event) => field('enabled', event.target.checked)} /><span>启用站点</span></label>
      <div className="form-help">停用站点会连带停用其下账号与同步生成的渠道；重新启用只恢复被连带停用的那些，此前手动停用的保持不变。手工渠道不受影响。</div>
    </>}
    <footer><button className="primary-button" type="submit" disabled={saving}>{saving ? <RefreshCw className="spin" size={15} /> : null}{saving ? '保存中' : '保存站点'}</button></footer>
  </form>
}

async function runLimited<T>(items: T[], worker: (item: T) => Promise<void>, concurrency = 3): Promise<void> {
  let cursor = 0
  const run = async () => { while (cursor < items.length) await worker(items[cursor++]) }
  await Promise.all(Array.from({ length: Math.min(concurrency, items.length) }, run))
}
