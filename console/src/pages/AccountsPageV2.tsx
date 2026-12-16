import { readResourceTarget, resolveResourceTarget } from './routeNavigation'
import { useResourceListNavigation } from './useResourceListNavigation'
import { useResourceTargetFocus } from './useResourceTargetFocus'
import ResourceNavigationStatus from './ResourceNavigationStatus'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { ArrowDown, ArrowUp, ArrowUpDown, CalendarCheck, CheckCircle2, CircleAlert, Copy, FileInput, KeyRound, Pencil, Plus, Power, RefreshCw, Route, Search, Trash2, Users, WalletCards, X } from 'lucide-react'
import { useLocation } from 'react-router-dom'
import {
  createSiteAccount,
  deleteSiteAccount,
  getCheckinAttempts,
  getCheckinAttemptsBatch,
  getSiteInventory,
  isAbortError,
  peekSiteInventory,
  updateSiteAccount,
  verifySiteAccountCredential,
} from '../api'
import type { CheckinAttempt, Site, SiteAccount, SiteCredentialVerification } from '../types'
import { EmptyState, ErrorState, formatTime, LoadingState, OperationNotice, PageHeader, Pagination, SecretInput, SelectionSummary } from './shared'
import { formatAccountBalance, Modal, siteErrorMessage, StatusBadge } from './siteShared'
import { credentialLabel, credentialOptions, normalizeCredentialType, platformSupportsCheckin, type CredentialType } from '../siteCredentials'
import { executeSiteAccountTask, siteTaskRunner, siteTaskTarget } from '../siteTasks'
import { SiteTaskNotice, useSiteTaskCompletion, useSiteTasks } from './SiteTaskProgress'
import { accountRouteTask, routeTaskSummary, siteTaskBlocker, siteTaskRecovery } from './siteTaskObservation'
import type { TaskItem } from '../siteTaskRunner'
import { checkinActionAvailability, needsCredentialRecovery } from './siteCheckinMethod'
import { listWindow } from './listWindow'
import { browserImportHref } from '../browserImport'
import { batchNoticeTone, countBatchOutcomes, type NoticeTone } from './batchOutcome'
import OperationDetails from '../components/OperationDetails'
import { CredentialEditorVerification, credentialConflict, credentialPayload, type CredentialForm } from './credentialEditor'
import AccountCapabilities from './AccountCapabilities'

type CreateAccountForm = CredentialForm & {
  site_id: number
  label: string
  timezone: string
  enabled: boolean
  auto_checkin: boolean
  auto_refresh: boolean
}

type AccountSort = 'newest' | 'name' | 'site' | 'status' | 'balance' | 'checkin' | 'automation' | 'updated'
type SortDirection = 'asc' | 'desc'

type MetadataForm = {
  label: string
  timezone: string
  enabled: boolean
  auto_checkin: boolean
  auto_refresh: boolean
}

type AccountTaskKind = 'checkin' | 'refresh' | 'model_refresh' | 'update' | 'delete'
const emptyCredential = (type: CredentialType = 'username_password'): CredentialForm => ({
  credential_type: type,
  credential: '',
  username: '',
  password: '',
  user_id: 0,
  refresh_token: '',
  expires_at: '',
})

const emptyAccount = (siteId = 0): CreateAccountForm => ({
  ...emptyCredential(),
  site_id: siteId,
  label: '',
  timezone: '',
  enabled: true,
  auto_checkin: true,
  auto_refresh: true,
})

export default function AccountsPage() {
  const initialInventory = peekSiteInventory()
  const location = useLocation()
  const query = useMemo(() => new URLSearchParams(location.search), [location.search])
  const querySearch = query.get('search') || ''
  const querySite = Number(query.get('site_id') || 0)
  const target = useMemo(() => readResourceTarget(location.search, 'account'), [location.search])
  const focusAccountId = target.id
  const createIntent = query.get('create') === '1'
  const credentialIntent = query.get('open_credential') === '1'

  const [sites, setSites] = useState<Site[]>(() => initialInventory?.sites || [])
  const [accounts, setAccounts] = useState<SiteAccount[]>(() => initialInventory?.accounts || [])
  const [latestCheckins, setLatestCheckins] = useState<Record<number, CheckinAttempt>>(() => initialInventory?.latest_checkins || {})
  const navigation = useResourceListNavigation('accounts', { search: querySearch, siteFilter: querySite, status: 'all', sort: 'newest' as AccountSort, sortDirection: 'desc' as SortDirection, page: 1, pageSize: 50 }, {
    ...(query.has('search') ? { search: querySearch, page: 1 } : {}), ...(query.has('site_id') ? { siteFilter: querySite, page: 1 } : {}),
  })
  const { search, siteFilter, status, sort, sortDirection, page, pageSize } = navigation.view
  const setSearch = useCallback((value: string) => navigation.setView((view) => ({ ...view, search: value, page: 1 })), [navigation.setView])
  const setSiteFilter = useCallback((value: number) => navigation.setView((view) => ({ ...view, siteFilter: value, page: 1 })), [navigation.setView])
  const setStatus = useCallback((value: string) => navigation.setView((view) => ({ ...view, status: value, page: 1 })), [navigation.setView])
  const setSort = useCallback((value: AccountSort) => navigation.setView((view) => ({ ...view, sort: value })), [navigation.setView])
  const setSortDirection = useCallback((value: SortDirection | ((current: SortDirection) => SortDirection)) => navigation.setView((view) => ({ ...view, sortDirection: typeof value === 'function' ? value(view.sortDirection) : value })), [navigation.setView])
  const setPage = useCallback((value: number) => navigation.setView((view) => view.page === value ? view : ({ ...view, page: value })), [navigation.setView])
  const setPageSize = (value: number) => navigation.setView((view) => ({ ...view, pageSize: value, page: 1 }))
  const [loading, setLoading] = useState(!initialInventory)
  const [error, setError] = useState('')
  const [inventoryLoading, setInventoryLoading] = useState(true)
  const [inventoryError, setInventoryError] = useState('')
  const inventoryRead = useRef<{ controller: AbortController; timer: number } | null>(null)
  const inventoryGeneration = useRef(0)
  const [notice, setNoticeText] = useState('')
  const [noticeTone, setNoticeTone] = useState<NoticeTone>('success')
  const setNotice = useCallback((message: string, tone: NoticeTone = 'success') => { setNoticeText(message); setNoticeTone(tone) }, [])
  const [busy, setBusy] = useState<Map<number, AccountTaskKind>>(new Map())
  const [selected, setSelected] = useState<Set<number>>(new Set())
  const [batchBusy, setBatchBusy] = useState(false)
  const [refreshing, setRefreshing] = useState(false)
  const maintenanceTasks = useSiteTasks()
  const taskCompletion = useSiteTaskCompletion()
  const maintenanceBusy = useMemo(() => new Map(accounts.flatMap((account) => {
    const blocker = siteTaskBlocker(maintenanceTasks, account.site_id, account.id)
    return blocker && blocker.status !== 'unknown' ? [[account.id, blocker.target.kind as AccountTaskKind] as const] : []
  })), [accounts, maintenanceTasks])
  const unconfirmed = useMemo(() => new Set(accounts.filter((account) => siteTaskBlocker(maintenanceTasks, account.site_id, account.id)?.status === 'unknown').map((account) => account.id)), [accounts, maintenanceTasks])
  const [openingCreate, setOpeningCreate] = useState(false)
  const [creating, setCreating] = useState(false)
  const [createForm, setCreateForm] = useState<CreateAccountForm>(emptyAccount())
  const [editing, setEditing] = useState<SiteAccount | null>(null)
  const [metadata, setMetadata] = useState<MetadataForm | null>(null)
  const [savingMetadata, setSavingMetadata] = useState(false)
  const [credentialAccount, setCredentialAccount] = useState<SiteAccount | null>(null)
  const [credentialForm, setCredentialForm] = useState<CredentialForm>(emptyCredential())
  const [credentialError, setCredentialError] = useState('')
  const [verification, setVerification] = useState<SiteCredentialVerification | null>(null)
  const [verifying, setVerifying] = useState(false)
  const [savingCredential, setSavingCredential] = useState(false)
  const credentialVerification = useRef(new CredentialEditorVerification())
  const handledIntent = useRef('')
  const rowRefs = useRef(new Map<number, HTMLElement>())
  const activeNavigation = useRef(navigation.entryKey)
  activeNavigation.current = navigation.entryKey
  const createRead = useRef<AbortController | null>(null)
  useEffect(() => {
    setCredentialAccount(null); setCreating(false); setEditing(null); setOpeningCreate(false)
    credentialVerification.current.invalidate(); handledIntent.current = ''
    return () => { createRead.current?.abort(); createRead.current = null }
  }, [navigation.entryKey])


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
      setSelected((selection) => new Set([...selection].filter((id) => data.accounts.some((item) => item.id === id))))
      if (data.latest_checkins) setLatestCheckins(data.latest_checkins)
      else {
        const attempts = await getCheckinAttemptsBatch(1, controller.signal, { force: options.force })
        if (current()) setLatestCheckins(Object.fromEntries(attempts.map((attempt) => [attempt.site_account_id, attempt])))
      }
    } catch (reason) {
      if (current() && !isAbortError(reason)) { setError(siteErrorMessage(reason)); if (!confirmed) setInventoryError(siteErrorMessage(reason)) }
    } finally {
      window.clearTimeout(timer); signal?.removeEventListener('abort', cancel)
      if (current()) { setInventoryLoading(false); setLoading(false) }
      if (inventoryRead.current?.controller === controller) inventoryRead.current = null
    }
  }, [])
  useEffect(() => () => { inventoryGeneration.current++; inventoryRead.current?.controller.abort(); if (inventoryRead.current) window.clearTimeout(inventoryRead.current.timer) }, [])

  useEffect(() => {
    const controller = new AbortController()
    void load(controller.signal)
    return () => controller.abort()
  }, [load])

  useEffect(() => { if (!taskCompletion) return; const timer = setTimeout(() => void load(undefined, { silent: true, force: true }), 500); return () => clearTimeout(timer) }, [taskCompletion, load])


  const siteMap = useMemo(() => new Map(sites.map((site) => [site.id, site])), [sites])
  const visible = useMemo(() => {
    const filtered = accounts.filter((account) => (
      (!siteFilter || account.site_id === siteFilter)
      && (status === 'all' || account.status === status)
      && (!search.trim() || [account.label, siteMap.get(account.site_id)?.name || ''].some((value) => value.toLowerCase().includes(search.trim().toLowerCase())))
    ))
    return [...filtered].sort((left, right) => {
      let compared = 0
      if (sort === 'name') compared = left.label.localeCompare(right.label, 'zh-CN')
      else if (sort === 'site') compared = (siteMap.get(left.site_id)?.name || '').localeCompare(siteMap.get(right.site_id)?.name || '', 'zh-CN') || left.label.localeCompare(right.label, 'zh-CN')
      else if (sort === 'status') compared = left.status.localeCompare(right.status) || left.label.localeCompare(right.label, 'zh-CN')
      else if (sort === 'balance') compared = (left.balance ?? Number.NEGATIVE_INFINITY) - (right.balance ?? Number.NEGATIVE_INFINITY)
      else if (sort === 'checkin') compared = (left.last_checkin_at || 0) - (right.last_checkin_at || 0)
      else if (sort === 'automation') compared = Number(left.auto_checkin) + Number(left.auto_refresh) - Number(right.auto_checkin) - Number(right.auto_refresh)
      else if (sort === 'updated') compared = (left.balance_updated_at || 0) - (right.balance_updated_at || 0)
      else compared = left.id - right.id
      return (sortDirection === 'asc' ? compared : -compared) || left.label.localeCompare(right.label, 'zh-CN')
    })
  }, [accounts, search, siteFilter, siteMap, sort, sortDirection, status])
  const pagedVisible = useMemo(() => {
    const current = listWindow(visible.length, page, pageSize)
    return visible.slice(current.start, current.end)
  }, [page, pageSize, visible])


  const chooseSort = (next: AccountSort) => {
    setSort(next)
    setSortDirection(['name', 'site', 'status'].includes(next) ? 'asc' : 'desc')
    setPage(1)
  }

  const toggleSort = (next: AccountSort) => {
    if (sort === next) setSortDirection((current) => current === 'asc' ? 'desc' : 'asc')
    else chooseSort(next)
    setPage(1)
  }
  useEffect(() => {
    if (inventoryLoading || inventoryError) return
    const pages = Math.max(1, Math.ceil(visible.length / pageSize))
    if (page > pages) setPage(pages)
  }, [inventoryLoading, inventoryError, page, pageSize, visible.length, setPage])

  const targetResult = resolveResourceTarget({ target, allIds: accounts.map((item) => item.id), visibleIds: visible.map((item) => item.id), pageSize, loading: inventoryLoading, error: inventoryError })
  useResourceTargetFocus(target, targetResult, page, setPage, rowRefs, navigation, !credentialAccount && !creating && !editing)
  useEffect(() => {
    if (loading || (targetResult.status === 'found' && !navigation.hasHandled(`account:${target.id}`))) return
    return navigation.restore()
  }, [loading, navigation.hasHandled, navigation.restore, target.id, targetResult.status])

  const openCreate = useCallback(async (preferredSiteId = 0) => {
    createRead.current?.abort()
    const controller = new AbortController()
    createRead.current = controller
    const entryKey = navigation.entryKey
    const current = () => !controller.signal.aborted && activeNavigation.current === entryKey
    setOpeningCreate(true)
    setError('')
    const timer = window.setTimeout(() => {
      if (current()) {
        setOpeningCreate(false)
        setError('读取站点超过 12 秒，添加账号尚未打开，请重试“添加账号”。')
      }
      controller.abort()
    }, 12_000)
    try {
      // Always refresh here so a site created moments ago is immediately selectable.
      const data = await getSiteInventory(controller.signal, { force: true })
      if (!current()) return
      setSites(data.sites)
      setAccounts(data.accounts)
      const selectedSite = data.sites.some((site) => site.id === preferredSiteId)
        ? preferredSiteId
        : data.sites[0]?.id || 0
      const next = emptyAccount(selectedSite)
      const platform = data.sites.find((site) => site.id === selectedSite)?.platform || ''
      next.credential_type = normalizeCredentialType(platform, next.credential_type)
      next.auto_checkin = platformSupportsCheckin(platform)
      setCreateForm(next)
      setCreating(true)
    } catch (reason) {
      if (current() && !isAbortError(reason)) setError(siteErrorMessage(reason))
    } finally {
      window.clearTimeout(timer)
      if (current()) setOpeningCreate(false)
      if (createRead.current === controller) createRead.current = null
    }
  }, [navigation.entryKey])

  const openMetadata = (account: SiteAccount) => {
    setError('')
    setEditing(account)
    setMetadata({
      label: account.label,
      timezone: account.timezone || '',
      enabled: account.enabled,
      auto_checkin: account.auto_checkin,
      auto_refresh: account.auto_refresh,
    })
  }

  const openCredential = useCallback((account: SiteAccount) => {
    credentialVerification.current.invalidate()
    setVerifying(false)
    setSavingCredential(false)
    setCredentialAccount(account)
    const platform = siteMap.get(account.site_id)?.platform || ''
    const next = emptyCredential(normalizeCredentialType(platform, account.credential_type as CredentialType))
    // A refreshed access token gets a new expiry from the provider. Keep this
    // field empty when editing so an old timestamp cannot be carried forward.
    next.expires_at = ''
    setCredentialForm(next)
    setCredentialError('')
    setVerification(null)
  }, [siteMap])

  useEffect(() => {
    if (loading || inventoryLoading || inventoryError || target.error) return
    const intentKey = navigation.entryKey
    if (handledIntent.current === intentKey) return
    if (createIntent) {
      if (navigation.intentConsumed(`account-create:${querySite}`)) return
      handledIntent.current = intentKey
      void openCreate(querySite)
      return
    }
    if (focusAccountId) {
      if (credentialIntent && targetResult.status !== 'found') return
      const account = accounts.find((item) => item.id === focusAccountId)
      if (account && credentialIntent && !navigation.intentConsumed(`account-credential:${account.id}`)) openCredential(account)
      handledIntent.current = intentKey
    }
  }, [accounts, createIntent, credentialIntent, targetResult.status, focusAccountId, loading, inventoryLoading, inventoryError, target.error, navigation.entryKey, navigation.intentConsumed, location.search, openCreate, openCredential, querySite])

  const closeCreate = () => {
    if (createIntent) navigation.consumeIntent(`account-create:${querySite}`)
    setCreating(false)
  }

  const saveCreate = async (event: React.FormEvent) => {
    event.preventDefault()
    setOpeningCreate(true)
    setError('')
    try {
      const platform = sites.find((site) => site.id === createForm.site_id)?.platform || ''
      await createSiteAccount(createForm.site_id, {
        label: createForm.label,
        credential_type: createForm.credential_type,
        credential: credentialPayload(createForm, platform),
        enabled: createForm.enabled,
        auto_checkin: createForm.credential_type === 'api_key' || !platformSupportsCheckin(platform) ? false : createForm.auto_checkin,
        auto_refresh: createForm.credential_type === 'api_key' ? false : createForm.auto_refresh,
        timezone: createForm.timezone,
      })
      closeCreate()
      setNotice('账号已添加')
      await load(undefined, { silent: true, force: true })
    } catch (reason) {
      if (!isAbortError(reason)) setError(siteErrorMessage(reason))
    } finally {
      setOpeningCreate(false)
    }
  }

  const saveMetadata = async (event: React.FormEvent) => {
    event.preventDefault()
    if (!editing || !metadata) return
    setSavingMetadata(true)
    setError('')
    try {
      const apiKeyOnly = editing.credential_type === 'api_key'
      await updateSiteAccount(editing.id, {
        ...metadata,
        auto_checkin: apiKeyOnly ? false : metadata.auto_checkin,
        auto_refresh: apiKeyOnly ? false : metadata.auto_refresh,
      })
      setEditing(null)
      setMetadata(null)
      setNotice('账号设置已更新')
      await load(undefined, { silent: true, force: true })
    } catch (reason) {
      setError(siteErrorMessage(reason))
    } finally {
      setSavingMetadata(false)
    }
  }

  useEffect(() => () => credentialVerification.current.invalidate(), [])

  const closeCredential = () => {
    if (credentialIntent && credentialAccount?.id === focusAccountId) navigation.consumeIntent(`account-credential:${focusAccountId}`)
    credentialVerification.current.invalidate()
    setCredentialAccount(null)
    setCredentialForm(emptyCredential())
    setVerification(null)
    setVerifying(false)
    setSavingCredential(false)
  }

  const changeCredential = (key: keyof CredentialForm, value: string | number | boolean) => {
    if (savingCredential) return
    credentialVerification.current.invalidate()
    setVerifying(false)
    setCredentialForm((current) => ({ ...current, [key]: value }))
    setVerification(null)
    setCredentialError('')
  }

  const verifyCredential = async () => {
    if (!credentialAccount) return
    const editor = credentialVerification.current
    const ticket = editor.begin(credentialAccount.id, {
      credential_type: credentialForm.credential_type,
      credential: credentialPayload(credentialForm, siteMap.get(credentialAccount.site_id)?.platform || ''),
    })
    setVerifying(true)
    setCredentialError('')
    setVerification(null)
    try {
      const result = await verifySiteAccountCredential(ticket.accountId, ticket.payload)
      if (editor.accept(ticket, result)) setVerification(result)
      else if (editor.isCurrent(ticket)) setCredentialError('验证结果缺少凭证版本，请更新后端后重新验证')
    } catch (reason) {
      if (editor.isCurrent(ticket)) setCredentialError(siteErrorMessage(reason))
    } finally {
      if (editor.isCurrent(ticket)) setVerifying(false)
    }
  }

  const saveCredential = async () => {
    if (!credentialAccount || !verification) return
    const editor = credentialVerification.current
    const payload = editor.patch(credentialAccount.id, {
      credential_type: credentialForm.credential_type,
      credential: credentialPayload(credentialForm, siteMap.get(credentialAccount.site_id)?.platform || ''),
    })
    if (!payload) { setVerification(null); setCredentialError('凭证输入已改变，请重新验证后保存'); return }
    // Also prevent a completed save from closing a different editor.
    const ticket = editor.begin(credentialAccount.id, payload)
    setSavingCredential(true)
    setCredentialError('')
    try {
      await updateSiteAccount(ticket.accountId, payload)
      if (editor.isCurrent(ticket)) {
        editor.invalidate()
        if (credentialIntent && ticket.accountId === focusAccountId) navigation.consumeIntent(`account-credential:${focusAccountId}`)
        setCredentialAccount(null)
        setCredentialForm(emptyCredential())
        setVerification(null)
        setSavingCredential(false)
      }
      setNotice('登录凭证已更新并验证')
      await load(undefined, { silent: true, force: true })
    } catch (reason) {
      if (editor.isCurrent(ticket)) {
        // A failed save may already have rotated credentials. Never replay it
        // using the old verification, including after a lost response.
        setVerification(null)
        setCredentialError(credentialConflict(reason) ? '凭证已更新，请重新验证后保存' : siteErrorMessage(reason))
      }
    } finally {
      if (editor.isCurrent(ticket)) setSavingCredential(false)
    }
  }

  const task = async (account: SiteAccount, kind: 'checkin' | 'refresh' | 'model_refresh') => {
    if (siteTaskBlocker(siteTaskRunner.snapshot(), account.site_id, account.id)) return
    if (kind === 'checkin') {
      const availability = checkinActionAvailability(account, siteMap.get(account.site_id))
      if (!availability.canRunServer) { setNotice(availability.reason, 'warning'); return }
    }
    setBusy((current) => new Map(current).set(account.id, kind))
    setError('')
    setNotice('')
    try {
      const result = await executeSiteAccountTask(account, kind, siteMap.get(account.site_id)?.name || `站点 #${account.site_id}`)
      if (result.status === 'unknown' || result.status === 'cancelled') {
        setNotice(`${account.label}：${result.status === 'unknown' ? '操作结果待确认，请先核实上游结果；已阻止重复操作' : '操作已取消'}`, 'warning')
        await load(undefined, { silent: true, force: true })
        return
      }
      if (!['success', 'partial'].includes(result.status)) throw new Error(result.error || result.status)
      const data = await getSiteInventory(undefined, { force: true })
      setSites(data.sites)
      setAccounts(data.accounts)
      const updated = data.accounts.find((item) => item.id === account.id)
      const latestCheckin = kind === 'checkin' ? (await getCheckinAttempts(account.id))[0] : undefined
      if (latestCheckin) setLatestCheckins((current) => ({ ...current, [account.id]: latestCheckin }))
      const balanceDelta = latestCheckin?.balance_delta || 0
      setNotice(result.status === 'partial'
        ? kind === 'model_refresh' ? `模型已刷新，渠道未同步：${siteErrorMessage(result.error)}` : `${account.label} 操作部分完成：${siteErrorMessage(result.error)}`
        : kind === 'checkin' && balanceDelta > 0.000001
          ? `签到完成，余额增加 +${balanceDelta.toFixed(2)} ${latestCheckin?.balance_currency || updated?.balance_currency || account.balance_currency}`
          : kind === 'checkin' ? '签到任务已完成，余额已复核' : kind === 'refresh' ? '余额已刷新' : '模型和路由渠道已同步', result.status === 'partial' ? 'warning' : 'success')
    } catch (reason) {
      if (!isAbortError(reason)) setError(siteErrorMessage(reason))
    } finally {
      setBusy((current) => { const next = new Map(current); next.delete(account.id); return next })
    }
  }

  const remove = async (account: SiteAccount) => {
    if (!window.confirm(`永久删除账号“${account.label}”及其同步生成的渠道？手工渠道不受影响，此操作无法撤销。`)) return
    setBusy((current) => new Map(current).set(account.id, 'delete'))
    try {
      await deleteSiteAccount(account.id)
      setNotice('账号已删除')
      await load(undefined, { silent: true, force: true })
    } catch (reason) {
      setError(siteErrorMessage(reason))
    } finally {
      setBusy((current) => { const next = new Map(current); next.delete(account.id); return next })
    }
  }

  const toggleSelected = (id: number) => setSelected((current) => {
    const next = new Set(current)
    if (next.has(id)) next.delete(id); else next.add(id)
    return next
  })
  const allVisibleSelected = pagedVisible.length > 0 && pagedVisible.every((account) => selected.has(account.id))
  const toggleAllVisible = () => setSelected((current) => {
    const next = new Set(current)
    if (allVisibleSelected) pagedVisible.forEach((account) => next.delete(account.id)); else pagedVisible.forEach((account) => next.add(account.id))
    return next
  })

  const runBatch = async (action: 'refresh' | 'model_refresh' | 'enable' | 'disable' | 'delete') => {
    if (batchBusy) return
    const selectedAccounts = accounts.filter((account) => selected.has(account.id))
    if (!selectedAccounts.length) return
    if (action === 'delete' && !window.confirm(`永久删除选中的 ${selectedAccounts.length} 个账号及其同步生成的渠道？手工渠道不受影响，此操作无法撤销。`)) return
    const eligible = action === 'refresh' ? selectedAccounts.filter((account) => account.credential_type !== 'api_key') : selectedAccounts
    const targets = eligible.filter((account) => !busy.has(account.id) && !siteTaskBlocker(siteTaskRunner.snapshot(), account.site_id, account.id))
    const skipped = selectedAccounts.length - eligible.length
    const blocked = eligible.length - targets.length
    if (!targets.length) { setNotice('没有可执行的账号，请先确认进行中或待确认的操作', 'warning'); return }
    setBatchBusy(true); setError(''); setNotice('')
    if (action === 'refresh' || action === 'model_refresh') {
      try {
        const results = await siteTaskRunner.run(targets.map((account) => siteTaskTarget(action, account.site_id, account.id, account.label, siteMap.get(account.site_id)?.name || `站点 #${account.site_id}`)))
        const counts = countBatchOutcomes(results.map((item) => item.status))
        setNotice(`批量${action === 'refresh' ? '刷新余额' : '同步路由'}结果：成功 ${counts.success}，部分成功 ${counts.partial}，失败 ${counts.failed}，取消 ${counts.cancelled}，待确认 ${counts.unknown}${skipped ? `，跳过 ${skipped} 个纯 API Key 账号` : ''}${blocked ? `，跳过 ${blocked} 个进行中或待确认账号` : ''}`, blocked ? 'warning' : batchNoticeTone(counts))
        await load(undefined, { silent: true, force: true })
      } catch (reason) {
        if (!isAbortError(reason)) setError(siteErrorMessage(reason))
      } finally { setBatchBusy(false) }
      return
    }
    let failed = 0
    await runLimited(targets, async (account) => {
      setBusy((current) => new Map(current).set(account.id, action === 'enable' || action === 'disable' ? 'update' : action))
      try {
        if (action === 'delete') await deleteSiteAccount(account.id)
        else await updateSiteAccount(account.id, { enabled: action === 'enable' })
      } catch (reason) {
        failed++
        setError(siteErrorMessage(reason))
      }
      finally { setBusy((current) => { const next = new Map(current); next.delete(account.id); return next }) }
    })
    const succeeded = targets.length - failed
    setNotice(`批量操作完成：成功 ${succeeded}${failed ? `，失败 ${failed}` : ''}${blocked ? `，跳过 ${blocked} 个进行中或待确认账号` : ''}`, blocked ? 'warning' : batchNoticeTone({ success: succeeded, failed, partial: 0, cancelled: 0, unknown: 0 }))
    if (action === 'delete') setSelected(new Set())
    await load(undefined, { silent: true, force: true })
    setBatchBusy(false)
  }

  const copyAccount = async (account: SiteAccount) => {
    const site = siteMap.get(account.site_id)
    try { await navigator.clipboard.writeText([account.label, site?.name, site?.base_url].filter(Boolean).join('\n')); setNotice(`已复制账号“${account.label}”的信息`) }
    catch { setError('复制失败，请检查浏览器剪贴板权限') }
  }

  return <div className="workspace-page accounts-maintenance-workspace">
    <PageHeader
      icon={Users}
      title="账号管理"
      tone="blue"
      actions={<>
        <a className="secondary-button" href={browserImportHref({ siteId: siteFilter })}><FileInput size={16} />导入账号</a>
        <button className="primary-button" type="button" onClick={() => void openCreate(siteFilter)} disabled={!sites.length || openingCreate}><Plus size={16} />添加账号</button>
        <button className="icon-button icon-button--surface" type="button" disabled={refreshing} onClick={async () => { setRefreshing(true); try { await load(undefined, { silent: true, force: true }) } finally { setRefreshing(false) } }} aria-label="刷新账号"><RefreshCw size={17} className={refreshing ? 'spin' : undefined} /></button>
      </>}
    />
    <section className="compact-summary"><span><strong>{accounts.length}</strong>账号总数</span><span><strong>{accounts.filter((item) => item.status === 'healthy').length}</strong>健康</span><span><strong>{accounts.filter((item) => item.auto_checkin).length}</strong>自动签到</span><span><strong>{accounts.filter((item) => item.credential_configured).length}</strong>凭证已配置</span></section>
    <div className="filter-bar filter-bar--wide"><label className="selection-toggle"><input type="checkbox" checked={allVisibleSelected} onChange={toggleAllVisible} aria-label="选择当前页账号" /><span>本页全选</span></label><label className="search-field"><Search size={16} /><input value={search} onChange={(event) => setSearch(event.target.value)} placeholder="搜索账号或站点" aria-label="搜索账号" /></label><select value={siteFilter} onChange={(event) => setSiteFilter(Number(event.target.value))} aria-label="账号站点"><option value={0}>全部站点</option>{sites.map((site) => <option value={site.id} key={site.id}>{site.name}</option>)}</select><select value={status} onChange={(event) => setStatus(event.target.value)} aria-label="账号状态"><option value="all">全部状态</option><option value="healthy">正常</option><option value="error">异常</option><option value="expired">已过期</option><option value="unknown">未知</option></select><select value={sort} onChange={(event) => chooseSort(event.target.value as AccountSort)} aria-label="账号排序"><option value="newest">新建优先</option><option value="name">账号名称</option><option value="site">站点名称</option><option value="status">状态</option><option value="balance">余额</option><option value="checkin">最近签到</option><option value="updated">最近更新</option></select></div>
    {selected.size > 0 && <div className="batch-toolbar" aria-label="账号批量操作"><SelectionSummary selected={selected.size} matching={visible.filter((account) => selected.has(account.id)).length} clear={() => setSelected(new Set())} /><div><button type="button" onClick={() => void runBatch('refresh')} disabled={batchBusy}><WalletCards size={14} />刷新余额</button><button type="button" onClick={() => void runBatch('model_refresh')} disabled={batchBusy}><RefreshCw size={14} />同步路由</button><button type="button" onClick={() => void runBatch('enable')} disabled={batchBusy}><Power size={14} />启用</button><button type="button" onClick={() => void runBatch('disable')} disabled={batchBusy}><Power size={14} />禁用</button><button className="danger-button" type="button" onClick={() => void runBatch('delete')} disabled={batchBusy}><Trash2 size={14} />删除</button></div></div>}
    <SiteTaskNotice kinds={['checkin', 'refresh', 'model_refresh']} siteId={siteFilter} />
    {notice && <OperationNotice tone={noticeTone} onDismiss={() => setNotice('')}>{notice}</OperationNotice>}
    {error && accounts.length > 0 && <OperationNotice tone="error">{error}</OperationNotice>}
    <ResourceNavigationStatus result={targetResult} clearFilters={() => { setSearch(''); setSiteFilter(0); setStatus('all'); navigation.resetHandled() }} retry={() => { navigation.resetHandled(); void load(undefined, { force: true }) }} />
    {loading ? <LoadingState label="正在加载账号" /> : error && !accounts.length ? <ErrorState message={error} retry={() => void load()} /> : !visible.length ? accounts.length ? <EmptyState label="没有匹配的账号" /> : <div className="content-state content-state--empty"><strong>还没有账号</strong><button className="secondary-button" type="button" onClick={() => void openCreate()} disabled={!sites.length}><Plus size={15} />添加账号</button></div> : <div className="account-records records-panel"><div className="record-head account-grid"><SortableHead label="账号 / 站点" sortKey="name" active={sort} direction={sortDirection} choose={toggleSort} /><SortableHead label="状态" sortKey="status" active={sort} direction={sortDirection} choose={toggleSort} /><SortableHead label="余额" sortKey="balance" active={sort} direction={sortDirection} choose={toggleSort} /><SortableHead label="最近签到" sortKey="checkin" active={sort} direction={sortDirection} choose={toggleSort} /><SortableHead label="自动任务" sortKey="automation" active={sort} direction={sortDirection} choose={toggleSort} /><span>操作</span></div>{pagedVisible.map((account) => <AccountRow key={account.id} account={account} site={siteMap.get(account.site_id)} latestCheckin={latestCheckins[account.id]} routeTask={accountRouteTask(maintenanceTasks, account.id)} selected={selected.has(account.id)} busyKind={busy.get(account.id) || maintenanceBusy.get(account.id)} taskUnconfirmed={unconfirmed.has(account.id)} focused={account.id === focusAccountId} rowRef={(node) => { if (node) rowRefs.current.set(account.id, node); else rowRefs.current.delete(account.id) }} select={() => toggleSelected(account.id)} task={(kind) => void task(account, kind)} copy={() => void copyAccount(account)} edit={() => openMetadata(account)} credential={() => openCredential(account)} remove={() => void remove(account)} />)}</div>}
    {(accounts.length > 0 || (!inventoryLoading && !inventoryError)) && <Pagination label="账号分页" page={page} pageSize={pageSize} total={visible.length} onPage={setPage} pageSizes={[50, 100]} onPageSize={(size) => { setPage(1); setPageSize(size) }} />}

    {creating && <Modal title="添加账号" close={closeCreate}>{error && <div className="inline-error modal-error">{error}</div>}<CreateAccountFormView form={createForm} setForm={setCreateForm} sites={sites} saving={openingCreate} submit={saveCreate} /></Modal>}
    {editing && metadata && <Modal title="编辑账号" close={() => { setEditing(null); setMetadata(null) }}>{error && <div className="inline-error modal-error">{error}</div>}<MetadataFormView account={editing} site={siteMap.get(editing.site_id)} form={metadata} setForm={setMetadata} saving={savingMetadata} submit={saveMetadata} /></Modal>}
    {credentialAccount && <Modal title={`更新凭证 · ${credentialAccount.label}`} close={closeCredential}>{credentialError && <div className="inline-error modal-error">{credentialError}</div>}<CredentialUpdateView account={credentialAccount} site={siteMap.get(credentialAccount.site_id)} form={credentialForm} change={changeCredential} verification={verification} verifying={verifying} saving={savingCredential} verify={() => void verifyCredential()} save={() => void saveCredential()} /></Modal>}
  </div>
}

function AccountRow({ account, site, latestCheckin, routeTask, selected, busyKind, taskUnconfirmed, focused, rowRef, select, task, copy, edit, credential, remove }: {
  account: SiteAccount
  site?: Site
  latestCheckin?: CheckinAttempt
  routeTask?: TaskItem
  selected: boolean
  busyKind?: AccountTaskKind
  taskUnconfirmed: boolean
  focused: boolean
  rowRef: (node: HTMLElement | null) => void
  select: () => void
  task: (kind: 'checkin' | 'refresh' | 'model_refresh') => void
  copy: () => void
  edit: () => void
  credential: () => void
  remove: () => void
}) {
  const apiKeyOnly = account.credential_type === 'api_key'
  const checkinAvailability = checkinActionAvailability(account, site)
  const needsCredential = needsCredentialRecovery(account)
  const busy = Boolean(busyKind)
  return <article ref={rowRef} tabIndex={-1} data-account-id={account.id} className={`record-row account-grid${selected ? ' row-selected' : ''}${focused ? ' row-focus-highlight' : ''}`}>
    <div className="account-identity"><input className="row-selector" type="checkbox" checked={selected} onChange={select} aria-label={`选择 ${account.label}`} /><div><a className="entity-link" href={`#/accounts?focus_account_id=${account.id}`}><strong>{account.label}</strong></a><a className="entity-chip" href={`#/sites?focus_site_id=${account.site_id}`}>{site?.name || `站点 #${account.site_id}`}</a><span>{credentialLabel(account.credential_type, site?.platform)}{site?.platform === 'sub2api' && account.credential_refresh_configured ? ` · 自动续期${account.credential_expires_at ? `至 ${formatTime(account.credential_expires_at)}` : ''}` : ''}</span></div></div>
    <div className="account-status"><StatusBadge status={account.enabled ? account.status : 'disabled'} />{routeTask ? <AccountRouteResult item={routeTask} /> : needsCredential ? <button className="inline-entity-action account-status-detail" type="button" onClick={credential} title={account.last_error ? siteErrorMessage(account.last_error) : '需要更新凭证'}>{account.last_error ? siteErrorMessage(account.last_error) : '需要更新凭证'}</button> : account.last_error ? <OperationDetails className="account-status-detail" label={siteErrorMessage(account.last_error)} ariaLabel={`查看 ${account.label} 状态说明`} title={siteErrorMessage(account.last_error)}><p className="operation-details-summary">{siteErrorMessage(account.last_error)}</p></OperationDetails> : account.consecutive_failures > 0 && <span>{account.consecutive_failures} 次连续失败</span>}</div>
    <div><strong className="account-balance-amount">{formatAccountBalance(account)}</strong>{latestCheckin?.balance_delta !== undefined && Math.abs(latestCheckin.balance_delta) > 0.000001 && <em className={latestCheckin.balance_delta > 0 ? 'balance-delta balance-delta--gain' : 'balance-delta balance-delta--loss'}>{latestCheckin.balance_delta > 0 ? '+' : ''}{latestCheckin.balance_delta.toFixed(2)} {latestCheckin.balance_currency || account.balance_currency}</em>}<span>{apiKeyOnly ? 'API Key 不读取余额' : account.balance_updated_at ? formatTime(account.balance_updated_at) : '尚未同步'}</span></div>
    <div><StatusBadge status={apiKeyOnly ? 'unsupported' : account.last_checkin_status} /><span>{apiKeyOnly ? '需要登录凭证' : account.last_checkin_at ? formatTime(account.last_checkin_at) : '尚无记录'}</span></div>
    <div><strong>{account.auto_checkin ? '签到' : '—'} / {account.auto_refresh ? '刷新' : '—'}</strong><span>{account.timezone || site?.timezone || '站点时区'}</span></div>
    <div className="account-actions">
      <button className="icon-button icon-button--surface account-action account-action--checkin" type="button" onClick={() => task('checkin')} disabled={busy || taskUnconfirmed || !checkinAvailability.canRunServer} aria-label="签到" title={taskUnconfirmed ? '原操作结果待确认，请先核实或重新检查结果' : checkinAvailability.reason || '签到'}>
        {busyKind === 'checkin' ? <RefreshCw className="spin" size={16} /> : <CalendarCheck size={16} />}
      </button>
      <button className="icon-button icon-button--surface account-action account-action--balance" type="button" onClick={() => task('refresh')} disabled={busy || taskUnconfirmed || apiKeyOnly} aria-label="余额" title={taskUnconfirmed ? '原操作结果待确认，请先核实或重新检查结果' : apiKeyOnly ? 'API Key 不读取余额' : '刷新余额'}>
        {busyKind === 'refresh' ? <RefreshCw className="spin" size={16} /> : <WalletCards size={16} />}
      </button>
      <button className="icon-button icon-button--surface account-action account-action--route" type="button" onClick={() => task('model_refresh')} disabled={busy || taskUnconfirmed} aria-label="同步路由" title={taskUnconfirmed ? '原操作结果待确认，请先核实或重新检查结果' : '刷新模型并更新路由'}>
        {busyKind === 'model_refresh' ? <RefreshCw className="spin" size={16} /> : <Route size={16} />}
      </button>
      <button className="icon-button icon-button--surface account-action account-action--credential" type="button" onClick={credential} disabled={busy} aria-label="凭证" title="更新凭证">
        <KeyRound size={16} />
      </button>
      <button className="icon-button icon-button--surface account-action account-action--copy" type="button" onClick={copy} aria-label={`复制 ${account.label} 信息`} title="复制账号信息"><Copy size={16} /></button>
      <button className="icon-button icon-button--surface account-action account-action--edit" type="button" onClick={edit} disabled={busy} aria-label={`编辑 ${account.label}`} title="编辑账号设置"><Pencil size={16} /></button>
      <button className="icon-button icon-button--surface danger-button account-action account-action--danger" type="button" onClick={remove} disabled={busy} aria-label={`删除 ${account.label}`} title="删除账号"><Trash2 size={16} /></button>
    </div>
  </article>
}

function AccountRouteResult({ item }: { item: TaskItem }) {
  const recovery = siteTaskRecovery(item)
  const labels: Record<TaskItem['status'], string> = {
    queued: '路由等待同步', submitting: '路由正在提交', running: '路由同步中',
    success: '路由已同步', partial: '路由部分完成', failed: '路由同步失败',
    cancelled: '路由同步已取消', unknown: '路由结果待确认',
  }
  const routes = routeTaskSummary(item)
  const title = [labels[item.status], item.message && siteErrorMessage(item.message), ...routes.map((route) => `${route.name}：${route.status === 'failed' ? siteErrorMessage(route.error || 'request_failed') : route.status === 'updated' ? '已更新' : route.status === 'deactivated' ? '已停用' : '已确认'}`)].filter(Boolean).join('\n')
  return <span className="account-route-result" data-status={item.status} title={title}>
    <OperationDetails label={labels[item.status]} ariaLabel={`查看 ${item.target.title} 渠道结果`} title={title}>
      <p className="operation-details-summary">{labels[item.status]}{item.message && `：${siteErrorMessage(item.message)}`}</p>
      {recovery && <a className="text-button" href={recovery.href}>{recovery.text}</a>}
      {routes.length > 0 && <div className="account-route-breakdown"><ul>{routes.map((route) => <li key={`${route.name}:${route.status}`} data-status={route.status}><span>{route.name}</span><em>{route.status === 'updated' ? '已更新' : route.status === 'unchanged' ? '已确认' : route.status === 'deactivated' ? '已停用' : `失败${route.error ? ` · ${siteErrorMessage(route.error)}` : ''}`}</em></li>)}</ul></div>}
    </OperationDetails>
  </span>
}

function SortableHead({ label, sortKey, active, direction, choose }: { label: string; sortKey: AccountSort; active: AccountSort; direction: SortDirection; choose: (key: AccountSort) => void }) {
  const Icon = active === sortKey ? direction === 'asc' ? ArrowUp : ArrowDown : ArrowUpDown
  return <button className={`sortable-head${active === sortKey ? ' is-active' : ''}`} type="button" onClick={() => choose(sortKey)} aria-label={`按${label}${active === sortKey && direction === 'asc' ? '降序' : '升序'}排列`}>{label}<Icon size={13} /></button>
}

function CreateAccountFormView({ form, setForm, sites, saving, submit }: { form: CreateAccountForm; setForm: React.Dispatch<React.SetStateAction<CreateAccountForm>>; sites: Site[]; saving: boolean; submit: (event: React.FormEvent) => void }) {
  const field = (key: keyof CreateAccountForm, value: string | number | boolean) => setForm((current) => ({ ...current, [key]: value }))
  const platform = sites.find((site) => site.id === form.site_id)?.platform || ''
  const supportsCheckin = platformSupportsCheckin(platform)
  const changeSite = (siteId: number) => {
    const nextPlatform = sites.find((site) => site.id === siteId)?.platform || ''
    setForm((current) => ({
      ...current,
      site_id: siteId,
      credential_type: normalizeCredentialType(nextPlatform, current.credential_type),
      user_id: nextPlatform === 'sub2api' ? 0 : current.user_id,
      auto_checkin: platformSupportsCheckin(nextPlatform) ? current.auto_checkin : false,
    }))
  }
  return <form className="console-form" onSubmit={submit}>
    <label><span>所属站点</span><select value={form.site_id} onChange={(event) => changeSite(Number(event.target.value))}>{sites.map((site) => <option value={site.id} key={site.id}>{site.name}</option>)}</select></label>
    <label><span>账号名称</span><input required maxLength={191} value={form.label} onChange={(event) => field('label', event.target.value)} placeholder="例如主账号" /></label>
    <CredentialFields form={form} field={field} platform={platform} />
    <label><span>账号时区（可选）</span><input value={form.timezone} onChange={(event) => field('timezone', event.target.value)} placeholder="留空继承站点时区" /></label>
    <div className="checkbox-grid"><label className="checkbox-field"><input type="checkbox" checked={form.enabled} onChange={(event) => field('enabled', event.target.checked)} /><span>启用账号</span></label><label className="checkbox-field"><input type="checkbox" checked={form.auto_checkin} onChange={(event) => field('auto_checkin', event.target.checked)} disabled={form.credential_type === 'api_key' || !supportsCheckin} /><span>{supportsCheckin ? '自动签到' : '该平台不支持签到'}</span></label><label className="checkbox-field"><input type="checkbox" checked={form.auto_refresh} onChange={(event) => field('auto_refresh', event.target.checked)} disabled={form.credential_type === 'api_key'} /><span>自动刷新余额</span></label></div>
    <footer><button className="primary-button" type="submit" disabled={saving || !form.site_id}>{saving ? <RefreshCw className="spin" size={15} /> : <Plus size={15} />}{saving ? '添加中' : '添加账号'}</button></footer>
  </form>
}

function MetadataFormView({ account, site, form, setForm, saving, submit }: { account: SiteAccount; site?: Site; form: MetadataForm; setForm: React.Dispatch<React.SetStateAction<MetadataForm | null>>; saving: boolean; submit: (event: React.FormEvent) => void }) {
  const field = (key: keyof MetadataForm, value: string | boolean) => setForm((current) => current ? { ...current, [key]: value } : current)
  const apiKeyOnly = account.credential_type === 'api_key'
  const supportsCheckin = platformSupportsCheckin(site?.platform || '')
  return <form className="console-form" onSubmit={submit}>
    <label><span>账号名称</span><input required maxLength={191} value={form.label} onChange={(event) => field('label', event.target.value)} /></label>
    <label><span>账号时区（可选）</span><input value={form.timezone} onChange={(event) => field('timezone', event.target.value)} placeholder="留空继承站点时区" /></label>
    <div className="checkbox-grid"><label className="checkbox-field"><input type="checkbox" checked={form.enabled} onChange={(event) => field('enabled', event.target.checked)} /><span>启用账号</span></label><label className="checkbox-field"><input type="checkbox" checked={form.auto_checkin} onChange={(event) => field('auto_checkin', event.target.checked)} disabled={apiKeyOnly || !supportsCheckin} /><span>{supportsCheckin ? '自动签到' : '该平台不支持签到'}</span></label><label className="checkbox-field"><input type="checkbox" checked={form.auto_refresh} onChange={(event) => field('auto_refresh', event.target.checked)} disabled={apiKeyOnly} /><span>自动刷新余额</span></label></div>
    <footer><button className="primary-button" type="submit" disabled={saving}>{saving && <RefreshCw className="spin" size={15} />}{saving ? '保存中' : '保存设置'}</button></footer>
  </form>
}

function CredentialUpdateView({ account, site, form, change, verification, verifying, saving, verify, save }: {
  account: SiteAccount
  site?: Site
  form: CredentialForm
  change: (key: keyof CredentialForm, value: string | number | boolean) => void
  verification: SiteCredentialVerification | null
  verifying: boolean
  saving: boolean
  verify: () => void
  save: () => void
}) {
  const ready = credentialComplete(form)
  return <div className="credential-update">
    <div className={`credential-alert${account.last_error ? ' has-error' : ''}`}>
      <KeyRound size={17} aria-hidden="true" />
      <div>
        <div className="credential-alert-context"><strong>{account.label}</strong><span>{site?.name || `站点 #${account.site_id}`} · {credentialLabel(account.credential_type, site?.platform)}</span></div>
        {account.credential_configured && <p className="credential-alert-note">凭证已加密保存；下方留空保持不变，填写即整体替换。</p>}
        {account.last_error && <p className="credential-alert-error"><CircleAlert size={13} aria-hidden="true" />{siteErrorMessage(account.last_error)}</p>}
      </div>
    </div>
    <AccountCapabilities key={account.id} accountId={account.id} />
    <details className="credential-import-option"><summary>使用浏览器或插件资料（可选）</summary><a className="secondary-button" href={browserImportHref({ accountId: account.id, siteId: account.site_id })}><FileInput size={15} />导入已有账号资料</a></details>
    <div className="console-form credential-update-form"><CredentialFields form={form} field={change} platform={site?.platform || ''} />
      {verification && <div className="credential-verification"><div className="credential-verification-title"><CheckCircle2 size={16} /><strong>凭证验证通过</strong></div><dl><div><dt>用户</dt><dd>{verification.username || '已验证'}{verification.user_id ? ` · ID ${verification.user_id}` : ''}</dd></div><div><dt>余额</dt><dd>{verification.balance == null ? '未提供' : `${verification.balance.toFixed(2)} ${verification.currency || ''}`}</dd></div><div><dt>模型</dt><dd>{verification.model_count} 个</dd></div><div><dt>路由 Key</dt><dd>{verification.routing_key_available ? '已发现' : '未发现'}</dd></div></dl></div>}
      <footer className="credential-update-actions"><button className="secondary-button" type="button" onClick={verify} disabled={!ready || verifying || saving}>{verifying && <RefreshCw className="spin" size={15} />}{verifying ? '验证中' : '验证凭证'}</button><button className="primary-button" type="button" onClick={save} disabled={!verification || verifying || saving}>{saving && <RefreshCw className="spin" size={15} />}{saving ? '保存中' : '保存新凭证'}</button></footer>
    </div>
  </div>
}

function CredentialFields<T extends CredentialForm>({ form, field, platform }: { form: T; field: (key: keyof T, value: string | number | boolean) => void; platform: string }) {
  const options = credentialOptions(platform)
  const supportsRefresh = platform === 'sub2api' && form.credential_type === 'access_token'
  return <section className="embedded-form-section credential-section"><label><span>凭证类型</span><select value={form.credential_type} onChange={(event) => field('credential_type', event.target.value)}>{options.map((option) => <option value={option} key={option}>{credentialLabel(option, platform)}</option>)}</select></label>{form.credential_type === 'username_password' ? <div className="form-grid"><label><span>用户名</span><input required value={form.username} onChange={(event) => field('username', event.target.value)} autoComplete="username" /></label><label><span>密码</span><SecretInput required value={form.password} change={(value) => field('password', value)} autoComplete="current-password" /></label></div> : <label><span>{credentialLabel(form.credential_type, platform)}</span><SecretInput required value={form.credential} change={(value) => field('credential', value)} placeholder={platform === 'sub2api' && form.credential_type === 'access_token' ? '填写浏览器存储中的 auth token' : '凭证将加密保存'} /></label>}{!['api_key', 'username_password'].includes(form.credential_type) && platform !== 'sub2api' && <label><span>上游用户 ID{form.credential_type === 'cookie' ? '' : '（自动识别失败时填写）'}</span><input required={form.credential_type === 'cookie'} type="number" min="1" value={form.user_id || ''} onChange={(event) => field('user_id', Number(event.target.value))} placeholder="用户个人中心显示的数字 ID" /></label>}{supportsRefresh && <><div className="form-grid"><label><span>Refresh Token（可选）</span><SecretInput value={form.refresh_token} change={(value) => field('refresh_token', value)} placeholder="用于访问令牌自动续期" /></label><label><span>访问令牌过期时间（可选）</span><input type="text" inputMode="numeric" pattern="[0-9]*" value={form.expires_at} onChange={(event) => field('expires_at', event.target.value.replace(/[^0-9]/g, ''))} placeholder="例如 1786982260314" /></label></div><div className="form-help">过期时间可留空，系统可从令牌自动读取；建议填写 Refresh Token 以自动续期。很多站点只保留最后一次登录，Refresh Token 续期后还会换新，浏览器和 PivotFlow 共用同一会话时会互相顶掉，导致一方反复失效。建议给 PivotFlow 单独登录一个账号，或在站点后台关闭会话绑定。</div></>}{form.credential_type === 'api_key' && <div className="form-help">模型 API Key 只用于发现模型和路由，不支持余额、签到或公告。</div>}</section>
}


function credentialComplete(form: CredentialForm): boolean {
  if (form.credential_type === 'username_password') return Boolean(form.username.trim() && form.password)
  if (!form.credential.trim()) return false
  return form.credential_type !== 'cookie' || form.user_id > 0
}

async function runLimited<T>(items: T[], worker: (item: T) => Promise<void>, concurrency = 3): Promise<void> {
  let cursor = 0
  const run = async () => { while (cursor < items.length) await worker(items[cursor++]) }
  await Promise.all(Array.from({ length: Math.min(concurrency, items.length) }, run))
}
