import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import {
  Activity, ArrowRight, BellRing, CalendarClock, Check, CheckCircle2, ChevronRight, Clock3, ExternalLink, FileClock, Gauge, Network,
  Database, DatabaseBackup, RefreshCw, RotateCcw, Route, Save, Search, ShieldAlert, Sun, Moon, Monitor,
  KeyRound, ListPlus, Palette, PanelsTopLeft, Pencil, Play, Plus, Power, Settings, SlidersHorizontal, TimerReset, Trash2, Type, Wrench, X,
  Code, Image as ImageIcon, Maximize2, Layers, Shuffle,
} from 'lucide-react'
import { APIRequestError, checkForUpdates, createSystemAccessToken, deleteSystemAccessToken, getModelAliasInventory, getSystemAccessTokens, getSystemSettings, resetSystemSetting, updateSystemAccessToken, updateSystemSettings } from '../api'
import type { ModelAliasCandidate, ModelAliasInventory, ModelAliasSuggestion, SystemAccessToken, SystemSetting, UpgradeReadinessView, VersionArtifactIdentity, VersionInfo, VersionReleaseClass } from '../types'
import { EmptyState, ErrorState, LoadingState, OperationNotice, PageHeader } from './shared'
import { WebhookSettingsPanel } from './SettingsPage'
import { BackupSettingsPanel } from './BackupSettingsPanel'
import RequestCachePanel from './RequestCachePanel'
import AdminSessionsPanel from './AdminSessionsPanel'
import { Modal } from './siteShared'
import HelpTip from '../components/HelpTip'
import { adoptSuggestions, aliasMembers, parseAliasDraft, serializeAliasDraft, validateAliasDraft, withMembers } from './modelAliasDraft'
import type { AliasDraft, AliasDraftIssue } from './modelAliasDraft'
import {
  byteSettingUnit,
  formatByteSettingValue,
  isByteSettingKey,
  validateWallpaperInput,
} from '../settingsFields'
import type { ByteSettingKey } from '../settingsFields'
import { balanceSamplingSetting, editByteSetting, groupSettingsForWorkspace, settingGroup } from './settingsWorkspace'
import { parseSettingRevisionConflict, type SettingRevisionConflict } from './configConflict'
import {
  applyThemeCustomization, backgroundDimRange, glassPresetValues, readThemeCustomization, rerollWallpaper,
  resetThemeCustomization, surfaceBlurRange, surfaceOpacityRange, themeFontOptions,
} from '../theme'
import type {
  ThemeBackgroundFit, ThemeContentWidth, ThemeCustomization, ThemeFont, ThemeMotion, ThemePreference, ThemePreset,
  ThemeRadius, ThemeSidebarWidth,
} from '../theme'
import './settingsRefinement.css'

// 分组只留名字：副标题（如外观→“主题与显示偏好”）是对标题的复述，纯噪音。
const groups = [
  { key: 'appearance', label: '外观', icon: Sun },
  { key: 'automation', label: '自动任务', icon: CalendarClock },
  { key: 'routing', label: '路由策略', icon: Route },
  { key: 'cache', label: '请求缓存', icon: Database },
  { key: 'timeouts', label: '请求超时', icon: Clock3 },
  { key: 'cooldown', label: '故障冷却', icon: TimerReset },
  { key: 'capacity', label: '并发容量', icon: Gauge },
  { key: 'health', label: '健康检测', icon: Activity },
  { key: 'logs', label: '日志界面', icon: FileClock },
  { key: 'websocket', label: '长连接', icon: Network },
  { key: 'maintenance', label: '更新维护', icon: Wrench },
  { key: 'advanced', label: '高级兼容', icon: ShieldAlert },
] as const

type GroupKey = typeof groups[number]['key']

const sections = [
  { key: 'runtime', label: '运行设置', icon: SlidersHorizontal },
  { key: 'notifications', label: '通知设置', icon: BellRing },
  { key: 'backup', label: '配置备份与恢复', icon: DatabaseBackup },
  { key: 'system-access', label: '系统访问', icon: KeyRound },
] as const

export default function SystemSettingsPageV2() {
  const location = useLocation()
  const navigate = useNavigate()
  const scopeParams = new URLSearchParams(location.search)
  const section = sections.find((item) => item.key === scopeParams.get('section'))?.key || 'runtime'
  const group = groups.find((item) => item.key === scopeParams.get('group'))?.key || 'routing'
  const setSection = (value: typeof sections[number]['key']) => {
    const next = new URLSearchParams(location.search)
    next.set('section', value)
    navigate(`/system?${next}`)
  }
  const setGroup = (value: GroupKey) => {
    const next = new URLSearchParams(location.search)
    next.set('section', 'runtime')
    next.set('group', value)
    navigate(`/system?${next}`)
  }
  const sectionTabsId = useId()
  const [settings, setSettings] = useState<SystemSetting[]>([])
  const [values, setValues] = useState<Record<string, string>>({})
  const [dirty, setDirty] = useState<Set<string>>(new Set())
  const [query, setQuery] = useState('')
  const [onlyModified, setOnlyModified] = useState(false)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [appearance, setAppearance] = useState<ThemeCustomization>(readThemeCustomization)
  const [versionInfo, setVersionInfo] = useState<VersionInfo | null>(null)
  const [checkingVersion, setCheckingVersion] = useState(false)
  const [refreshing, setRefreshing] = useState(false)
  const [aliasRefreshTick, setAliasRefreshTick] = useState(0)
  const [aliasFocusTick, setAliasFocusTick] = useState(0)
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({})
  const [byteDrafts, setByteDrafts] = useState<Record<string, string>>({})
  const [revisionConflict, setRevisionConflict] = useState<SettingRevisionConflict | null>(null)
  const [resolvingRevisionConflict, setResolvingRevisionConflict] = useState(false)
  const [pendingFieldFocus, setPendingFieldFocus] = useState<string | null>(null)
  const editorScroll = useRef<HTMLDivElement>(null)

  useEffect(() => { setQuery(''); setOnlyModified(false) }, [location.search])

  const reloadSettings = async () => {
    if (saving || refreshing) return
    // 有未保存修改时先确认：load 会用服务器值覆盖本地草稿。
    if (dirty.size && !window.confirm(`有 ${dirty.size} 项未保存的修改，刷新将丢弃这些修改，继续？`)) return
    setRefreshing(true)
    try {
      await load()
      // 别名清单不在 getSystemSettings 里，要单独通知面板重拉。
      setAliasRefreshTick((tick) => tick + 1)
    } finally { setRefreshing(false) }
  }

  const load = useCallback(async (signal?: AbortSignal) => {
    setLoading(true)
    setError('')
    try {
      const data = await getSystemSettings(signal)
      setSettings(data)
      setValues(Object.fromEntries(data.map((setting) => [setting.key, setting.value])))
      setDirty(new Set())
      setFieldErrors({})
      setByteDrafts({})
      setRevisionConflict(null)
    } catch (reason) {
      if (!signal?.aborted) setError(reason instanceof Error ? reason.message : '系统设置加载失败')
    } finally {
      if (!signal?.aborted) setLoading(false)
    }
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    void load(controller.signal)
    return () => controller.abort()
  }, [load])

  useEffect(() => {
    const update = () => setAppearance(readThemeCustomization())
    window.addEventListener('fusion:theme-changed', update)
    return () => window.removeEventListener('fusion:theme-changed', update)
  }, [])

  useEffect(() => {
    if (!dirty.size) return
    const warn = (event: BeforeUnloadEvent) => { event.preventDefault(); event.returnValue = '' }
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [dirty.size])

  const counts = useMemo(() => Object.fromEntries(groups.map(({ key }) => [key, settings.filter((item) => settingGroup(item.key) === key).length])), [settings])
  const activeGroup = groups.find((item) => item.key === group) || groups[0]
  const visible = useMemo(() => {
    const normalized = query.trim().toLowerCase()
    return settings.filter((setting) => {
      if (setting.key === 'model_alias_groups') return false
      if (onlyModified && !dirty.has(setting.key)) return false
      const searchable = `${settingLabel(setting)} ${settingHelp(setting)} ${setting.key} ${setting.description}`.toLowerCase()
      return normalized ? searchable.includes(normalized) : onlyModified || settingGroup(setting.key) === group
    })
  }, [dirty, group, onlyModified, query, settings])
  const workspaceSections = useMemo(() => groupSettingsForWorkspace(visible), [visible])
  const showAliases = (!onlyModified || dirty.has('model_alias_groups')) && (query.trim()
    ? '模型统一映射 别名 model_alias_groups'.includes(query.trim().toLowerCase()) : onlyModified || group === 'routing')
  const aliasIssues = useMemo(
    () => validateAliasDraft(parseAliasDraft(values.model_alias_groups || '[]')),
    [values.model_alias_groups],
  )

  const reportFieldError = useCallback((key: string, message: string) => {
    setFieldErrors((current) => {
      if ((current[key] || '') === message) return current
      const next = { ...current }
      if (message) next[key] = message
      else delete next[key]
      return next
    })
  }, [])

  useEffect(() => {
    if (editorScroll.current) editorScroll.current.scrollTop = 0
  }, [group, section, onlyModified, query])

  useEffect(() => {
    if (!pendingFieldFocus) return
    const frame = requestAnimationFrame(() => {
      const input = document.querySelector<HTMLInputElement>(`[data-setting-key="${CSS.escape(pendingFieldFocus)}"] input`)
      if (!input) return
      input.focus({ preventScroll: true })
      input.scrollIntoView({ block: 'center', inline: 'nearest' })
      setPendingFieldFocus(null)
    })
    return () => cancelAnimationFrame(frame)
  }, [pendingFieldFocus, group, section, onlyModified, query, location.key])

  const discard = () => {
    if (!window.confirm(`放弃 ${dirty.size} 项未保存的修改？`)) return
    setValues(Object.fromEntries(settings.map((setting) => [setting.key, setting.value])))
    setDirty(new Set())
    setOnlyModified(false)
    setFieldErrors({})
    setByteDrafts({})
  }

  const change = (key: string, value: string) => {
    setValues((current) => ({ ...current, [key]: value }))
    setDirty((current) => {
      const next = new Set(current)
      const original = settings.find((item) => item.key === key)?.value
      if (value === original) next.delete(key)
      else next.add(key)
      return next
    })
  }

  const changeByteDraft = (setting: SystemSetting, draft: string) => {
    const edit = editByteSetting(setting.key as ByteSettingKey, draft, setting.value)
    setByteDrafts((current) => ({ ...current, [setting.key]: edit.draft }))
    const value = edit.value
    if (value !== null) setValues((current) => ({ ...current, [setting.key]: value }))
    reportFieldError(setting.key, edit.error)
    setDirty((current) => {
      const next = new Set(current)
      if (edit.dirty) next.add(setting.key)
      else next.delete(setting.key)
      return next
    })
  }

  const save = async () => {
    if (!dirty.size || saving || refreshing) return
    if (revisionConflict) { setError('请先核对最新设置并选择保留草稿或采用最新值。'); return }
    const fieldErrorEntries = Object.entries(fieldErrors)
    if (fieldErrorEntries.length) {
      const [firstKey, firstError] = fieldErrorEntries[0]
      setNotice('')
      setError(`无法保存：${firstError}`)
      const firstSetting = settings.find((setting) => setting.key === firstKey)
      setQuery('')
      setOnlyModified(false)
      if (firstSetting) setGroup(settingGroup(firstSetting.key))
      setPendingFieldFocus(firstKey)
      return
    }
    if (aliasIssues.length) {
      setNotice('')
      setError(`模型统一映射有 ${aliasIssues.length} 处结构错误，请修正高亮行后再保存。`)
      setQuery('')
      setOnlyModified(false)
      setGroup('routing')
      setAliasFocusTick((tick) => tick + 1)
      return
    }
    if (!window.confirm(`保存 ${dirty.size} 项设置？`)) return
    setSaving(true)
    setError('')
    setNotice('')
    try {
      const updates = Object.fromEntries(Array.from(dirty).map((key) => [key, values[key]]))
      const expectedRevisions = Object.fromEntries(Array.from(dirty).flatMap((key) => {
        const revision = settings.find((setting) => setting.key === key)?.revision
        return revision ? [[key, revision]] : []
      }))
      const result = await updateSystemSettings(updates, expectedRevisions)
      setSettings((current) => current.map((setting) => Object.prototype.hasOwnProperty.call(updates, setting.key) ? { ...setting, value: updates[setting.key], revision: result.revisions?.[setting.key] || setting.revision } : setting))
      setNotice(result.message)
      setDirty(new Set())
      setFieldErrors({})
      setByteDrafts({})
      setRevisionConflict(null)
    } catch (reason) {
      const conflict = reason instanceof APIRequestError && reason.status === 409 ? parseSettingRevisionConflict(reason.data) : null
      if (conflict) {
        setRevisionConflict(conflict)
        setError('')
      } else {
        setError(reason instanceof Error ? reason.message : '保存失败')
      }
    } finally {
      setSaving(false)
    }
  }

  const reset = async (setting: SystemSetting) => {
    if (revisionConflict) { setError('请先核对最新设置并选择保留草稿或采用最新值。'); return }
    if (!window.confirm(`将“${settingLabel(setting)}”恢复为默认值？`)) return
    setSaving(true)
    setError('')
    setNotice('')
    try {
      const result = await resetSystemSetting(setting.key, setting.revision)
      setValues((current) => ({ ...current, [setting.key]: setting.default_value }))
      setSettings((current) => current.map((item) => item.key === setting.key ? { ...item, value: setting.default_value, revision: result.revision || item.revision } : item))
      setDirty((current) => {
        const next = new Set(current)
        next.delete(setting.key)
        return next
      })
      reportFieldError(setting.key, '')
      setByteDrafts((current) => {
        const next = { ...current }
        delete next[setting.key]
        return next
      })
      setNotice(result.message)
    } catch (reason) {
      const conflict = reason instanceof APIRequestError && reason.status === 409 ? parseSettingRevisionConflict(reason.data) : null
      if (conflict) {
        setRevisionConflict(conflict)
        setError('')
      } else {
        setError(reason instanceof Error ? reason.message : '重置失败')
      }
    } finally {
      setSaving(false)
    }
  }

  const resolveRevisionConflict = async (useLatest: boolean) => {
    if (resolvingRevisionConflict) return
    setResolvingRevisionConflict(true); setError('')
    try {
      const latest = await getSystemSettings()
      setSettings(latest)
      if (useLatest) {
        const changed = new Set(revisionConflict?.changed_keys || [])
        setValues((current) => {
          const next = { ...current }
          for (const setting of latest) {
            if (current[setting.key] === undefined || changed.has(setting.key)) next[setting.key] = setting.value
          }
          return next
        })
        setDirty((current) => new Set([...current].filter((key) => !changed.has(key))))
        setNotice(`已采用 ${changed.size} 项冲突设置的最新值；其他草稿仍保留。`)
      } else {
        setValues((current) => {
          const next = { ...current }
          for (const setting of latest) {
            if (next[setting.key] === undefined) next[setting.key] = setting.value
          }
          return next
        })
        setNotice('已核对最新版本；你的草稿仍保留。再次保存代表确认覆盖草稿涉及的最新配置。')
      }
      setRevisionConflict(null)
      setAliasRefreshTick((tick) => tick + 1)
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : '最新设置读取失败，草稿仍保留')
    } finally {
      setResolvingRevisionConflict(false)
    }
  }

  const changeAppearance = (patch: Partial<ThemeCustomization>, label: string, successMessage?: string) => {
    const next = { ...appearance, ...patch }
    setAppearance(next)
    applyThemeCustomization(next)
    window.dispatchEvent(new CustomEvent('fusion:theme-changed', { detail: next.preference }))
    setNotice(successMessage || `已应用${label}`)
  }

  const resetAppearance = () => {
    const next = resetThemeCustomization()
    setAppearance(next)
    window.dispatchEvent(new CustomEvent('fusion:theme-changed', { detail: next.preference }))
    setNotice('外观已恢复默认')
  }

  const checkUpdates = async () => {
    setCheckingVersion(true)
    setError('')
    try {
      const result = await checkForUpdates()
      setVersionInfo(result)
      setNotice(result.error ? '上游版本检查未完成' : '已完成 PivotFlow 上游版本检查')
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : '上游版本检查失败')
    } finally {
      setCheckingVersion(false)
    }
  }

  if (loading && !settings.length) return <div className="workspace-page"><LoadingState label="正在加载系统设置" /></div>
  if (error && !settings.length) return <div className="workspace-page"><ErrorState message={error} retry={() => void load()} /></div>

  const ActiveGroupIcon = activeGroup.icon

  return <div className="workspace-page system-settings-page system-settings-page--v2">
    <PageHeader
      icon={Settings}
      title="系统设置"
      tone="graphite"
      actions={section === 'runtime' && group !== 'appearance' ? <>
        <label className="settings-modified-filter"><input type="checkbox" checked={onlyModified} onChange={(event) => setOnlyModified(event.target.checked)} />仅看已修改{dirty.size > 0 && <span>{dirty.size}</span>}</label>
        <button className="icon-button icon-button--surface" type="button" onClick={() => void reloadSettings()} disabled={refreshing || saving} aria-label="刷新系统设置" title="从服务器重新读取"><RefreshCw size={18} className={refreshing ? 'spin' : undefined} /></button>
      </> : undefined}
    />

    <div className="view-tabs system-settings-tabs" role="tablist" aria-label="系统设置分类" onKeyDown={(event) => {
      if (event.altKey || event.ctrlKey || event.metaKey || !['ArrowRight', 'ArrowLeft', 'Home', 'End'].includes(event.key)) return
      event.preventDefault()
      const index = sections.findIndex((item) => item.key === section)
      const next = event.key === 'Home' ? 0 : event.key === 'End' ? sections.length - 1 : (index + (event.key === 'ArrowRight' ? 1 : -1) + sections.length) % sections.length
      setSection(sections[next].key)
      document.getElementById(`${sectionTabsId}-tab-${sections[next].key}`)?.focus()
    }}>
      {sections.map(({ key, label, icon: Icon }) => <button id={`${sectionTabsId}-tab-${key}`} aria-controls={`${sectionTabsId}-panel`} type="button" role="tab" aria-selected={section === key} tabIndex={section === key ? 0 : -1} className={section === key ? 'is-active' : ''} onClick={() => setSection(key)} key={key}><Icon size={17} />{label}</button>)}
    </div>

    <section className="system-settings-panel" id={`${sectionTabsId}-panel`} role="tabpanel" aria-labelledby={`${sectionTabsId}-tab-${section}`} tabIndex={0}>
      {notice && <OperationNotice onDismiss={() => setNotice('')}><CheckCircle2 size={16} />{notice}</OperationNotice>}
      {error && <OperationNotice tone="error">{error}</OperationNotice>}
      {revisionConflict && <div className="settings-revision-conflict" role="alert">
        <p>以下设置已在其他窗口更新：{revisionConflict.changed_keys.join('、')}。当前草稿均已保留，需先核对最新 revision。</p>
        <div><button type="button" className="secondary-button" disabled={resolvingRevisionConflict} onClick={() => void resolveRevisionConflict(false)}>{resolvingRevisionConflict ? '核对中' : '保留草稿并核对最新版本'}</button><button type="button" className="secondary-button" disabled={resolvingRevisionConflict} onClick={() => void resolveRevisionConflict(true)}>使用最新值</button></div>
      </div>}
    {section === 'notifications' ? <WebhookSettingsPanel /> : section === 'backup' ? <BackupSettingsPanel /> : section === 'system-access' ? <><AdminSessionsPanel /><SystemAccessTokensPanel /></> : <>
      <div className="settings-layout">
        <aside className="settings-groups" aria-label="设置分类">
          {groups.map(({ key, label, icon: Icon }) => <button className={group === key && !query.trim() && !onlyModified ? 'is-active' : ''} type="button" aria-pressed={group === key && !query.trim() && !onlyModified} onClick={() => { setGroup(key); setQuery(''); setOnlyModified(false) }} key={key}>
            <span className="settings-group-icon"><Icon size={18} /></span>
            <span className="settings-group-copy"><strong>{label}{[...dirty].some((item) => settingGroup(item) === key) && <i className="settings-dirty-marker" aria-label="有未保存修改" />}</strong></span>
            {key !== 'appearance' && <em>{counts[key] || 0}</em>}
          </button>)}
        </aside>

        <section className="settings-editor">
          <div className="settings-editor-toolbar">
            <div className="settings-editor-heading">
              <span><ActiveGroupIcon size={19} /></span>
              <div><h2 id={`${sectionTabsId}-editor-title`}>{onlyModified ? '未保存修改' : query.trim() ? '搜索结果' : activeGroup.label}</h2>{query.trim() && <p role="status">{visible.length + Number(showAliases)} 项结果</p>}</div>
            </div>
            <label className="search-field settings-search"><Search size={17} /><input value={query} onChange={(event) => setQuery(event.target.value)} placeholder="搜索全部设置" aria-label="搜索全部设置" />{query && <button type="button" className="search-clear" aria-label="清除设置搜索" title="清除搜索" onClick={() => setQuery('')}><X size={15} /></button>}</label>
          </div>

          {workspaceSections.length + Number(showAliases) > 1 && <nav className="settings-local-nav" aria-label="当前设置分组">
            {showAliases && <button type="button" onClick={() => {
              const target = editorScroll.current?.querySelector<HTMLElement>('.model-alias-panel')
              target?.scrollIntoView({ block: 'start' })
              target?.querySelector<HTMLElement>('input, button')?.focus({ preventScroll: true })
            }}>模型统一映射</button>}
            {workspaceSections.map((item) => <button type="button" key={item.id} onClick={() => {
              const target = document.getElementById(`${sectionTabsId}-${item.id}`)
              target?.scrollIntoView({ block: 'start' })
              target?.focus({ preventScroll: true })
            }}>{item.title}<span>{item.settings.length}</span></button>)}
          </nav>}
          <div ref={editorScroll} className="settings-editor-content" role="region" aria-labelledby={`${sectionTabsId}-editor-title`} tabIndex={0}>
          <fieldset className="settings-fields" disabled={saving || refreshing}>
          {group === 'appearance' && !query.trim() && !onlyModified ? <AppearancePanel customization={appearance} change={changeAppearance} reset={resetAppearance} clearNotice={() => setNotice('')} /> : <>
          {showAliases && <ModelAliasPanel value={values.model_alias_groups || '[]'} change={(value) => change('model_alias_groups', value)} refreshTick={aliasRefreshTick} validationIssues={aliasIssues} focusIssuesTick={aliasFocusTick} />}
          {group === 'advanced' && !query.trim() && <div className="settings-risk-note"><ShieldAlert size={17} /><span>这些设置用于特殊兼容场景。不了解具体影响时请保持默认值。</span></div>}

          {!visible.length && !showAliases ? <EmptyState label={onlyModified ? '没有未保存的修改' : '没有符合条件的设置'} /> : <div className={`settings-section-grid${workspaceSections.length > 1 ? ' settings-section-grid--multiple' : ''}`}>
            {workspaceSections.map((item) => <section className="settings-workspace-section" key={item.id} data-settings-section={item.id} aria-labelledby={`${sectionTabsId}-${item.id}`}>
              <header><div className="heading-with-hint"><h3 id={`${sectionTabsId}-${item.id}`} tabIndex={-1}>{item.title}</h3>{item.caption && <HelpTip label={item.title} text={item.caption} />}</div></header>
              <div className="setting-list">{item.settings.map((setting) => <article className={`setting-row${dirty.has(setting.key) ? ' setting-row--dirty' : ''}${fieldErrors[setting.key] ? ' setting-row--invalid' : ''}`} key={setting.key} data-setting-key={setting.key}>
              <div className="setting-copy"><strong title={setting.key}>{settingLabel(setting)}<HelpTip label={settingLabel(setting)} text={settingHelp(setting)} code={setting.key} /></strong>{!setting.editable && <p className="setting-readonly-note">{setting.disabled_reason || '此设置当前只读'}</p>}</div>
              <div className="setting-control">
                <SettingInput
                  setting={setting}
                  value={values[setting.key] ?? ''}
                  change={(value) => change(setting.key, value)}
                  error={fieldErrors[setting.key] || ''}
                  byteDraft={byteDrafts[setting.key]}
                  changeByteDraft={(draft) => changeByteDraft(setting, draft)}
                />
                {setting.value_type !== 'bool' && settingUnit(setting.key) && <span>{settingUnit(setting.key)}</span>}
              </div>
              <div className="setting-actions">
                <div className="setting-activation">
                  <small>默认值：{formatDefault(setting)}</small>
                </div>
                <button className="icon-button icon-button--surface" type="button" onClick={() => void reset(setting)} disabled={!setting.editable || saving || (values[setting.key] === setting.default_value && !dirty.has(setting.key))} aria-label={`重置 ${settingLabel(setting)}`} title="恢复默认值"><RotateCcw size={16} /></button>
              </div>
            </article>)}</div>
            </section>)}
          </div>}
          {group === 'cache' && !query.trim() && <RequestCachePanel unsavedCount={[...dirty].filter((key) => settingGroup(key) === 'cache').length} />}
          {group === 'maintenance' && !query.trim() && <UpdatePanel info={versionInfo} checking={checkingVersion} check={checkUpdates} />}
          </>}
          </fieldset>
          </div>
        </section>
      </div>
    </>}
    </section>
    {dirty.size > 0 && <footer className="settings-savebar" aria-label="未保存的设置">
      <span role="status"><i aria-hidden="true" /><strong>{dirty.size} 项未保存</strong></span>
      <div><button className="secondary-button" type="button" disabled={saving || refreshing} onClick={discard}><RotateCcw size={16} />放弃修改</button><button className="primary-button" type="button" disabled={saving || refreshing || Boolean(revisionConflict)} onClick={() => void save()}><Save size={16} />{saving ? '保存中' : '保存更改'}</button></div>
    </footer>}
  </div>
}

function formatSystemTokenDate(value?: number): string {
  if (!value) return '未使用'
  return new Intl.DateTimeFormat('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false }).format(new Date(value))
}

const systemAccessScopeLabels: Record<string, string> = {
  'channels.read': '渠道状态',
  'routes.read': '路由诊断',
  'logs.read': '错误日志',
  'metrics.read': '运行指标',
}

function SystemAccessTokensPanel() {
  const [tokens, setTokens] = useState<SystemAccessToken[]>([])
  const [scopes, setScopes] = useState<string[]>([])
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [editing, setEditing] = useState<SystemAccessToken | 'new' | null>(null)
  const [createdSecret, setCreatedSecret] = useState('')
  const [copyingSecret, setCopyingSecret] = useState(false)

  const load = useCallback(async (signal?: AbortSignal) => {
    setLoading(true); setError('')
    try { const data = await getSystemAccessTokens(signal); setTokens(data.tokens || []); setScopes(data.scopes || []) }
    catch (reason) { if (!signal?.aborted) setError(reason instanceof Error ? reason.message : '系统访问令牌加载失败') }
    finally { if (!signal?.aborted) setLoading(false) }
  }, [])

  useEffect(() => { const controller = new AbortController(); void load(controller.signal); return () => controller.abort() }, [load])

  const save = async (value: { description: string; scopes: string[]; expires_at: number; is_active: boolean }) => {
    setSaving(true); setError(''); setNotice('')
    try {
      if (editing === 'new') {
        const created = await createSystemAccessToken(value); setTokens((current) => [created, ...current]); setCreatedSecret(created.token || ''); setNotice('系统访问令牌已创建')
      } else if (editing) {
        const updated = await updateSystemAccessToken(editing.id, value); setTokens((current) => current.map((item) => item.id === updated.id ? { ...item, ...updated } : item)); setNotice('系统访问令牌已更新')
      }
      setEditing(null)
    } catch (reason) { setError(reason instanceof Error ? reason.message : '保存系统访问令牌失败') }
    finally { setSaving(false) }
  }

  const toggle = async (token: SystemAccessToken) => {
    try { const updated = await updateSystemAccessToken(token.id, { is_active: !token.is_active }); setTokens((current) => current.map((item) => item.id === updated.id ? { ...item, ...updated } : item)); setNotice(updated.is_active ? '令牌已启用' : '令牌已停用') }
    catch (reason) { setError(reason instanceof Error ? reason.message : '更新令牌状态失败') }
  }

  const remove = async (token: SystemAccessToken) => {
    if (!window.confirm(`删除系统访问令牌“${token.description}”？`)) return
    try { await deleteSystemAccessToken(token.id); setTokens((current) => current.filter((item) => item.id !== token.id)); setNotice('系统访问令牌已删除') }
    catch (reason) { setError(reason instanceof Error ? reason.message : '删除系统访问令牌失败') }
  }

  const copyCreatedSecret = async () => {
    setCopyingSecret(true); setError('')
    try {
      if (!navigator.clipboard?.writeText) throw new Error('当前浏览器不允许访问剪贴板')
      await navigator.clipboard.writeText(createdSecret)
      setCreatedSecret('')
      setNotice('完整系统令牌已复制，请妥善保存')
    } catch (reason) {
      setError(reason instanceof Error ? `复制失败：${reason.message}` : '复制失败，请检查浏览器剪贴板权限')
    } finally { setCopyingSecret(false) }
  }

  if (loading) return <section className="system-access-panel"><LoadingState label="正在加载系统访问令牌" /></section>
  return <section className="system-access-panel" aria-label="系统访问令牌">
    <header className="system-access-head"><div className="heading-with-hint"><strong>系统访问令牌</strong><HelpTip label="系统访问令牌" text="用于外部 AI 诊断客户端访问 `/system-api/*`。它与模型调用 Key 完全独立，仅在创建完成时显示一次完整令牌。" /></div><button className="primary-button" type="button" onClick={() => setEditing('new')}><Plus size={16} />创建系统令牌</button></header>
    {notice && <OperationNotice onDismiss={() => setNotice('')}><CheckCircle2 size={16} />{notice}</OperationNotice>}
    {error && <OperationNotice tone="error">{error}</OperationNotice>}
    {!tokens.length ? <div className="system-access-empty"><KeyRound size={22} /><strong>还没有系统访问令牌</strong><span>创建后可为诊断脚本分配独立权限，避免使用管理员会话。</span></div> : <div className="system-access-list">{tokens.map((token) => <article className="system-access-row" key={token.id}><span className={`token-icon${token.is_active ? '' : ' token-icon--off'}`}><KeyRound size={17} /></span><div className="system-access-identity"><strong>{token.description}</strong><code>{token.token_hint}</code><span>{token.scopes.map((scope) => systemAccessScopeLabels[scope] || scope).join(' · ')}</span></div><div><strong>{token.is_active ? '已启用' : '已停用'}</strong><span>最后使用：{formatSystemTokenDate(token.last_used_at)}</span></div><div><strong>{formatSystemTokenDate(token.created_at)}</strong><span>{token.expires_at ? `到期：${formatSystemTokenDate(token.expires_at)}` : '永不过期'}</span></div><div className="row-actions"><button className="icon-button icon-button--surface" type="button" onClick={() => void toggle(token)} aria-label={token.is_active ? '停用系统令牌' : '启用系统令牌'} title={token.is_active ? '停用' : '启用'}>{token.is_active ? <Power size={16} /> : <Play size={16} />}</button><button className="icon-button icon-button--surface" type="button" onClick={() => setEditing(token)} aria-label="编辑系统令牌" title="编辑"><Pencil size={16} /></button><button className="icon-button icon-button--surface danger-button" type="button" onClick={() => void remove(token)} aria-label="删除系统令牌" title="删除"><Trash2 size={16} /></button></div></article>)}</div>}
    {editing && <SystemAccessTokenForm token={editing === 'new' ? undefined : editing} scopes={scopes} saving={saving} close={() => setEditing(null)} save={save} />}
    {createdSecret && <Modal title="系统令牌已创建" close={() => setCreatedSecret('')}><div className="secret-reveal"><p>完整令牌只显示这一次，请立即保存。关闭后无法恢复。</p><code>{createdSecret}</code><button className="primary-button" type="button" disabled={copyingSecret} onClick={() => void copyCreatedSecret()}><Check size={15} />{copyingSecret ? '正在复制' : '复制并关闭'}</button></div></Modal>}
  </section>
}

function SystemAccessTokenForm({ token, scopes, saving, close, save }: { token?: SystemAccessToken; scopes: string[]; saving: boolean; close: () => void; save: (value: { description: string; scopes: string[]; expires_at: number; is_active: boolean }) => void }) {
  const [description, setDescription] = useState(token?.description || '')
  const [selected, setSelected] = useState<string[]>(token?.scopes || scopes)
  const [expires, setExpires] = useState(token?.expires_at ? toDateTimeLocal(token.expires_at) : '')
  const [active, setActive] = useState(token?.is_active ?? true)
  return <Modal title={token ? '编辑系统访问令牌' : '创建系统访问令牌'} close={close}><form className="console-form system-access-form" onSubmit={(event) => { event.preventDefault(); void save({ description: description.trim(), scopes: selected, expires_at: expires ? new Date(expires).getTime() : 0, is_active: active }) }}><label><span>名称</span><input required maxLength={120} value={description} onChange={(event) => setDescription(event.target.value)} placeholder="例如：排障机器人" /></label><label><span>权限范围</span><div className="system-access-scope-list">{scopes.map((scope) => <label className="checkbox-field" key={scope}><input type="checkbox" checked={selected.includes(scope)} onChange={() => setSelected((current) => current.includes(scope) ? current.filter((item) => item !== scope) : [...current, scope])} /><span>{systemAccessScopeLabels[scope] || scope}<small>{scope}</small></span></label>)}</div></label><label><span>到期时间（可选）</span><input type="datetime-local" value={expires} onChange={(event) => setExpires(event.target.value)} /></label><label className="checkbox-field"><input type="checkbox" checked={active} onChange={(event) => setActive(event.target.checked)} />{token ? '启用此令牌' : '创建后启用'}</label><footer><button className="secondary-button" type="button" onClick={close}>取消</button><button className="primary-button" type="submit" disabled={saving || !selected.length}>{saving ? '保存中' : '保存'}</button></footer></form></Modal>
}

function toDateTimeLocal(value: number): string { const date = new Date(value - new Date(value).getTimezoneOffset() * 60_000); return date.toISOString().slice(0, 16) }

// refreshTick 由页面右上角的刷新按钮递增。清单（候选模型与可合并建议）是独立
// 拉取的，不跟着 getSystemSettings 走，不接这个信号的话刷新后建议仍是旧的，
// 在渠道分发同步完模型后回到这里会看不到新建议。
function ModelAliasPanel({ value, change, refreshTick = 0, validationIssues, focusIssuesTick = 0 }: {
  value: string
  change: (value: string) => void
  refreshTick?: number
  validationIssues: AliasDraftIssue[]
  focusIssuesTick?: number
}) {
  const groups = useMemo(() => parseAliasDraft(value), [value])
  const [inventory, setInventory] = useState<ModelAliasInventory | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [pickerFor, setPickerFor] = useState<number | null>(null)
  const [filter, setFilter] = useState('')
  const [expanded, setExpanded] = useState<number | null>(null)
  const [transferOpen, setTransferOpen] = useState(false)
  const rowRefs = useRef(new Map<number, HTMLElement>())
  const issuesByIndex = useMemo(
    () => new Map(validationIssues.map((issue) => [issue.index, issue])),
    [validationIssues],
  )

  const reload = useCallback((signal?: AbortSignal) => {
    setLoading(true)
    getModelAliasInventory(signal)
      .then((data) => { setInventory(data); setError('') })
      .catch((err: Error) => { if (err.name !== 'AbortError') setError(err.message) })
      .finally(() => { if (!signal?.aborted) setLoading(false) })
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    reload(controller.signal)
    return () => controller.abort()
  }, [reload, refreshTick])

  useEffect(() => {
    if (!focusIssuesTick || !validationIssues.length) return
    const firstIndex = validationIssues[0].index
    setFilter('')
    setExpanded(firstIndex)
    const frame = requestAnimationFrame(() => {
      const row = rowRefs.current.get(firstIndex)
      row?.querySelector<HTMLInputElement>(`#alias-canonical-${firstIndex}`)?.focus()
      row?.scrollIntoView({ block: 'nearest' })
    })
    return () => cancelAnimationFrame(frame)
    // 只在显式保存失败时定位；实时输入导致的错误数组更新不应抢走焦点。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focusIssuesTick])

  const commit = (next: AliasDraft[]) => change(serializeAliasDraft(next))
  const update = (index: number, patch: Partial<AliasDraft>) => commit(groups.map((group, itemIndex) => itemIndex === index ? { ...group, ...patch } : group))
  // 新增的那条直接展开，否则点了「新增映射」看不到任何可填的地方。
  // 新增条目放最前：用户点「新增映射」后应立刻在列表顶部看到它，而不是去列表底部找。
  const add = () => { commit([{ canonical: '', aliases: '', enabled: true }, ...groups]); setExpanded(0); setFilter('') }
  const remove = (index: number) => {
    commit(groups.filter((_, itemIndex) => itemIndex !== index))
    // 删除会让后续条目索引前移，展开态跟着挪，避免展开到别人身上。
    setExpanded((current) => current === null ? null : current === index ? null : current > index ? current - 1 : current)
  }

  // 带上原始 index：过滤后仍要能改到正确的那一条。
  const visibleGroups = useMemo(() => {
    const entries = groups.map((group, index) => ({ group, index }))
    const needle = filter.trim().toLowerCase()
    if (!needle) return entries
    return entries.filter(({ group }) => group.canonical.toLowerCase().includes(needle) || group.aliases.toLowerCase().includes(needle))
  }, [groups, filter])

  // 建议要以「草稿」为准过滤：映射写入的是设置表单的本地草稿，
  // 保存前数据库并不知道，只按数据库过滤会一直重复提示已添加的组合。
  const usableSuggestions = useMemo(() => {
    if (!inventory) return []
    const claimed = new Set<string>()
    for (const group of groups) {
      claimed.add(group.canonical.trim())
      for (const member of aliasMembers(group)) claimed.add(member)
    }
    return inventory.suggestions.filter((suggestion) => suggestion.members.some((member) => !claimed.has(member)))
  }, [inventory, groups])

  // 批量套用：一次提交所有选中的建议，只写回一次，避免逐条 commit。
  // 合并规则见 modelAliasDraft.adoptSuggestions（有回归测试覆盖）。
  const adoptMany = (selections: ModelAliasSuggestion[]) => {
    commit(adoptSuggestions(groups, selections))
    setFilter('')
  }

  return <section className="model-alias-panel" aria-label="模型统一映射">
    <header>
      <div className="model-alias-header-copy">
        <div className="heading-with-hint"><strong>模型统一映射</strong><HelpTip label="模型统一映射" text="给多个上游名称设置一个稳定入口。请求统一名称时，系统会按渠道实际存在的模型名发送。统一名称按首尾空白和大小写判定是否重复，与后端一致；停用组会保留配置，但不参与路由。" /></div>
        <p>统一名称是客户端入口，上游名称保持原始大小写。结构错误会在保存前定位，已停用组仍会保留。</p>
      </div>
      <div className="model-alias-header-actions">
        <button className="icon-button icon-button--surface" type="button" onClick={() => reload()} disabled={loading} title="重新读取渠道模型清单" aria-label="刷新模型清单"><RefreshCw size={15} className={loading ? 'is-spinning' : undefined} /></button>
        <button className="secondary-button" type="button" onClick={add}><Plus size={15} />新增映射</button>
      </div>
    </header>

    {error && <div className="model-alias-inline-error" role="alert">读取渠道模型清单失败：{error}</div>}
    {validationIssues.length > 0 && <div className="model-alias-inline-error model-alias-validation-summary" role="alert">
      有 {validationIssues.length} 行统一名称需要修正：{validationIssues[0].kind === 'blank' ? '名称不能为空' : '名称不能与另一行重复'}。这些修改尚未提交。
    </div>}

    {/* 建议只在这里给一个入口：展开的清单动辄上百行，放进二级弹窗里慢慢挑。 */}
    {!!usableSuggestions.length && <div className="model-alias-suggestions">
      <header>
        <Wrench size={15} />
        <strong>检测到 {usableSuggestions.length} 组可合并的名称</strong>
        <span>来自当前启用渠道，可批量挑选后一次创建</span>
        <button className="secondary-button" type="button" onClick={() => setTransferOpen(true)}><ListPlus size={15} />批量创建</button>
      </header>
    </div>}

    {groups.length > 4 && <label className="model-alias-filter"><Search size={14} /><input value={filter} onChange={(event) => setFilter(event.target.value)} placeholder={`在 ${groups.length} 条映射中搜索统一名称或上游名称`} aria-label="搜索映射" /></label>}

    {!groups.length ? <div className="model-alias-empty">暂未配置统一模型名称。可直接套用上方建议，或新增映射后从渠道模型清单中挑选。</div> : <div className="model-alias-list">
      {visibleGroups.map(({ group, index }) => {
        const members = aliasMembers(group)
        const issue = issuesByIndex.get(index)
        const issueId = `model-alias-error-${index}`
        // 默认折叠成一行：映射条数多时全部展开会把设置页拖得很长。
        // 展开态由 index 记录，新增的那条自动展开。
        const open = expanded === index
        // key 必须只用稳定的原始 index。把 group.canonical 拼进 key 会让每敲一个字
        // 就换一个 key，React 卸载重建整行，输入框随即丢失焦点——表现为「只能粘贴，
        // 手打一个字符就中断」。行内所有输入都是受控的，index 作 key 不会串数据。
        return <article
          className={`model-alias-row${open ? ' is-open' : ''}${issue ? ' is-invalid' : ''}`}
          key={index}
          ref={(node) => {
            if (node) rowRefs.current.set(index, node)
            else rowRefs.current.delete(index)
          }}
          tabIndex={issue ? -1 : undefined}
          aria-invalid={issue ? true : undefined}
          aria-describedby={issue ? issueId : undefined}
        >
          <div className="model-alias-summary">
            <button className="model-alias-disclosure" type="button" aria-expanded={open} onClick={() => setExpanded(open ? null : index)}>
              <ChevronRight size={15} className="model-alias-caret" />
              <strong>{group.canonical || '未命名映射'}</strong>
              <span>{members.length ? `${members.length} 个上游名称` : '尚未选择上游名称'}</span>
            </button>
            <div className="model-alias-actions">
              <label className="checkbox-field"><input type="checkbox" checked={group.enabled} onChange={(event) => update(index, { enabled: event.target.checked })} />启用</label>
              <button className="icon-button icon-button--surface danger-button" type="button" onClick={() => remove(index)} aria-label={`删除 ${group.canonical || '未命名映射'}`} title="删除映射"><Trash2 size={15} /></button>
            </div>
          </div>
          {issue && <p className="model-alias-row-error" id={issueId} role="alert">{issue.message}</p>}
          {open && <div className="model-alias-fields">
            {/* 两列结构对称：各自都是 head + body，标题行等高，输入框顶边才对得齐。
                中间的箭头列说明映射方向（对外名 → 上游名），窄屏由 CSS 转成竖排。 */}
            <div className="model-alias-field">
              <div className="model-alias-field-head"><label htmlFor={`alias-canonical-${index}`}>统一名称</label></div>
              <input
                id={`alias-canonical-${index}`}
                value={group.canonical}
                onChange={(event) => update(index, { canonical: event.target.value })}
                placeholder="例如 glm-5.2"
                list="model-alias-known-names"
                autoComplete="off"
                spellCheck={false}
                aria-invalid={Boolean(issue)}
                aria-describedby={issue ? issueId : undefined}
              />
              <p className="model-alias-field-hint">客户端请求时使用的对外名称</p>
            </div>
            <div className="model-alias-arrow" aria-hidden="true"><ArrowRight size={15} /></div>
            <div className="model-alias-field">
              <div className="model-alias-field-head">
                <label>上游名称{members.length ? <em>{members.length}</em> : null}</label>
                <button className="text-button" type="button" onClick={() => setPickerFor(index)} disabled={!inventory?.candidates.length}><Search size={14} />从渠道挑选{inventory ? `（${inventory.total_models}）` : ''}</button>
              </div>
              {members.length ? <div className="model-alias-member-chips">
                {members.map((member) => <span className="model-alias-chip" key={member}>{member}<button type="button" onClick={() => update(index, withMembers(group, members.filter((item) => item !== member)))} aria-label={`移除 ${member}`} title="移除">×</button></span>)}
              </div> : <p className="model-alias-member-empty">尚未选择上游名称，可从渠道挑选或直接粘贴</p>}
              <textarea rows={2} value={group.aliases} onChange={(event) => update(index, { aliases: event.target.value })} placeholder={'也可直接粘贴，每行一个\nGLM-5.2\nz.ai/glm-5.2'} aria-label="上游名称，每行一个" spellCheck={false} />
            </div>
          </div>}
        </article>
      })}
      {!visibleGroups.length && <div className="model-alias-empty">没有匹配「{filter}」的映射</div>}
    </div>}

    <datalist id="model-alias-known-names">{(inventory?.candidates || []).map((candidate) => <option value={candidate.model} key={candidate.model} />)}</datalist>

    {pickerFor !== null && inventory && <ModelPickerModal
      candidates={inventory.candidates}
      selected={aliasMembers(groups[pickerFor] || { canonical: '', aliases: '', enabled: true })}
      close={() => setPickerFor(null)}
      apply={(members) => { const target = groups[pickerFor]; if (target) update(pickerFor, withMembers(target, members)); setPickerFor(null) }}
    />}

    {transferOpen && inventory && <AliasTransferModal
      suggestions={usableSuggestions}
      close={() => setTransferOpen(false)}
      apply={(selections) => { adoptMany(selections); setTransferOpen(false) }}
    />}
  </section>
}

function ModelPickerModal({ candidates, selected, close, apply }: { candidates: ModelAliasCandidate[]; selected: string[]; close: () => void; apply: (members: string[]) => void }) {
  const [query, setQuery] = useState('')
  const [picked, setPicked] = useState<string[]>(selected)

  // Selections survive re-filtering, so several searches can build one group.
  const toggle = (model: string) => setPicked((current) => current.includes(model) ? current.filter((item) => item !== model) : [...current, model])

  const visible = useMemo(() => {
    const needle = query.trim().toLowerCase()
    if (!needle) return candidates
    return candidates.filter((candidate) => candidate.model.toLowerCase().includes(needle) || candidate.channel_names.some((name) => name.toLowerCase().includes(needle)))
  }, [candidates, query])

  return <Modal title="从渠道模型中挑选" close={close}>
    <div className="model-picker">
      <div className="model-picker-toolbar">
        <label className="model-picker-search"><Search size={15} /><input autoFocus value={query} onChange={(event) => setQuery(event.target.value)} placeholder="搜索模型或渠道名称" aria-label="搜索模型" /></label>
        <span className="model-picker-count">已选 {picked.length} 项{query.trim() && ` · 匹配 ${visible.length}`}</span>
      </div>
      {!visible.length ? <EmptyState label="没有匹配的模型，换个关键词或先在渠道中同步模型清单" /> : <ul className="model-picker-list">
        {visible.map((candidate) => <li key={candidate.model}>
          <label className="checkbox-field">
            <input type="checkbox" checked={picked.includes(candidate.model)} onChange={() => toggle(candidate.model)} />
            <span className="model-picker-entry">
              <strong>{candidate.model}</strong>
              <small>{candidate.channel_count} 个渠道{candidate.channel_names.length ? ` · ${candidate.channel_names.join('、')}` : ''}{candidate.mapped_to ? ` · 已映射到 ${candidate.mapped_to}` : ''}</small>
            </span>
          </label>
        </li>)}
      </ul>}
      <footer className="model-picker-footer">
        <button className="text-button" type="button" onClick={() => setPicked([])} disabled={!picked.length}>清空已选</button>
        <div><button className="secondary-button" type="button" onClick={close}>取消</button><button className="primary-button" type="button" onClick={() => apply(picked)}>确定（{picked.length}）</button></div>
      </footer>
    </div>
  </Modal>
}

function AppearancePanel({ customization, change, reset, clearNotice }: {
  customization: ThemeCustomization
  change: (patch: Partial<ThemeCustomization>, label: string, successMessage?: string) => void
  reset: () => void
  clearNotice: () => void
}) {
  // 两个自由文本框用草稿 + 失焦提交：`change` 每次都会写 localStorage 并弹一条
  // 「已应用…」提示，逐键调用会刷屏；而且自定义 CSS 逐键生效会边打字边闪。
  const [backgroundDraft, setBackgroundDraft] = useState(customization.backgroundImage)
  const [backgroundError, setBackgroundError] = useState('')
  const [cssDraft, setCssDraft] = useState(customization.customCss)
  // 「恢复默认」等外部改动要把草稿一起拉回来，否则输入框会停在旧文本上。
  useEffect(() => {
    setBackgroundDraft(customization.backgroundImage)
    const validation = validateWallpaperInput(customization.backgroundImage)
    setBackgroundError(validation.ok ? '' : `当前壁纸未生效：${validation.error}`)
  }, [customization.backgroundImage])
  useEffect(() => { setCssDraft(customization.customCss) }, [customization.customCss])
  const applyBackground = () => {
    const validation = validateWallpaperInput(backgroundDraft)
    if (!validation.ok) {
      clearNotice()
      setBackgroundError(validation.error)
      return
    }
    setBackgroundError('')
    if (validation.value === customization.backgroundImage) return
    if (validation.action === 'clear') {
      change({ backgroundImage: '' }, '背景壁纸', '背景壁纸已清除')
      return
    }
    change({ backgroundImage: validation.value }, '背景壁纸', '背景壁纸已应用')
  }
  const modes: Array<[ThemePreference, string, typeof Sun]> = [
    ['system', '跟随系统', Monitor],
    ['light', '亮色', Sun],
    ['dark', '暗色', Moon],
  ]
  const presets: Array<[ThemePreset, string, string[]]> = [
    ['jade', '松石绿', ['#10865d', '#3271c8', '#bd7914']],
    ['ocean', '海湾蓝', ['#14758f', '#436fbd', '#c07a20']],
    ['coral', '珊瑚红', ['#b9533f', '#2d7b78', '#bc741b']],
    ['anthropic', 'Anthropic', ['#a84c32', '#657a80', '#b0782c']],
    ['violet', '紫罗兰', ['#6d4bc4', '#3a72c0', '#b4761f']],
    ['slate', '石墨灰', ['#4a6272', '#3f6f9c', '#a8762a']],
    ['forest', '松林绿', ['#2f6b45', '#3d6f8f', '#97701f']],
    ['plum', '梅子紫', ['#9a3f6b', '#4a6a9e', '#b0761f']],
    ['sand', '暖砂', ['#896036', '#487b80', '#9c711e']],
    ['ice', '冰川', ['#286d9e', '#5272ae', '#976d26']],
    ['rose', '蔷薇', ['#a74363', '#526e8e', '#96692c']],
    ['ink', '水墨', ['#41464d', '#526e85', '#916a31']],
  ]
  const radii: Array<[ThemeRadius, string]> = [
    ['compact', '利落'],
    ['balanced', '均衡'],
    ['soft', '柔和'],
  ]
  const sidebarWidths: Array<[ThemeSidebarWidth, string]> = [
    ['narrow', '紧凑'],
    ['default', '标准'],
    ['wide', '宽松'],
  ]
  const contentWidths: Array<[ThemeContentWidth, string]> = [
    ['narrow', '收窄'],
    ['default', '标准'],
    ['full', '铺满'],
  ]
  const motions: Array<[ThemeMotion, string]> = [
    ['full', '完整动效'],
    ['reduced', '减少动效'],
  ]
  const backgroundFits: Array<[ThemeBackgroundFit, string]> = [
    ['cover', '铺满裁切'],
    ['contain', '完整显示'],
    ['tile', '平铺重复'],
  ]
  return <div className="appearance-panel">
    <div className="appearance-intro"><div><strong>外观偏好<HelpTip label="外观偏好" text="主题、字体、圆角等偏好只保存在当前浏览器，不会同步到服务器。" /></strong></div><button className="secondary-button" type="button" onClick={reset}><RotateCcw size={15} />恢复默认</button></div>

    <div className="appearance-workbench">
      <div className="appearance-controls">
        <section className="appearance-control-group">
          <header><span><PanelsTopLeft size={17} /></span><strong>明暗模式</strong></header>
          <div className="appearance-segmented">{modes.map(([value, label, Icon]) => <button className={customization.preference === value ? 'is-selected' : ''} type="button" aria-pressed={customization.preference === value} onClick={() => change({ preference: value }, label)} key={value}><Icon size={16} />{label}</button>)}</div>
        </section>

        <section className="appearance-control-group">
          <header><span><Palette size={17} /></span><strong>主题配色</strong></header>
          <div className="appearance-option-list">{presets.map(([value, label, colors]) => <button className={customization.preset === value ? 'is-selected' : ''} type="button" aria-pressed={customization.preset === value} onClick={() => change({ preset: value }, label)} key={value}><span className="theme-swatches">{colors.map((color) => <i style={{ background: color }} key={color} />)}</span><strong>{label}</strong>{customization.preset === value && <Check size={16} />}</button>)}</div>
        </section>

        <section className="appearance-control-group">
          <header><span><Type size={17} /></span><strong>字体风格</strong><HelpTip label="本地字体" text="使用设备上已安装的字体，无需下载。字体缺失时会使用本地回退字体；下方可直接查看中英文和数字的效果。" /></header>
          <div className="appearance-font-picker">
            <select className="theme-font-select" value={customization.font} onChange={(event) => {
              const next = event.target.value as ThemeFont
              change({ font: next }, themeFontOptions.find((item) => item.value === next)?.label || next)
            }} aria-label="界面字体">
              {themeFontOptions.map((option) => <option value={option.value} key={option.value}>{option.label}</option>)}
            </select>
            <p className={`theme-font-preview theme-font-preview--${customization.font}`}>枢衡 PivotFlow · 渠道 12 个 · $0.0834 · 99.6%</p>
          </div>
        </section>

        <section className="appearance-control-group">
          <header><span><PanelsTopLeft size={17} /></span><strong>边角风格</strong></header>
          <div className="appearance-radius-list">{radii.map(([value, label]) => <button className={customization.radius === value ? 'is-selected' : ''} type="button" aria-pressed={customization.radius === value} onClick={() => change({ radius: value }, label)} key={value}><i className={`radius-shape radius-shape--${value}`} /><strong>{label}</strong>{customization.radius === value && <Check size={16} />}</button>)}</div>
        </section>

        <section className="appearance-control-group">
          <header><span><Maximize2 size={17} /></span><strong>布局宽度</strong><HelpTip label="布局宽度" text="侧栏宽度只在桌面宽度生效：880px 以下侧栏会变成覆盖层，那里不适用。内容区宽度在桌面宽度下分为三档：「收窄」上限 1280px 并保留更宽边距，「标准」上限 1680px 并保留适度边距，「铺满」不设上限。" /></header>
          <p className="appearance-hint">侧栏宽度</p>
          <div className="appearance-segmented">{sidebarWidths.map(([value, label]) => <button className={customization.sidebarWidth === value ? 'is-selected' : ''} type="button" aria-pressed={customization.sidebarWidth === value} onClick={() => change({ sidebarWidth: value }, label)} key={value}>{label}</button>)}</div>
          <p className="appearance-hint">内容区最大宽度</p>
          <div className="appearance-segmented">{contentWidths.map(([value, label]) => <button className={customization.contentWidth === value ? 'is-selected' : ''} type="button" aria-pressed={customization.contentWidth === value} onClick={() => change({ contentWidth: value }, label)} key={value}>{label}</button>)}</div>
        </section>

        <section className="appearance-control-group">
          <header><span><Gauge size={17} /></span><strong>动效</strong><HelpTip label="动效" text="「减少动效」关掉过渡与入场动画。系统的「减少动态效果」偏好独立生效，两者互不覆盖。" /></header>
          <div className="appearance-segmented appearance-segmented--pair">{motions.map(([value, label]) => <button className={customization.motion === value ? 'is-selected' : ''} type="button" aria-pressed={customization.motion === value} onClick={() => change({ motion: value }, label)} key={value}>{label}</button>)}</div>
        </section>

        <section className="appearance-control-group">
          <header><span><ImageIcon size={17} /></span><strong>背景壁纸</strong><HelpTip label="背景壁纸" text="只接受 http/https 地址，图片由浏览器直接向该地址请求（图床因此能看出你在用这个控制台）。「压暗」是用当前主题底色叠在壁纸上，调高可保住前景文字的可读性。" /></header>
          <label className="appearance-field">
            <span>图片地址（留空 = 不用壁纸）</span>
            <input
              type="url"
              inputMode="url"
              spellCheck={false}
              placeholder="https://example.com/wallpaper.jpg"
              value={backgroundDraft}
              onChange={(event) => {
                setBackgroundDraft(event.target.value)
                clearNotice()
                if (backgroundError) setBackgroundError('')
              }}
              onBlur={applyBackground}
              aria-label="背景壁纸图片地址"
              aria-invalid={Boolean(backgroundError)}
              aria-describedby={backgroundError ? 'appearance-wallpaper-error' : undefined}
            />
          </label>
          {backgroundError && <p className="settings-field-error" id="appearance-wallpaper-error" role="alert">{backgroundError} 未应用。</p>}
          <div className="appearance-segmented">{backgroundFits.map(([value, label]) => <button className={customization.backgroundFit === value ? 'is-selected' : ''} type="button" aria-pressed={customization.backgroundFit === value} onClick={() => change({ backgroundFit: value }, label)} key={value}>{label}</button>)}</div>
          <label className="appearance-field appearance-field--range">
            <span>压暗 {customization.backgroundDim}%</span>
            <input type="range" min={backgroundDimRange.min} max={backgroundDimRange.max} step={5} value={customization.backgroundDim} onChange={(event) => change({ backgroundDim: Number(event.target.value) }, '背景压暗')} aria-label="背景压暗程度" />
          </label>
          <div className="appearance-inline-row">
            <label className="checkbox-field"><input type="checkbox" checked={customization.backgroundRandom} onChange={(event) => change({ backgroundRandom: event.target.checked }, '随机壁纸')} /><span>每次打开换一张</span></label>
            <HelpTip label="每次打开换一张" text="只做一件事：在图片地址后面追加一个随机参数，绕过浏览器对同一 URL 的缓存。很多随机图源（如 t.alcy.cc/fj）本身每次请求就返回新图、并且带 no-cache，这时勾不勾都一样 —— 勾了反而会让浏览器每次重新下载。固定图片的图床不要勾。" />
            {customization.backgroundRandom && <button className="secondary-button" type="button" onClick={() => { rerollWallpaper(); change({ backgroundRandom: true }, '换一张壁纸') }}><Shuffle size={15} />换一张</button>}
          </div>
        </section>

        <section className="appearance-control-group">
          <header><span><Layers size={17} /></span><strong>面板通透（毛玻璃）</strong><HelpTip label="面板通透（毛玻璃）" text="把侧栏、面板、卡片、表头的底色改成半透明，让壁纸透过来，配合模糊就是毛玻璃。100% 是实心（默认，观感与改动前一致）。模糊只有在不透明度低于 100% 时才看得出来 —— 面板完全不透明时，背后根本看不见，模糊自然也没得可模糊。弹层（弹窗 / 全局搜索 / 下拉菜单 / 帮助气泡）始终保持不透明，否则底下的正文会透上来影响阅读。" /></header>
          <label className="appearance-field appearance-field--range">
            <span>面板不透明度 {customization.surfaceOpacity}%</span>
            <input type="range" min={surfaceOpacityRange.min} max={surfaceOpacityRange.max} step={1} value={customization.surfaceOpacity} onChange={(event) => change({ surfaceOpacity: Number(event.target.value) }, '面板通透')} aria-label="面板不透明度" />
          </label>
          <label className="appearance-field appearance-field--range">
            <span>模糊 {customization.surfaceBlur}px</span>
            <input type="range" min={surfaceBlurRange.min} max={surfaceBlurRange.max} step={1} value={customization.surfaceBlur} onChange={(event) => change({ surfaceBlur: Number(event.target.value) }, '毛玻璃模糊')} aria-label="毛玻璃模糊半径" />
          </label>
          <div className="appearance-segmented appearance-segmented--pair">
            <button className={customization.surfaceOpacity === glassPresetValues.surfaceOpacity ? 'is-selected' : ''} type="button" onClick={() => change({ ...glassPresetValues }, '毛玻璃预设')}>一键毛玻璃</button>
            <button className={customization.surfaceOpacity === 100 ? 'is-selected' : ''} type="button" onClick={() => change({ surfaceOpacity: 100, surfaceBlur: 14 }, '恢复实心面板')}>恢复实心</button>
          </div>
        </section>

        <section className="appearance-control-group">
          <header><span><Code size={17} /></span><strong>自定义 CSS</strong><HelpTip label="自定义 CSS" text="只作用于当前浏览器，不会同步到服务器；输入框失焦后生效。可以改 :root 上的任何 CSS 变量，例如把 --radius-panel 改成 2px。" /></header>
          <label className="checkbox-field"><input type="checkbox" checked={customization.customCssEnabled} onChange={(event) => change({ customCssEnabled: event.target.checked }, '自定义 CSS')} /><span>启用自定义 CSS</span></label>
          <textarea className="appearance-css-editor" rows={8} spellCheck={false} value={cssDraft} onChange={(event) => setCssDraft(event.target.value)} onBlur={() => { if (cssDraft !== customization.customCss) change({ customCss: cssDraft }, '自定义 CSS') }} placeholder={'.app-shell { --radius-panel: 2px; }'} aria-label="自定义 CSS" />
          {/* 这一条**故意留在外面**不塞进 HelpTip：它是界面被自己写坏之后的唯一退路，
              而那时候你正需要看到它 —— 收进悬浮气泡等于在需要它的时候把它藏起来。 */}
          <p className="appearance-hint">写坏了导致界面点不动：在控制台地址后面加上 <code>?plain=1</code> 再回车，就会跳过这段 CSS。</p>
        </section>
      </div>

      <div className="appearance-preview" aria-label="主题预览">
        <aside><span className="appearance-preview-mark">P</span><i /><i /><i /><i /></aside>
        <main>
          <header><div><small>系统概览</small><strong>运行状态</strong></div><span><Sun size={15} /></span></header>
          <div className="appearance-preview-metrics"><article><small>站点余额</small><strong>$ 286.40</strong><em>+ 12.8</em></article><article><small>今日请求</small><strong>1,284</strong><em>99.6%</em></article></div>
          <div className="appearance-preview-chart"><span /><span /><span /><span /><span /><span /><span /><span /></div>
          <footer><span>智能路由</span><strong>状态正常</strong></footer>
        </main>
      </div>
    </div>
  </div>
}

function releaseClassLabel(releaseClass: VersionReleaseClass | undefined): string {
  if (!releaseClass) return '未分类'
  if (releaseClass.stable && releaseClass.kind === 'stable') return '稳定版'
  if (releaseClass.kind === 'pre_release') return '预发布版'
  return '未分类'
}

function artifactLabel(artifact: VersionArtifactIdentity | undefined): string {
  if (!artifact || !artifact.sha256) return '未获取制品身份'
  if (!artifact.verified) return `校验未确认 · ${artifact.source_name || '来源未知'}`
  return `校验方式 checksum · ${artifact.source_name || '来源未知'}`
}

function readinessLabel(readiness: UpgradeReadinessView | undefined): string {
  if (!readiness) return '需核对'
  return readiness.ready ? '可评估升级' : '升级前检查未通过'
}

function readinessCheckLabel(key: string, value: string): string {
  const checks: Record<string, string> = {
    release_class: '发布类别', artifact_identity: '制品身份', signature_identity: '签名身份',
    schema_compatibility: '数据库兼容性', backup_generation: '备份代际', post_backup_changes: '备份后变更',
    credential_rotation: '凭证轮换', automatic_application: '自动应用',
  }
  const statuses: Record<string, string> = {
    accepted: '已接受', unverified: '未验证', unknown: '未知', disabled: '已禁用', blocked: '已阻断',
  }
  return `${Object.hasOwn(checks, key) ? checks[key] : `未知检查（${key}）`}：${Object.hasOwn(statuses, value) ? statuses[value] : `未知状态（${value}）`}`
}

function UpdatePanel({ info, checking, check }: { info: VersionInfo | null; checking: boolean; check: () => void }) {
  const officialReleaseURL = info?.latest_version ? `https://github.com/yzgolden86/PivotFlow/releases/tag/${encodeURIComponent(info.latest_version)}` : info?.release_url
  const readiness = info?.upgrade_readiness
  const lastSuccessfulCheck = info?.last_check ? Date.parse(info.last_check) : NaN
  return <div className="upstream-update-panel">
    <div className="upstream-update-head"><div className="heading-with-hint"><strong>PivotFlow 上游版本</strong><HelpTip label="上游版本检查" text="稳定版 / 预览版 / 未分类会明确区分；检查更新不会自动下载、替换或重启当前程序。" /></div><button className="secondary-button" type="button" onClick={check} disabled={checking}><RefreshCw className={checking ? 'spin' : ''} size={16} />{checking ? '检查中' : '立即检查'}</button></div>
    <div className="upstream-update-grid"><div><small>当前运行</small><strong>{info?.version || '当前构建'}</strong></div><div><small>最新已知</small><strong>{info?.latest_version || '尚未检查'}</strong></div><div><small>状态</small><strong className={!info?.error && !info?.last_error && info?.has_update ? 'has-update' : ''}>{info?.error || info?.last_error ? '检查失败' : info?.has_update ? '发现新版本' : '已是最新或尚未检查'}</strong></div></div>
    <div className="upstream-update-readiness">
      <div><small>版本类别</small><strong>{releaseClassLabel(info?.release_class)}</strong></div>
      <div><small>制品身份</small><strong>{artifactLabel(info?.artifact)}</strong></div>
      <div><small>校验状态</small><strong>签名未验证{info?.artifact?.signer_identity ? ` · ${info.artifact.signer_identity}` : ''}</strong></div>
      <div><small>升级前检查</small><strong>{readinessLabel(readiness)}</strong></div>
      <p>稳定版 / 预览版 / 未分类按发布标签区分；检查更新不会自动下载、替换或重启当前程序。校验方式仅代表 checksum，不代表签名身份已验证。</p>
      {readiness && <ul>{readiness.reasons.map((reason) => <li key={reason}>{reason}</li>)}</ul>}
      {readiness && <div className="upstream-update-checks">{Object.entries(readiness.checks).map(([key, value]) => <span key={key}>{readinessCheckLabel(key, value)}</span>)}</div>}
    </div>
    {readiness && !readiness.ready && <div className="upstream-update-error" aria-label="升级阻断原因">升级前检查未通过；错误制品、数据库不兼容或备份代际不清时不得覆盖旧备份。</div>}
    {(info?.last_error || info?.error) && <div className="upstream-update-error">{info.last_error || info.error}</div>}
    <footer>{Number.isFinite(lastSuccessfulCheck) && lastSuccessfulCheck > 0 && <span>最近成功检查 {new Date(lastSuccessfulCheck).toLocaleString('zh-CN')}</span>}{officialReleaseURL && <a href={officialReleaseURL} target="_blank" rel="noreferrer">查看发布说明<ExternalLink size={14} /></a>}</footer>
  </div>
}

function SettingInput({ setting, value, change, error, byteDraft, changeByteDraft }: {
  setting: SystemSetting
  value: string
  change: (value: string) => void
  error: string
  byteDraft?: string
  changeByteDraft: (draft: string) => void
}) {
  if (setting.value_type === 'bool') return <button className={`setting-switch${normalizeBool(value) === 'true' ? ' is-on' : ''}`} type="button" role="switch" aria-label={settingLabel(setting)} aria-checked={normalizeBool(value) === 'true'} onClick={() => change(normalizeBool(value) === 'true' ? 'false' : 'true')} disabled={!setting.editable}><span>{normalizeBool(value) === 'true' ? '已启用' : '已停用'}</span><i /></button>
  if (isByteSettingKey(setting.key)) return <ByteCapacityInput setting={setting} draft={byteDraft ?? formatByteSettingValue(setting.key, value)} changeDraft={changeByteDraft} error={error} />
  if (setting.key === 'site_daily_checkin_time' || setting.key === 'site_daily_announcement_time' || setting.key === 'site_daily_balance_time') return <input type="time" step="60" aria-label={settingLabel(setting)} value={value} onChange={(event) => change(event.target.value)} disabled={!setting.editable} />
  const options = settingOptions(setting.key)
  const tips = optionTips[setting.key]
  // 有逐项说明时用分段按钮：原生 <option> 的 title 在各浏览器表现不一致，
  // 而策略之间的取舍必须讲清楚，光看名字看不出来。
  if (options && tips) return <div className="setting-choice" role="radiogroup" aria-label={settingLabel(setting)}>
    {options.map(([optionValue, label]) => <button
      className={`setting-choice-option${value === optionValue ? ' is-selected' : ''}`}
      type="button"
      role="radio"
      aria-checked={value === optionValue}
      disabled={!setting.editable}
      onClick={() => change(optionValue)}
      key={optionValue}
    >
      <span className="setting-choice-label">{label}{value === optionValue && <Check size={14} />}</span>
      {tips[optionValue] && <span className="setting-choice-tip" role="tooltip">{tips[optionValue]}</span>}
    </button>)}
  </div>
  if (options) {
    const invalidInterval = setting.key === 'site_balance_sample_interval_minutes' && !options.some(([optionValue]) => value === optionValue)
    return <select value={value} aria-label={settingLabel(setting)} aria-invalid={invalidInterval || undefined} onChange={(event) => change(event.target.value)} disabled={!setting.editable}>{invalidInterval && <option value={value} disabled>间隔无效，请重新选择</option>}{options.map(([optionValue, label]) => <option value={optionValue} key={optionValue}>{label}</option>)}</select>
  }
  if (setting.value_type === 'json') return <textarea rows={4} value={value} aria-label={settingLabel(setting)} onChange={(event) => change(event.target.value)} disabled={!setting.editable} spellCheck={false} />
  const type = ['int', 'float', 'duration'].includes(setting.value_type) ? 'number' : 'text'
  const bounds = settingBounds(setting.key)
  return <input type={type} min={bounds.min} max={bounds.max} aria-label={settingLabel(setting)} step={setting.value_type === 'float' ? '0.1' : '1'} value={value} onChange={(event) => change(event.target.value)} disabled={!setting.editable} />
}

function ByteCapacityInput({ setting, draft, changeDraft, error }: {
  setting: SystemSetting
  draft: string
  changeDraft: (draft: string) => void
  error: string
}) {
  const key = setting.key as ByteSettingKey
  const errorId = `setting-error-${setting.key}`

  return <div className="byte-capacity-control">
    <input
      type="text"
      inputMode="decimal"
      value={draft}
      onChange={(event) => changeDraft(event.target.value)}
      disabled={!setting.editable}
      aria-label={`${settingLabel(setting)}（${byteSettingUnit(key)}）`}
      aria-invalid={Boolean(error)}
      aria-describedby={error ? errorId : undefined}
      autoComplete="off"
      spellCheck={false}
    />
    {error && <p className="settings-field-error" id={errorId} role="alert">{error}</p>}
  </div>
}

function normalizeBool(value: string): string { return value === 'true' || value === '1' ? 'true' : 'false' }

const labels: Record<string, string> = {
  request_cache_enabled: '启用请求缓存', request_cache_ttl_seconds: '缓存有效期', request_cache_max_entries: '最大缓存条目',
  request_cache_max_bytes: '缓存正文总容量', request_cache_max_entry_bytes: '单条响应容量',
  max_key_retries: '单渠道密钥重试次数', cooldown_fallback_enabled: '全渠道冷却时继续尝试',
  route_strategy: '渠道选择策略',
  upstream_first_byte_timeout: '全局首字超时', upstream_connection_reuse_limit_seconds: '上游连接复用时限', stream_timeout: '流式请求总时限', non_stream_timeout: '非流式请求总时限',
  anthropic_first_byte_timeout: 'Anthropic 首字超时', anthropic_non_stream_timeout: 'Anthropic 非流式超时', codex_first_byte_timeout: 'Codex 首字超时', codex_non_stream_timeout: 'Codex 非流式超时', openai_first_byte_timeout: 'OpenAI 首字超时', openai_non_stream_timeout: 'OpenAI 非流式超时', gemini_first_byte_timeout: 'Gemini 首字超时', gemini_non_stream_timeout: 'Gemini 非流式超时',
  cooldown_auth_seconds: '认证错误冷却', cooldown_server_seconds: '上游服务错误冷却', cooldown_timeout_seconds: '请求超时冷却', cooldown_rate_limit_seconds: '限流错误冷却', cooldown_max_seconds: '冷却时间上限', cooldown_min_seconds: '冷却时间下限', global_cooldown_detection_rules: '全局冷却识别规则',
  max_concurrency: '最大并发请求数', max_body_bytes: '普通请求体上限', max_image_body_bytes: '图片请求体上限',
  channel_test_content: '健康检测提示词', channel_check_interval_hours: '自动健康检测间隔', enable_health_score: '按渠道健康度动态排序', success_rate_penalty_weight: '失败率惩罚权重', health_score_window_minutes: '健康度统计窗口', health_score_update_interval: '健康度刷新间隔', health_min_confident_sample: '健康度可信样本量', enable_ttfb_score: '加入首字延迟评分', ttfb_penalty_weight: '首字延迟惩罚权重', ttfb_max_slow_ratio: '首字慢速比上限', ttfb_min_confident_sample: '首字评分可信样本量',
  site_daily_checkin_time: '每日自动签到时间',
  site_daily_announcement_time: '每日自动刷新公告时间',
  log_retention_days: '请求日志保留时间', debug_log_enabled: '记录上游原始报文', debug_log_retention_minutes: '原始报文保留时间', auto_refresh_interval_seconds: '日志页面自动刷新间隔',
  responses_ws_max_sessions: '最大执行会话数', responses_ws_session_ttl_minutes: '空闲会话保留时间', responses_ws_max_transcript_bytes: '会话内容总容量', responses_ws_max_connections: '最大长连接数', responses_ws_max_connections_per_token: '单密钥最大长连接数',
  model_catalog_sync_interval_hours: '模型价格目录同步间隔', auto_update_interval_hours: '上游检查间隔', auto_update_channel: '上游检查通道', antigravity_sensitive_words: 'Antigravity 敏感词兼容',
}

const helps: Record<string, string> = {
  upstream_first_byte_timeout: '等待流式响应的首个有效内容，单位为秒；设为 0 关闭全局首字超时。协议专属的首字超时设为 0 时继承此值。',
  stream_timeout: '流式请求从开始到结束的总时限，单位为秒；设为 0 关闭此总时限。',
  non_stream_timeout: '非流式请求的总时限，单位为秒；设为 0 关闭全局非流式超时。协议专属的非流式超时设为 0 时继承此值。',
  upstream_connection_reuse_limit_seconds: '上游连接的最长复用时间，单位为秒；设为 0 不限制。达到时限后不接收新请求，在途请求完成后再关闭连接。',
  request_cache_enabled: '默认关闭。启用后，客户端仍需发送 X-PivotFlow-Cache: use 才会查找缓存；refresh 强制刷新，bypass 不读不写。保存后按现有流程重启生效。',
  request_cache_ttl_seconds: '条目从写入后保留的秒数，允许 5–3600 秒。过期条目会从统计中单列，直到被查找或容量淘汰。',
  request_cache_max_entries: '当前进程最多保留的条目数，允许 1–4096 条；统计中的 entries 包含尚未清理的过期驻留项。',
  request_cache_max_bytes: '已存响应正文与同时在途的捕获正文各自受此容量限制，允许 1–128 MiB；按 payload 计数，不代表 Go 堆内存或普通代理缓冲区上限。保存后重启生效。',
  request_cache_max_entry_bytes: '单条响应正文上限，允许 4 KiB–1 MiB，且始终不得超过正文总容量。超过上限的响应不存储。',
  max_key_retries: '一次请求在同一渠道内最多尝试多少把上游密钥。', cooldown_fallback_enabled: '所有渠道都在冷却时，仍选择当前最优渠道进行最后一次尝试。',
  route_strategy: '同一模型有多个可用渠道时如何挑选。两种策略都先比优先级，只在优先级相同的渠道之间才有差别。鼠标移到选项上看详细取舍。',
  channel_test_content: '自动巡检渠道时发送的最小测试内容。', channel_check_interval_hours: '设为 0 可关闭定时巡检，小数支持分钟级间隔。', enable_health_score: '根据近期成功率动态调整同优先级渠道的顺序。', enable_ttfb_score: '在健康度排序中考虑首字响应速度。',
  site_daily_checkin_time: '到达该时间后，为当天尚未执行过的账号触发签到；分别按账号或站点时区计算。',
  site_daily_announcement_time: '到达该时间后，每个站点每天刷新一次公告；按站点时区计算。',
  debug_log_enabled: '会记录上游请求与响应原文，仅建议排障时短暂开启。', auto_refresh_interval_seconds: '日志页面按此间隔刷新历史请求和进行中请求；默认 5 秒，设为 0 关闭，隐藏浏览器标签页时会暂停。', model_catalog_sync_interval_hours: '从 models.dev 更新价格信息，不影响站点模型列表。', auto_update_interval_hours: '仅非容器部署生效，设为 0 关闭后台检查；融合版不会自动替换程序。',
  antigravity_sensitive_words: '使用零宽字符处理特定 systemInstruction 关键词。', global_cooldown_detection_rules: '没有渠道专属规则时使用的状态码与错误文本识别规则。',
}

function settingLabel(setting: SystemSetting): string { return balanceSamplingSetting(setting.key)?.label || labels[setting.key] || setting.description?.replace(/\([^)]*\)/g, '').trim() || setting.key }
function settingHelp(setting: SystemSetting): string { return balanceSamplingSetting(setting.key)?.help || helps[setting.key] || humanizeDescription(setting.description) }
function humanizeDescription(description: string): string {
  const cleaned = (description || '').replace(/\([^)]*\)/g, '').replace(/（[^）]*）/g, '').trim()
  return cleaned && cleaned !== description ? cleaned : description || '调整此项运行参数。'
}

function settingOptions(key: string): Array<[string, string]> | null {
  const balanceOptions = balanceSamplingSetting(key)?.options
  if (balanceOptions) return balanceOptions
  if (key === 'auto_update_channel') return [['stable', '稳定版'], ['preview', '稳定版与预览版']]
  if (key === 'route_strategy') return [['balanced', '均衡轮询'], ['sticky', '粘性轮询']]
  return null
}

// 逐个选项的悬浮说明。两种策略的取舍差别较大，只靠名字看不出来。
const optionTips: Record<string, Record<string, string>> = {
  route_strategy: {
    balanced: '先比优先级，只在优先级相同的渠道之间按权重（有效 Key 数）平滑轮询。每个请求换一个渠道，负载摊得最匀，单个渠道抖动的影响最小；代价是不复用上游的会话亲和性。',
    sticky: '先比优先级，然后按「访问令牌 + 模型」固定使用上次成功的渠道，直到它失败才切到下一个。命中缓存和会话连续性更好；代价是流量会集中在少数渠道，不能保证所有可用渠道都被轮流使用。想让渠道尽量均匀轮转请选择均衡轮询。',
  },
}

function settingUnit(key: string): string {
  if (key === 'site_balance_sample_interval_minutes') return '' // The choice labels already include the cadence unit.
  if (key === 'request_cache_ttl_seconds') return '秒'
  if (key === 'request_cache_max_entries') return '条'
  if (isByteSettingKey(key)) return byteSettingUnit(key)
  if (key === 'max_body_bytes' || key === 'max_image_body_bytes' || key === 'responses_ws_max_transcript_bytes') return '字节'
  if (/interval_hours/.test(key)) return '小时'
  if (/minutes/.test(key)) return '分钟'
  if (/seconds|timeout|update_interval$/.test(key)) return '秒'
  if (/concurrency|connections|sessions|sample|retries/.test(key)) return '个'
  if (key === 'log_retention_days') return '天'
  return ''
}

function settingBounds(key: string): { min?: number; max?: number } {
  if (key === 'request_cache_ttl_seconds') return { min: 5, max: 3_600 }
  if (key === 'request_cache_max_entries') return { min: 1, max: 4_096 }
  if (key === 'request_cache_max_bytes') return { min: 1_048_576, max: 134_217_728 }
  if (key === 'request_cache_max_entry_bytes') return { min: 4_096, max: 1_048_576 }
  return {}
}

function formatDefault(setting: SystemSetting): string {
  if (setting.value_type === 'bool') return normalizeBool(setting.default_value) === 'true' ? '启用' : '停用'
  const option = settingOptions(setting.key)?.find(([value]) => value === setting.default_value)
  if (isByteSettingKey(setting.key)) {
    return `${formatByteSettingValue(setting.key, setting.default_value)} ${byteSettingUnit(setting.key)}`
  }
  const unit = settingUnit(setting.key)
  return option?.[1] || `${setting.default_value || '空'}${unit ? ` ${unit}` : ''}`
}

// 批量创建映射的二级界面：左边是自动检测到的可合并组，点「添加」进右边，
// 确定后一次性写入。解决了上百组建议在设置页里平铺无法使用的问题。
function AliasTransferModal({ suggestions, close, apply }: {
  suggestions: ModelAliasSuggestion[]
  close: () => void
  apply: (selections: ModelAliasSuggestion[]) => void
}) {
  const [query, setQuery] = useState('')
  const [pending, setPending] = useState<ModelAliasSuggestion[]>([])

  // 按对象身份而不是统一名过滤：若两条建议共用统一名，按名字过滤会让另一条
  // 从左栏消失，用户连单独选它都做不到。
  const pendingItems = useMemo(() => new Set(pending), [pending])
  const available = useMemo(() => {
    const needle = query.trim().toLowerCase()
    return suggestions.filter((item) => !pendingItems.has(item) &&
      (!needle || item.canonical.toLowerCase().includes(needle) || item.members.some((member) => member.toLowerCase().includes(needle))))
  }, [suggestions, pendingItems, query])

  const add = (item: ModelAliasSuggestion) => setPending((current) => [...current, item])
  const addAll = () => setPending((current) => [...current, ...available])
  const remove = (item: ModelAliasSuggestion) => setPending((current) => current.filter((entry) => entry !== item))

  return <Modal title="批量创建统一映射" close={close} wide>
    <div className="alias-transfer">
      <p className="alias-transfer-hint">左边是当前启用渠道中检测到的可合并名称组合。选中要采用的组合，确定后一起写入映射列表。</p>
      <div className="alias-transfer-panes">
        <section className="alias-transfer-pane">
          <header>
            <strong>候选组合 <em>{available.length}</em></strong>
            <button className="text-button" type="button" onClick={addAll} disabled={!available.length}><ListPlus size={14} />全部添加</button>
          </header>
          <label className="alias-transfer-search"><Search size={14} /><input value={query} onChange={(event) => setQuery(event.target.value)} placeholder="搜索模型名" aria-label="搜索候选组合" /></label>
          <ul>
            {available.map((item, index) => <li key={`${item.canonical}-${index}`}>
              <div className="alias-transfer-item">
                <strong>{item.canonical}{item.extends_canonical && <em className="model-alias-suggestion-tag">补进已有映射</em>}</strong>
                <div>{item.members.map((member) => <code key={member}>{member}</code>)}</div>
              </div>
              <button className="icon-button icon-button--surface" type="button" onClick={() => add(item)} aria-label={`添加 ${item.canonical}`} title="添加到右侧"><Plus size={15} /></button>
            </li>)}
            {!available.length && <li className="alias-transfer-empty">{suggestions.length ? '没有匹配的候选组合' : '暂无可合并的候选'}</li>}
          </ul>
        </section>
        <section className="alias-transfer-pane">
          <header><strong>待创建 <em>{pending.length}</em></strong>{!!pending.length && <button className="text-button" type="button" onClick={() => setPending([])}>清空</button>}</header>
          {/* 左栏此处是搜索框；右栏用等高占位，让两栏的列表从同一水平线开始 */}
          <div className="alias-transfer-spacer" aria-hidden="true" />
          <ul>
            {pending.map((item, index) => <li key={`${item.canonical}-${index}`}>
              <div className="alias-transfer-item">
                <strong>{item.canonical}</strong>
                <div>{item.members.map((member) => <code key={member}>{member}</code>)}</div>
              </div>
              <button className="icon-button icon-button--surface" type="button" onClick={() => remove(item)} aria-label={`移除 ${item.canonical}`} title="移除"><X size={15} /></button>
            </li>)}
            {!pending.length && <li className="alias-transfer-empty">还没有选择任何组合</li>}
          </ul>
        </section>
      </div>
      <footer className="alias-transfer-footer">
        <span>确定后将创建 {pending.length} 组映射{pending.some((item) => item.extends_canonical) ? '，其中含补进已有映射的组合' : ''}</span>
        <div>
          <button className="secondary-button" type="button" onClick={close}>取消</button>
          <button className="primary-button" type="button" disabled={!pending.length} onClick={() => apply(pending)}>确定（{pending.length}）</button>
        </div>
      </footer>
    </div>
  </Modal>
}
