import { lazy, Suspense, useEffect, useMemo, useRef, useState } from 'react'
import type { LucideIcon } from 'lucide-react'
import {
  Activity,
  ArrowRight,
  BarChart3,
  Bell,
  CalendarCheck2,
  FlaskConical,
  Gauge,
  GitFork,
  Globe2,
  KeyRound,
  LogOut,
  Menu,
  Monitor,
  Moon,
  PanelLeftClose,
  PlugZap,
  Route as RouteIcon,
  ScrollText,
  Settings,
  Sun,
  Users,
  X,
} from 'lucide-react'
import { Navigate, Route, Routes, useLocation } from 'react-router-dom'
import { getCheckinAttemptsBatch, getSiteInventory } from './api'
import AnchoredPopover from './components/AnchoredPopover'
import GlobalSearch from './components/GlobalSearch'
import PageErrorBoundary from './components/PageErrorBoundary'
import useFocusLayer from './components/useFocusLayer'
import { applyTheme, readThemePreference, resolveTheme } from './theme'
import type { ResolvedTheme, ThemePreference } from './theme'
import SiteTaskObserver from './pages/SiteTaskProgress'
import { modelWorkspaceView } from './pages/modelNavigation'
import { endWebSession } from './sessionActions'
import './sessionActions.css'

const loadDashboardPage = () => import('./pages/DashboardPage')
const loadChannelsPage = () => import('./pages/ChannelsPage')
const loadModelRoutesPage = () => import('./pages/ModelRoutesPage')
const loadLogsPage = () => import('./pages/LogsPage')
const loadStatsPage = () => import('./pages/StatsPage')
const loadHealthPage = () => import('./pages/HealthPage')
const loadModelTestPage = () => import('./pages/ModelTestPage')
const loadModelCatalogPage = () => import('./pages/ModelCatalogPage')
const loadSitesPage = () => import('./pages/SitesPage')
const loadAccountsPage = () => import('./pages/AccountsPageV2')
const loadCheckinsPage = () => import('./pages/CheckinsPage')
const loadAnnouncementsPage = () => import('./pages/AnnouncementsPage')
const loadTokensPage = () => import('./pages/TokensPage')
const loadConnectPage = () => import('./pages/ConnectPage')
const loadBrowserImportPage = () => import('./pages/BrowserImportPage')
const loadSystemSettingsPage = () => import('./pages/SystemSettingsPageV2')
const loadDesignSystemSamplePage = () => import('./pages/DesignSystemSamplePage')

const DashboardPage = lazy(loadDashboardPage)
const ChannelsPage = lazy(loadChannelsPage)
const ModelRoutesPage = lazy(loadModelRoutesPage)
const LogsPage = lazy(loadLogsPage)
const StatsPage = lazy(loadStatsPage)
const HealthPage = lazy(loadHealthPage)
const ModelTestPage = lazy(loadModelTestPage)
const ModelCatalogPage = lazy(loadModelCatalogPage)
const SitesPage = lazy(loadSitesPage)
const AccountsPage = lazy(loadAccountsPage)
const CheckinsPage = lazy(loadCheckinsPage)
const AnnouncementsPage = lazy(loadAnnouncementsPage)
const TokensPage = lazy(loadTokensPage)
const ConnectPage = lazy(loadConnectPage)
const BrowserImportPage = lazy(loadBrowserImportPage)
const SystemSettingsPage = lazy(loadSystemSettingsPage)
const DesignSystemSamplePage = lazy(loadDesignSystemSamplePage)

const pageLoaders: Record<string, () => Promise<unknown>> = {
  '/': loadDashboardPage,
  '/channels': loadChannelsPage,
  '/routing': loadModelRoutesPage,
  '/logs': loadLogsPage,
  '/stats': loadStatsPage,
  '/health': loadHealthPage,
  '/models': loadModelTestPage,
  '/model-catalog': loadModelCatalogPage,
  '/sites': loadSitesPage,
  '/accounts': loadAccountsPage,
  '/checkins': loadCheckinsPage,
  '/announcements': loadAnnouncementsPage,
  '/tokens': loadTokensPage,
  '/connect': loadConnectPage,
  '/browser-import': loadBrowserImportPage,
  '/system': loadSystemSettingsPage,
  '/design-system': loadDesignSystemSamplePage,
}

function preloadPage(path: string) {
  void pageLoaders[path]?.().catch(() => undefined)
}

interface NavEntry {
  label: string
  href: string
  icon: LucideIcon
}

interface NavGroup {
  label: string
  entries: NavEntry[]
}

const navigation: NavGroup[] = [
  {
    label: '工作台',
    entries: [{ label: '系统概览', href: '/', icon: Gauge }],
  },
  {
    label: '站点',
    entries: [
	  { label: '站点管理', href: '/sites', icon: Globe2 },
      { label: '账号管理', href: '/accounts', icon: Users },
      { label: '签到中心', href: '/checkins', icon: CalendarCheck2 },
      { label: '公告中心', href: '/announcements', icon: Bell },
    ],
  },
  {
    label: '路由',
    entries: [
      { label: '渠道分发', href: '/channels', icon: GitFork },
      { label: '模型路由', href: '/routing', icon: RouteIcon },
      { label: '接入配置', href: '/connect', icon: PlugZap },
      { label: '令牌管理', href: '/tokens', icon: KeyRound },
    ],
  },
  {
    label: '统计',
    entries: [
      { label: '请求日志', href: '/logs', icon: ScrollText },
      { label: '数据面板', href: '/stats', icon: BarChart3 },
      { label: '运行健康', href: '/health', icon: Activity },
    ],
  },
  {
    label: '工具',
    entries: [
      { label: '模型列表', href: '/models', icon: FlaskConical },
	  { label: '系统设置', href: '/system', icon: Settings },
    ],
  },
]

function App() {
  const [mobileOpen, setMobileOpen] = useState(false)
  const [collapsed, setCollapsed] = useState(() => {
    try { return localStorage.getItem('pivotflow_sidebar_collapsed') === 'true' } catch { return false }
  })
  const [themePreference, setThemePreference] = useState<ThemePreference>(readThemePreference)
  const [resolvedTheme, setResolvedTheme] = useState<ResolvedTheme>(() => resolveTheme(readThemePreference()))
  const [themePickerOpen, setThemePickerOpen] = useState(false)
  const location = useLocation()
  const sidebar = useRef<HTMLElement>(null)
  const mobileTrigger = useRef<HTMLButtonElement>(null)
  const mobileScrim = useRef<HTMLButtonElement>(null)
  // 主题菜单的定位锚点取**整条底部操作栏**，不是那个 `flex: 1` 的按钮容器：
  // 展开态要右对齐到操作栏内边缘（按钮容器只有约 110px 宽，168px 的菜单右对齐到它
  // 会整块被推出侧栏左边界），收起态则要贴着操作栏右侧外挂。详见 popoverPosition。
  const themePickerAnchor = useRef<HTMLDivElement>(null)
  const showLabels = !collapsed || mobileOpen
  const navigationPath = ['/model-catalog', '/model-test'].includes(location.pathname) ? '/models' : location.pathname
  const currentPage = navigation.flatMap((group) => group.entries).find((entry) => entry.href === navigationPath)?.label || (location.pathname === '/browser-import' ? '导入账号' : '控制台')
  useFocusLayer(sidebar, {
    open: mobileOpen, modal: true, close: () => setMobileOpen(false),
    initialFocus: () => sidebar.current?.querySelector<HTMLButtonElement>('.sidebar-mobile-close'),
    returnFocus: () => mobileTrigger.current,
    backdrop: () => mobileScrim.current,
  })

  useEffect(() => {
    try { localStorage.setItem('pivotflow_sidebar_collapsed', String(collapsed)) } catch { /* Storage may be disabled. */ }
  }, [collapsed])

  useEffect(() => {
    const media = window.matchMedia('(prefers-color-scheme: dark)')
    const apply = () => {
      const next = applyTheme(themePreference)
      setResolvedTheme(next)
    }
    apply()
    media.addEventListener?.('change', apply)
    return () => media.removeEventListener?.('change', apply)
  }, [themePreference])

  useEffect(() => {
    const open = () => setThemePickerOpen(true)
    window.addEventListener('fusion:open-theme-picker', open)
    return () => window.removeEventListener('fusion:open-theme-picker', open)
  }, [])

  useEffect(() => {
    const update = (event: Event) => {
      const preference = (event as CustomEvent<ThemePreference>).detail
      if (preference === 'light' || preference === 'dark' || preference === 'system') setThemePreference(preference)
    }
    window.addEventListener('fusion:theme-changed', update)
    return () => window.removeEventListener('fusion:theme-changed', update)
  }, [])

  useEffect(() => {
    setMobileOpen(false)
    window.scrollTo({ top: 0, behavior: 'auto' })
  }, [location.pathname])

  useEffect(() => {
    const timer = window.setTimeout(() => {
      // 页面代码由导航悬停和聚焦时预载，避免首屏集中下载全部路由。
      void Promise.allSettled([
        getSiteInventory(),
        getCheckinAttemptsBatch(100),
      ])
    }, 600)
    return () => window.clearTimeout(timer)
  }, [])

  const shellClass = useMemo(
    () => `app-shell${collapsed ? ' app-shell--collapsed' : ''}`,
    [collapsed],
  )

  const [logoutBusy, setLogoutBusy] = useState(false)
  const [logoutError, setLogoutError] = useState('')
  const logoutPending = useRef(false)
  const logoutController = useRef<AbortController | null>(null)
  useEffect(() => () => logoutController.current?.abort(), [])
  const logout = async () => {
    if (logoutPending.current) return
    logoutPending.current = true
    setMobileOpen(false)
    setLogoutBusy(true); setLogoutError('')
    const controller = new AbortController()
    logoutController.current = controller
    try {
      const result = await endWebSession('current', controller.signal)
      if (result === 'ended') window.location.replace('/web/auth/')
      else setLogoutError('登录会话已变化，已保留新会话。请刷新页面核对。')
    } catch (reason) {
      if (!controller.signal.aborted) setLogoutError(reason instanceof Error ? reason.message : '退出未完成，请重试')
    } finally {
      logoutPending.current = false
      if (!controller.signal.aborted) setLogoutBusy(false)
    }
  }

  return (
    <div className={shellClass}>
      <SiteTaskObserver />
      <a className="skip-link" href="#main-content" onClick={(event) => { event.preventDefault(); document.getElementById('main-content')?.focus() }}>跳到主要内容</a>
      <header className="mobile-topbar">
      <button
        ref={mobileTrigger}
        className="mobile-menu-button icon-button"
        type="button"
        onClick={() => setMobileOpen(true)}
        aria-label="打开导航"
        title="打开导航"
        aria-expanded={mobileOpen}
        aria-controls="primary-sidebar"
      >
        <Menu size={19} />
      </button>
      <a className="mobile-brand" href="#/"><img src="/web/brand-mark.svg" alt="" /><strong>枢衡</strong></a>
      <span className="mobile-page-name">{currentPage}</span>
      </header>

      {mobileOpen && (
        <button
          ref={mobileScrim}
          className="sidebar-scrim"
          type="button"
          aria-label="关闭导航"
          onClick={() => setMobileOpen(false)}
        />
      )}

      <aside ref={sidebar} id="primary-sidebar" className={`sidebar${mobileOpen ? ' sidebar--open' : ''}`} aria-label="控制台导航" role={mobileOpen ? 'dialog' : undefined} aria-modal={mobileOpen || undefined}>
        <div className="sidebar-brand">
          <img className="brand-mark" src="/web/brand-mark.svg" alt="" />
          {showLabels && (
            <div className="brand-copy">
              <strong>枢衡</strong>
              <span>PivotFlow</span>
            </div>
          )}
          <button
            className="sidebar-mobile-close icon-button icon-button--dark"
            type="button"
            onClick={() => setMobileOpen(false)}
            aria-label="关闭导航"
            title="关闭导航"
          >
            <X size={18} />
          </button>
        </div>

        <GlobalSearch />

        <nav className="sidebar-nav" aria-label="主导航">
          {navigation.map((group) => (
            <div className="nav-group" key={group.label}>
              {showLabels && <div className="nav-group-label">{group.label}</div>}
              {group.entries.map((entry) => {
                const Icon = entry.icon
                const active = navigationPath === entry.href
                const content = (
                  <>
                    <Icon size={18} aria-hidden="true" />
                    {showLabels && <span>{entry.label}</span>}
                  </>
                )

                return <a className={`nav-item${active ? ' nav-item--active' : ''}`} href={`#${entry.href}`} key={entry.label} aria-current={active ? 'page' : undefined} title={!showLabels ? entry.label : undefined} onMouseEnter={() => preloadPage(entry.href)} onFocus={() => preloadPage(entry.href)}>{content}</a>
              })}
            </div>
          ))}
        </nav>

        <div className="sidebar-footer">
          <div className="sidebar-actions" ref={themePickerAnchor}>
            <div className="sidebar-theme-wrap">
              <button
                className="sidebar-theme-button"
                type="button"
                onClick={() => setThemePickerOpen((value) => !value)}
                aria-label="选择界面主题"
                title="选择界面主题"
                aria-expanded={themePickerOpen}
              >
                {resolvedTheme === 'light' ? <Sun size={17} /> : <Moon size={17} />}
                {showLabels && <span>{themePreference === 'system' ? '跟随系统' : themePreference === 'dark' ? '暗色' : '亮色'}</span>}
              </button>
              <AnchoredPopover
                open={themePickerOpen}
                onOpenChange={setThemePickerOpen}
                anchorRef={themePickerAnchor}
                placement="above"
                // 只在**收起态**外挂：那时侧栏只剩 72px，168px 的菜单无论怎么夹
                // 都装不下，外挂到操作栏右侧是唯一可用解。
                // 展开态（标准 216 / 紧凑 184 / 宽松 248）必须留在侧栏里 ——
                // 之前无条件打开 flyOut，紧凑档 `left` 算出 4px（< 12px 边距），
                // 于是整块被挂到侧栏右边外面，实测溢出 163px。
                flyOut={collapsed}
                className="theme-picker"
                role="menu"
                ariaLabel="界面主题"
              >
                {([['system', '跟随系统', Monitor], ['light', '亮色', Sun], ['dark', '暗色', Moon]] as const).map(([value, label, Icon]) => <button className={themePreference === value ? 'is-selected' : ''} type="button" role="menuitemradio" aria-checked={themePreference === value} onClick={() => { setThemePreference(value); setThemePickerOpen(false); window.dispatchEvent(new CustomEvent('fusion:theme-changed', { detail: value })) }} key={value}><Icon size={16} /><span>{label}</span>{themePreference === value && <i />}</button>)}
              </AnchoredPopover>
            </div>
            <button
              className="icon-button icon-button--dark"
              type="button"
              onClick={() => void logout()}
              disabled={logoutBusy}
              aria-label="退出登录"
              title="退出登录"
            >
              <LogOut size={17} />
            </button>
            <button
              className="icon-button icon-button--dark sidebar-collapse"
              type="button"
              onClick={() => setCollapsed((value) => !value)}
              aria-label={collapsed ? '展开侧栏' : '收起侧栏'}
              title={collapsed ? '展开侧栏' : '收起侧栏'}
            >
              <PanelLeftClose className={collapsed ? 'icon-flipped' : ''} size={17} />
            </button>
          </div>
        </div>
      </aside>

      <main className="main-content" id="main-content" tabIndex={-1}>
        {logoutError && <div className="session-action-error" role="alert"><span>{logoutError}</span><button className="secondary-button" type="button" disabled={logoutBusy} onClick={() => void logout()}>重试退出</button><button className="icon-button icon-button--surface" type="button" aria-label="关闭退出提示" onClick={() => setLogoutError('')}><X size={16} /></button></div>}
        <Suspense fallback={<PageLoading />}>
          <PageErrorBoundary resetKey={location.pathname}>
            {location.search.includes('onboarding=1') && <div className="connect-return"><PlugZap size={16} aria-hidden="true" /><span>接入引导：完成当前操作后，可继续配置客户端。</span><a href="#/connect">返回接入引导<ArrowRight size={13} /></a></div>}
            <Routes>
              <Route path="/" element={<DashboardPage />} />
              <Route path="/channels" element={<ChannelsPage />} />
              <Route path="/routing" element={<ModelRoutesPage />} />
              <Route path="/logs" element={<LogsPage />} />
              <Route path="/stats" element={<StatsPage />} />
              <Route path="/health" element={<HealthPage />} />
              <Route path="/models" element={<ModelsWorkspace />} />
              <Route path="/model-catalog" element={<ModelsWorkspace />} />
              <Route path="/model-test" element={<ModelsWorkspace />} />
              <Route path="/advanced" element={<Navigate to="/system" replace />} />
              <Route path="/settings" element={<Navigate to="/system" replace />} />
              <Route path="/system" element={<SystemSettingsPage />} />
              <Route path="/tokens" element={<TokensPage />} />
              <Route path="/connect" element={<ConnectPage />} />
              <Route path="/browser-import" element={<BrowserImportPage />} />
              <Route path="/trend" element={<Navigate to="/stats" replace />} />
              <Route path="/fingerprints" element={<Navigate to="/models" replace />} />
              <Route path="/sites" element={<SitesPage />} />
              <Route path="/accounts" element={<AccountsPage />} />
              <Route path="/checkins" element={<CheckinsPage />} />
              <Route path="/announcements" element={<AnnouncementsPage />} />
              <Route path="/design-system" element={<DesignSystemSamplePage />} />
              <Route path="*" element={<Navigate to="/" replace />} />
            </Routes>
          </PageErrorBoundary>
        </Suspense>
      </main>
    </div>
  )
}

function ModelsWorkspace() {
  const location = useLocation()
  return modelWorkspaceView(location.pathname, location.search) === 'reference' ? <ModelCatalogPage /> : <ModelTestPage />
}

function PageLoading() {
  return (
    <div className="page-loading" role="status">
      <Activity size={19} />
      <span>正在载入控制台</span>
    </div>
  )
}

export default App
