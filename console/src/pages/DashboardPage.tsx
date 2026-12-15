import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  ArrowDownRight,
  ArrowUpRight,
  BadgeDollarSign,
  CircleDollarSign,
  Cpu,
  Database,
  Gauge,
  GitFork,
  RefreshCw,
  RotateCcw,
  Route,
  Server,
  ShieldCheck,
  WalletCards,
  Zap,
} from 'lucide-react'
import { getDashboard } from '../api'
import type {
  CostBasis,
  CostSource,
  CostStatus,
  DashboardBalance,
  DashboardRange,
  DashboardSnapshot,
  DashboardUsage,
  MetricPoint,
} from '../types'
import { donutSlicePath, donutSlices } from './donutGeometry'
import { modelCostDistribution } from './costDistribution'
import { formatMoney, formatNumber, formatPercent, moneyDigits, OperationNotice, PageHeader } from './shared'
import RuntimeHealthSummary from './RuntimeHealthSummary'
import { analyzeCostSummary, COST_BASIS_FILTER_OPTIONS, COST_SOURCE_FILTER_OPTIONS, COST_STATUS_FILTER_OPTIONS } from '../costSemantics.ts'

const rangeOptions: Array<{ value: DashboardRange; label: string }> = [
  { value: 'today', label: '今日' },
  { value: 'this_week', label: '本周' },
  { value: 'this_month', label: '本月' },
]

const toolTone: Record<string, string> = {
  anthropic: 'coral',
  codex: 'graphite',
  gemini: 'blue',
  openai: 'green',
}

export default function DashboardPage() {
  const [range, setRange] = useState<DashboardRange>('today')
  const [costSource, setCostSource] = useState<CostSource | ''>('')
  const [costStatus, setCostStatus] = useState<CostStatus | ''>('')
  const [costBasis, setCostBasis] = useState<CostBasis | ''>('')
  const [snapshot, setSnapshot] = useState<DashboardSnapshot | null>(null)
  const [loading, setLoading] = useState(true)
  const [refreshing, setRefreshing] = useState(false)
  const [error, setError] = useState('')
  const loadSequence = useRef(0)

  const load = useCallback(async (selectedRange: DashboardRange, refresh = false, signal?: AbortSignal) => {
    const sequence = ++loadSequence.current
    if (refresh) {
      setRefreshing(true)
    } else {
      // A filter or range change starts a new cost scope. Drop the previous
      // snapshot immediately so its KPI and distributions cannot remain under
      // the new controls while the replacement request is in flight.
      setLoading(true)
      setSnapshot(null)
    }
    setError('')
    try {
      const data = await getDashboard({
        range: selectedRange,
        cost_source: costSource,
        cost_status: costStatus,
        cost_basis: costBasis,
      }, signal)
      if (signal?.aborted || sequence !== loadSequence.current) return
      setSnapshot(data)
    } catch (reason) {
      if (!signal?.aborted && sequence === loadSequence.current) {
        setError(reason instanceof Error ? reason.message : '概览加载失败')
      }
    } finally {
      if (!signal?.aborted && sequence === loadSequence.current) {
        setLoading(false)
        setRefreshing(false)
      }
    }
  }, [costBasis, costSource, costStatus])

  useEffect(() => {
    const controller = new AbortController()
    void load(range, false, controller.signal)
    return () => controller.abort()
  }, [load, range])

  const costFiltersActive = Boolean(costSource || costStatus || costBasis)
  const overviewHeader = (
    <PageHeader
      icon={Gauge}
      title="系统概览"
      tone="green"
      className="dashboard-header"
      actions={<>
        <div className="range-control" role="radiogroup" aria-label="统计时间范围">
          {rangeOptions.map((option) => (
            <button
              className={range === option.value ? 'is-active' : ''}
              type="button"
              role="radio"
              aria-checked={range === option.value}
              key={option.value}
              onClick={() => {
                setCostSource('')
                setCostStatus('')
                setCostBasis('')
                setRange(option.value)
              }}
            >
              {option.label}
            </button>
          ))}
        </div>
        <button
          className="icon-button icon-button--surface"
          type="button"
          onClick={() => void load(range, true)}
          disabled={refreshing}
          aria-label="刷新概览"
          title="刷新概览"
        >
          <RefreshCw className={refreshing ? 'spin' : ''} size={17} />
        </button>
      </>}
    />
  )
  const costFilterBar = (
    <div className="filter-bar dashboard-cost-filter" role="group" aria-label="概览费用筛选">
      <select
        value={costSource}
        onChange={(event) => setCostSource(event.target.value as CostSource | '')}
        aria-label="概览费用估算来源"
      >
        {COST_SOURCE_FILTER_OPTIONS.map((item) => (
          <option value={item.value} key={item.value || 'all'}>{item.label}</option>
        ))}
      </select>
      <select
        value={costStatus}
        onChange={(event) => setCostStatus(event.target.value as CostStatus | '')}
        aria-label="概览费用状态"
      >
        {COST_STATUS_FILTER_OPTIONS.map((item) => (
          <option value={item.value} key={item.value || 'all'}>{item.label}</option>
        ))}
      </select>
      <select
        value={costBasis}
        onChange={(event) => setCostBasis(event.target.value as CostBasis | '')}
        aria-label="概览费用计费方式"
      >
        {COST_BASIS_FILTER_OPTIONS.map((item) => (
          <option value={item.value} key={item.value || 'all'}>{item.label}</option>
        ))}
      </select>
      {costFiltersActive && (
        <button
          className="icon-button icon-button--surface"
          type="button"
          onClick={() => {
            setCostSource('')
            setCostStatus('')
            setCostBasis('')
          }}
          aria-label="清除概览费用筛选"
          title="清除费用筛选"
        >
          <RotateCcw size={15} />
        </button>
      )}
    </div>
  )

  if (loading && !snapshot) return <div className="dashboard-page">{overviewHeader}{costFilterBar}<DashboardSkeleton /></div>
  if (error && !snapshot) return <div className="dashboard-page">{overviewHeader}{costFilterBar}<DashboardError message={error} retry={() => void load(range)} /></div>
  if (!snapshot) return null

  const successRate = snapshot.totals.requests
    ? (snapshot.totals.success / snapshot.totals.requests) * 100
    : 0
  const totalTokens = snapshot.totals.input_tokens + snapshot.totals.output_tokens
  // 工具卡是 2×2 摆在一起读的，四张卡必须共用一套金额精度。
  const tools = normalizedTools(snapshot.client_usage)
  const toolDigits = moneyDigits(tools.map((tool) => tool.effective_cost))
  const costSummary = snapshot.cost_summary ?? null
  const costMoney = [
    costSummary?.recorded_cost_usd,
    costSummary?.estimated_cost_usd,
    costSummary?.partial_cost_usd,
    costSummary?.historical_cost_usd,
    snapshot.totals.effective_cost,
    snapshot.totals.cost,
  ]
  const costDigits = moneyDigits(costMoney)
  const costView = analyzeCostSummary(costSummary, costDigits)
  const recentRequests = snapshot.totals.requests
  const recentFailures = snapshot.totals.errors
  const callableSummary = recentRequests
    ? recentFailures
      ? `最近有 ${formatCompact(recentFailures)} 次失败，其余请求已返回`
      : `最近 ${formatCompact(recentRequests)} 次请求均有成功结果`
    : snapshot.enabled_channels > 0 && snapshot.enabled_sites > 0
      ? '配置已就绪，等待首个请求'
      : '当前尚无可用调用路径'
  const todoCount = (snapshot.totals.errors > 0 ? 1 : 0)
    + (snapshot.healthy_accounts < snapshot.account_count ? 1 : 0)
    + (snapshot.site_count > snapshot.enabled_sites ? 1 : 0)
    + (snapshot.channel_count > snapshot.enabled_channels ? 1 : 0)
    + (snapshot.balances.length === 0 ? 1 : 0)
  const recordedCostText = costView.status === 'ready'
    ? costView.amountText
    : formatMoney(snapshot.totals.effective_cost, costDigits)
  const costTitle = costView.status === 'ready' && costView.summary
    ? `${costView.coverageText} · 记录费用未与上游账单对账`
    : `${costView.statusLabel}；当前金额沿用旧汇总口径`

  return (
    <div className="dashboard-page">
      {overviewHeader}

      {costFilterBar}

      {error && <OperationNotice tone="error">{error}</OperationNotice>}

      <section className="dashboard-overview-strip" aria-label="首页快速结论">
        <div className="dashboard-summary" aria-label="可调用性">
          <span className="dashboard-summary-label">能否调用</span>
          <strong>{recentRequests ? (recentFailures ? '有失败需核对' : '最近调用成功') : (callableSummary.includes('等待') ? '可以开始验证' : '尚未就绪')}</strong>
          <span>{callableSummary}</span>
          {!recentRequests && <a href="#/connect">发送首个请求<ArrowUpRight size={14} aria-hidden="true" /></a>}
        </div>
        <div className="dashboard-summary" aria-label="需处理事项">
          <span className="dashboard-summary-label">待处理</span>
          <strong>{todoCount ? `${todoCount} 项需核对` : '无需处理'}</strong>
          <span>{todoCount ? '异常才出现；详细原因在对应页面' : '当前没有发现异常项'}</span>
          {todoCount > 0 && <a href="#/health">查看待办<ArrowUpRight size={14} aria-hidden="true" /></a>}
        </div>
        <div className="dashboard-summary" aria-label="概览近况">
          <span className="dashboard-summary-label">最近怎样</span>
          <strong>{formatCompact(snapshot.totals.requests)} 次请求</strong>
          <span>{recentFailures ? `${formatCompact(recentFailures)} 次失败 · 查看尝试链` : '请求与费用按当前范围汇总'}</span>
          <a href={`#/logs?view=history&range=${range}`}>查看最近请求<ArrowUpRight size={14} aria-hidden="true" /></a>
        </div>
      </section>

      {todoCount > 0 && <div className="dashboard-attention-shell abnormal-only"><RuntimeHealthSummary /></div>}

      <section className="kpi-grid" aria-label="关键指标">
        <MetricCard
          icon={WalletCards}
          tone="amber"
          label="站点余额"
          value={<BalanceValue balances={snapshot.balances} />}
          meta={`${snapshot.healthy_accounts}/${snapshot.account_count} 个健康账号`}
          href="#/accounts"
        />
        <MetricCard
          icon={CircleDollarSign}
          tone="green"
          label="已记录费用"
          value={recordedCostText}
          meta="查看费用详情"
          title={costTitle}
          href="#/stats"
        />
        <MetricCard
          icon={Zap}
          tone="blue"
          label="请求与 Token"
          value={formatCompact(snapshot.totals.requests)}
          meta={`${formatCompact(totalTokens)} tokens`}
          href="#/stats"
        />
        <MetricCard
          icon={ShieldCheck}
          tone="green"
          alert={snapshot.totals.requests > 0 && successRate < 95}
          label="路由成功率"
          value={snapshot.totals.requests ? `${successRate.toFixed(1)}%` : <MetricEmpty />}
          meta={`${formatCompact(snapshot.totals.errors)} 次失败`}
          href={`#/logs?view=history&range=${range}`}
        />
      </section>

      <section className="resource-strip" aria-label="资源状态">
        <ResourceStatus
          icon={Server}
          label="站点"
          value={`${snapshot.enabled_sites}/${snapshot.site_count}`}
          suffix="启用"
          href="#/sites"
        />
        <ResourceStatus
          icon={GitFork}
          label="路由渠道"
          value={`${snapshot.enabled_channels}/${snapshot.channel_count}`}
          suffix="启用"
          href="#/channels"
        />
        <ResourceStatus
          icon={Database}
          label="站点账号"
          value={`${snapshot.healthy_accounts}/${snapshot.account_count}`}
          suffix="健康"
          href="#/accounts"
        />
        <ResourceStatus
          icon={BadgeDollarSign}
          label="缓存命中"
          value={formatCompact(snapshot.totals.cache_read_tokens)}
          suffix="tokens"
          href="#/stats"
        />
      </section>

      <section className="dashboard-grid dashboard-grid--primary">
        <div className="data-panel usage-panel">
          <PanelHeader title="模型已记录费用" caption="按已记录费用排序" icon={Cpu} />
          <DistributionPanel items={snapshot.model_usage} emptyLabel="暂无模型费用记录" />
        </div>
        <div className="data-panel trend-panel">
          <PanelHeader title="已记录费用走势" caption={rangeLabel(range)} icon={ArrowUpRight} />
          <TrendBars points={snapshot.trend} />
        </div>
      </section>

      <section className="dashboard-grid dashboard-grid--secondary">
        <div className="data-panel site-panel">
          <PanelHeader title="站点已记录费用" caption="按投影渠道归属" icon={Server} />
          <BarRanking items={snapshot.site_usage.slice(0, 6)} emptyLabel="暂无站点费用记录" />
        </div>
        <div className="tool-section">
          <div className="section-heading">
            <div>
              <h2>工具已记录费用</h2>
            </div>
          </div>
          <div className="tool-grid">
            {tools.map((tool) => (
              <ToolCard key={tool.key} usage={tool} digits={toolDigits} />
            ))}
          </div>
        </div>
      </section>

      <footer className="dashboard-footer">
        <span className="footer-health">
          <span /> 数据范围 {formatDateTime(snapshot.starts_at)} 至 {formatDateTime(snapshot.ends_at)}
        </span>
        <span>更新于 {formatDateTime(snapshot.generated_at)}</span>
      </footer>
    </div>
  )
}

function MetricCard({
  icon: Icon,
  tone,
  alert = false,
  label,
  value,
  meta,
  title,
  href,
}: {
  icon: typeof WalletCards
  tone: string
  /** 真状态：跌破阈值时整卡给出信号。tone 只表示分类，别用它表达状态。 */
  alert?: boolean
  label: string
  value: React.ReactNode
  meta: string
  title?: string
  href: string
}) {
  return (
    <a
      className={`metric-card metric-card--${tone}${alert ? ' metric-card--alert' : ''}`}
      href={href}
      title={title}
      aria-label={`${label}，${meta}，查看详情`}
    >
      <div className="metric-card-top">
        <span className="metric-label">{label}</span>
        <span className="metric-icon"><Icon size={18} /></span>
      </div>
      <div className="metric-value">{value}</div>
      <div className="metric-meta">{meta}<ArrowUpRight size={15} aria-hidden="true" /></div>
    </a>
  )
}

/** 空值占位。em dash 在展示级字号下会连成一道粗横杠、看着像分隔线或边框，
 *  所以用 .metric-empty 缩到正文级并压成三级灰 —— 读作「没有数据」。 */
function MetricEmpty() {
  return <span className="metric-empty">—</span>
}

function BalanceValue({ balances }: { balances: DashboardBalance[] }) {
  if (!balances.length) return <MetricEmpty />
  return (
    <span
      className={`balance-value${balances.length > 1 ? ' balance-value--multiple' : ''}`}
      aria-label={balances.map((balance) => `${currencyName(balance.currency)} ${formatNumber(balance.amount, 2)}`).join('，')}
    >
      {/* 币种名只在多币种并列时才写出来：单一币种下符号已经说明了一切，
          再补一行「美元」是纯冗余。aria-label 与 title 始终保留完整币种，
          屏幕阅读器和「$ 到底是美元还是港币」的悬浮确认都不受影响。 */}
      {balances.map((balance) => (
        <span key={balance.currency} title={`${currencyName(balance.currency)}（${balance.currency}）`}>
          <b>{currencySymbol(balance.currency)}{formatNumber(balance.amount, 2)}</b>
          {balances.length > 1 && <small>{currencyName(balance.currency)}</small>}
        </span>
      ))}
    </span>
  )
}

function ResourceStatus({
  icon: Icon,
  label,
  value,
  suffix,
  href,
}: {
  icon: typeof Server
  label: string
  value: string
  suffix: string
  href: string
}) {
  return (
    <a className="resource-status" href={href}>
      <Icon size={17} />
      <span>{label}</span>
      <strong>{value}</strong>
      <small>{suffix}</small>
    </a>
  )
}

function PanelHeader({
  title,
  caption,
  icon: Icon,
}: {
  title: string
  caption: string
  icon: typeof Cpu
}) {
  return (
    <div className="panel-header">
      <div className="panel-title">
        <span className="panel-title-icon"><Icon size={16} /></span>
        <h2>{title}</h2>
      </div>
      <span>{caption}</span>
    </div>
  )
}

function UsageList({ items, emptyLabel }: { items: DashboardUsage[]; emptyLabel: string }) {
  if (!items.length) return <EmptyData label={emptyLabel} />
  // 整列共用一套精度：一列金额里混着 $7.80 和 $0.8906，读者得先分辨哪个更准。
  const digits = moneyDigits(items.map((item) => item.effective_cost))
  return (
    <div className="usage-list">
      {items.map((item, index) => (
        <div className="usage-row" key={item.key}>
          <div className="usage-rank">{String(index + 1).padStart(2, '0')}</div>
          <div className="usage-main">
            <div className="usage-label-row">
              <strong title={item.label}>{item.label}</strong>
              <span>{formatMoney(item.effective_cost, digits)}</span>
            </div>
            <div className="usage-progress" aria-hidden="true">
              <span style={{ width: `${Math.max(item.share * 100, item.requests ? 2 : 0)}%` }} />
            </div>
            <div className="usage-meta">
              <span>{formatCompact(item.requests)} 请求</span>
              <span>{formatCompact(item.input_tokens + item.output_tokens)} tokens</span>
              <span>{formatPercent(item.share)}</span>
            </div>
          </div>
        </div>
      ))}
    </div>
  )
}

function DistributionPanel({ items, emptyLabel }: { items: DashboardUsage[]; emptyLabel: string }) {
  if (!items.length) return <EmptyData label={emptyLabel} />
  const distribution = modelCostDistribution(items)
  const visible = distribution.items
  const colors = ['var(--green)', 'var(--blue)', 'var(--amber)', 'var(--coral)', '#6f7d77', '#9aa59f', '#c2cbc6']
  const digits = moneyDigits([distribution.total, ...visible.map((item) => item.effective_cost)])
  const segments = donutSlices(visible, (item) => Math.min(1, item.share || 0)).map((segment, index) => ({
    item: segment.item,
    color: colors[index] || 'var(--graphite)',
    start: segment.start,
    share: segment.share,
  }))
  return <div className="distribution-layout">
    <div className="donut-chart" role="img" aria-label="模型已记录费用占比">
      <svg className="donut-chart-svg" viewBox="0 0 100 100" aria-hidden="true">
        <circle className="donut-chart-track" cx="50" cy="50" r="38" pathLength="100" />
        {segments.map(({ item, color, start, share }) => <path className="donut-chart-segment" d={donutSlicePath(start, share, 38)} stroke={color} key={item.key}><title>{`${item.label} · ${formatPercent(item.share)} · ${formatMoney(item.effective_cost, digits)}`}</title></path>)}
      </svg>
      <div><strong>{formatMoney(distribution.total, digits)}</strong><span>已记录费用</span></div>
    </div>
    <div className="distribution-legend">{visible.map((item, index) => <div key={item.key} title={`${item.label} · ${formatPercent(item.share)} · ${formatMoney(item.effective_cost, digits)}`}><i style={{ background: colors[index] }} /><strong>{item.label}</strong><span>{formatPercent(item.share)}</span></div>)}</div>
  </div>
}

function BarRanking({ items, emptyLabel }: { items: DashboardUsage[]; emptyLabel: string }) {
  if (!items.length) return <EmptyData label={emptyLabel} />
  const maximum = Math.max(...items.map((item) => item.effective_cost), 1)
  const digits = moneyDigits(items.map((item) => item.effective_cost))
  return <div className="bar-ranking">{items.map((item) => <div className="bar-ranking-row" key={item.key}><div><strong title={item.label}>{item.label}</strong><span>{formatMoney(item.effective_cost, digits)}</span></div><div className="bar-ranking-track"><i style={{ width: `${Math.max((item.effective_cost / maximum) * 100, item.requests ? 3 : 0)}%` }} /></div><small>{formatCompact(item.requests)} 请求</small></div>)}</div>
}

function TrendBars({ points }: { points: MetricPoint[] }) {
  const visible = points.slice(-32)
  const hasCost = visible.some((point) => Number(point.effective_cost || 0) > 0)
  const values = visible.map((point) => hasCost
    ? Number(point.effective_cost || 0)
    : Number(point.success || 0) + Number(point.error || 0))
  const maximum = Math.max(...values, 1)
  // 轴标签和柱子提示框用同一套精度 —— 同一张图上不该出现两种刻度写法。
  const digits = moneyDigits([maximum])

  if (!visible.length) return <EmptyData label="暂无趋势数据" />
  return (
    <div className="trend-chart" role="img" aria-label={hasCost ? '已记录费用走势' : '请求量走势'}>
      <div className="trend-axis">
        <span>{hasCost ? formatMoney(maximum, digits) : formatCompact(maximum)}</span>
        <span>{hasCost ? formatMoney(maximum / 2, digits) : formatCompact(maximum / 2)}</span>
        <span>0</span>
      </div>
      <div className="trend-bars">
        {visible.map((point, index) => {
          const value = values[index]
          const height = Math.max((value / maximum) * 100, value > 0 ? 4 : 1)
          const total = Number(point.success || 0) + Number(point.error || 0)
          return (
            <span
              className={point.error > point.success && total > 0 ? 'trend-bar trend-bar--warning' : 'trend-bar'}
              key={`${point.ts}-${index}`}
              style={{ height: `${height}%` }}
              title={`${formatPointTime(point.ts)} · ${hasCost ? `已记录费用 ${formatMoney(value, digits)}` : `请求量 ${formatNumber(value)} 次`}`}
            />
          )
        })}
      </div>
      <div className="trend-caption">
        <span>{formatPointTime(visible[0]?.ts)}</span>
        <span>{hasCost ? '已记录费用' : '请求数量'}</span>
        <span>{formatPointTime(visible.at(-1)?.ts)}</span>
      </div>
    </div>
  )
}

function ToolCard({ usage, digits }: { usage: DashboardUsage; digits: number }) {
  const successRate = usage.requests ? (usage.success / usage.requests) * 100 : 0
  const tone = toolTone[usage.key] || 'amber'
  return (
    <article className={`tool-card tool-card--${tone}`}>
      <div className="tool-card-head">
        <span className="tool-monogram">{toolMonogram(usage.label)}</span>
        <span className="tool-share">{formatPercent(usage.share)}</span>
      </div>
      <h3>{usage.label}</h3>
      <div className="tool-cost">{formatMoney(usage.effective_cost, digits)}</div>
      <div className="tool-meta">
        <span>{formatCompact(usage.requests)} 请求</span>
        <span>{usage.requests ? `${successRate.toFixed(0)}% 成功` : '暂无调用'}</span>
      </div>
    </article>
  )
}

function normalizedTools(items: DashboardUsage[]): DashboardUsage[] {
  const expected = [
    { key: 'anthropic', label: 'Claude Code' },
    { key: 'codex', label: 'Codex' },
    { key: 'gemini', label: 'Gemini' },
    { key: 'openai', label: 'OpenAI' },
  ]
  const lookup = new Map(items.map((item) => [item.key, item]))
  return expected.map((entry) => lookup.get(entry.key) || {
    ...entry,
    requests: 0,
    success: 0,
    errors: 0,
    input_tokens: 0,
    output_tokens: 0,
    effective_cost: 0,
    share: 0,
  })
}

function EmptyData({ label }: { label: string }) {
  return (
    <div className="empty-data">
      <ArrowDownRight size={18} />
      <span>{label}</span>
    </div>
  )
}

function DashboardSkeleton() {
  return (
    <div className="dashboard-skeleton" aria-label="正在加载概览">
      <div className="skeleton skeleton--title" />
      <div className="kpi-grid">
        {[0, 1, 2, 3].map((item) => <div className="skeleton skeleton--metric" key={item} />)}
      </div>
      <div className="skeleton skeleton--strip" />
      <div className="dashboard-grid dashboard-grid--primary">
        <div className="skeleton skeleton--panel" />
        <div className="skeleton skeleton--panel" />
      </div>
    </div>
  )
}

function DashboardError({ message, retry }: { message: string; retry: () => void }) {
  return (
    <div className="dashboard-error" role="alert">
      <div className="dashboard-error-mark">!</div>
      <h1>概览暂时不可用</h1>
      <p>{message}</p>
      <button type="button" className="primary-button" onClick={retry}>
        <RefreshCw size={16} /> 重试
      </button>
    </div>
  )
}

function formatCompact(value: number): string {
  return new Intl.NumberFormat('zh-CN', { notation: 'compact', maximumFractionDigits: 1 }).format(value || 0)
}

function formatDateTime(value: number): string {
  if (!value) return '—'
  return new Intl.DateTimeFormat('zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  }).format(new Date(value))
}

function formatPointTime(value?: string): string {
  if (!value) return '—'
  const date = new Date(value)
  return new Intl.DateTimeFormat('zh-CN', {
    month: 'numeric',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  }).format(date)
}

function currencySymbol(currency: string): string {
  if (currency === 'CNY' || currency === 'RMB') return '￥'
  if (currency === 'EUR') return '€'
  if (currency === 'GBP') return '£'
  if (currency === 'JPY') return '¥'
  if (currency === 'USD' || currency === 'USDT') return '$'
  return `${currency} `
}

function currencyName(currency: string): string {
  if (currency === 'CNY' || currency === 'RMB') return '人民币'
  if (currency === 'USD') return '美元'
  if (currency === 'USDT') return 'USDT'
  if (currency === 'EUR') return '欧元'
  if (currency === 'GBP') return '英镑'
  if (currency === 'JPY') return '日元'
  if (currency === 'UNKNOWN') return '未标明币种'
  return currency
}

function rangeLabel(range: DashboardRange): string {
  if (range === 'this_week') return '本周分时'
  if (range === 'this_month') return '本月逐日'
  return '今日逐时'
}

function toolMonogram(label: string): string {
  if (label === 'Claude Code') return 'C'
  if (label === 'Gemini') return 'G'
  if (label === 'OpenAI') return 'O'
  return 'X'
}
