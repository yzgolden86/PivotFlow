import { useCallback, useEffect, useMemo, useState } from 'react'
import { BookOpen, FileText, RefreshCw } from 'lucide-react'
import { Link, useLocation, useNavigate } from 'react-router-dom'
import { getAuthTokens, getModelCatalog } from '../api'
import useReadSnapshot from '../components/useReadSnapshot'
import type { CatalogEvidence, CatalogField, ModelCatalogFact, ModelCatalogFilters } from '../types'
import { boundedRouteText, modelRouteURL, parseModelRouteScope, routeProtocols, routeWarningLabel, tokenOptions, validRouteText } from './modelRoutes'
import type { ModelRouteScope } from './modelRoutes'
import { catalogBooleanLabel, catalogCountLabel, catalogPriceLabel, catalogQuery, catalogRouteLink, catalogSourceLabel, catalogTime } from './modelCatalogPresentation'
import ModelCatalogOverrideEditor from './ModelCatalogOverrideEditor'
import ModelWorkspaceTabs from './ModelWorkspaceTabs'
import HelpTip from '../components/HelpTip'
import { Modal } from './siteShared'
import { EmptyState, ErrorState, LoadingState, PageHeader, Pagination } from './shared'
import { VendorMark, vendorMarkKey } from './vendorMarks'
import './modelFacts.css'

const PAGE_SIZE = 24

export default function ModelCatalogPage() {
  const location = useLocation()
  const navigate = useNavigate()
  const scope = useMemo(() => parseModelRouteScope(location.search), [location.search])
  const [filters, setFilters] = useState<ModelCatalogFilters>({})
  const [page, setPage] = useState(1)
  const [searchDraft, setSearchDraft] = useState('')
  const [modelDraft, setModelDraft] = useState(scope.error ? '' : scope.model)
  const [tokenSearch, setTokenSearch] = useState('')
  const [modelError, setModelError] = useState('')
  const [editingModel, setEditingModel] = useState('')
  const [manualModelDraft, setManualModelDraft] = useState('')
  const [manualModelError, setManualModelError] = useState('')
  const [overrideNotice, setOverrideNotice] = useState('')
  const searchInvalid = !validRouteText(searchDraft, 512)
  const tokenSearchInvalid = !validRouteText(tokenSearch, 512)
  const listQuery = catalogQuery({ ...filters, limit: PAGE_SIZE, offset: (page - 1) * PAGE_SIZE })
  const readList = useCallback((signal: AbortSignal) => getModelCatalog({ ...filters, limit: PAGE_SIZE, offset: (page - 1) * PAGE_SIZE }, signal), [filters, page])
  const list = useReadSnapshot(`catalog:${listQuery}`, readList)
  const scopeKey = modelRouteURL(scope)
  const readScope = useCallback((signal: AbortSignal) => getModelCatalog({ model: scope.model, client_protocol: scope.clientProtocol, token_id: scope.tokenId, limit: 1 }, signal), [scope.clientProtocol, scope.model, scope.tokenId])
  const observation = useReadSnapshot(`catalog-scope:${scopeKey}`, readScope, Boolean(scope.model.trim()) && !scope.error)
  const readTokens = useCallback((signal: AbortSignal) => getAuthTokens('today', signal), [])
  const tokens = useReadSnapshot('catalog-token-options', readTokens, Boolean(scope.model.trim()) && !scope.error)
  const options = tokenOptions(tokens.data?.tokens || [], tokenSearchInvalid ? '' : tokenSearch, scope.tokenId)
  const missingToken = scope.tokenId && !options.some((item) => String(item.id) === scope.tokenId)
  const diagnostic = observation.data?.scope

  const finishOverride = (editedModel: string, message: string) => {
    setOverrideNotice(message)
    setEditingModel((current) => current === editedModel ? '' : current)
    list.refresh()
    if (scope.model === editedModel) observation.refresh()
  }

  useEffect(() => { setModelDraft(scope.error ? '' : scope.model); setModelError('') }, [scope.error, scope.model])

  const chooseFilter = (patch: ModelCatalogFilters) => { setPage(1); setFilters((current) => ({ ...current, ...patch })) }
  const chooseScope = (patch: Partial<ModelRouteScope>) => {
    if (scope.error) return
    navigate(modelRouteURL({ ...scope, ...patch }).replace('/routing?', '/model-catalog?'))
  }
  const submitModel = (event: React.FormEvent) => {
    event.preventDefault()
    if (!modelDraft.trim() || !validRouteText(modelDraft, 512)) { setModelError('请输入完整模型名，最多 512 字符且不含控制字符。'); return }
    chooseScope({ model: modelDraft })
  }
  const submitManualModel = (event: React.FormEvent) => {
    event.preventDefault()
    if (!manualModelDraft || manualModelDraft.trim() !== manualModelDraft || manualModelDraft.length > 512 || /[*?\u0000-\u001f\u007f]/.test(manualModelDraft)) {
      setManualModelError('请输入完整、精确的模型名；最多 512 字符，不支持通配符或控制字符。')
      return
    }
    setManualModelError('')
    setEditingModel(manualModelDraft)
  }

  return <div className="workspace-page model-facts-page">
    <PageHeader icon={BookOpen} title="模型资料" help={{ label: '模型资料', text: '这是模型参考资料，汇总变体、能力、来源时间和厂商参考价，不发起探测。是否在当前路由可用，请到“可用模型”和“连通测试”确认；目录资料不保证当前渠道支持所列能力。' }} actions={<>
      <button className="icon-button icon-button--surface" type="button" aria-label="刷新模型资料" title="重新读取本地快照" onClick={() => { list.refresh(); observation.refresh() }}><RefreshCw size={17} className={list.loading ? 'spin' : ''} /></button>
      <Link className="secondary-button" to="/routing">模型路由</Link>
    </>} />
    <ModelWorkspaceTabs current="reference" />
    <section className="model-facts-filters" aria-label="目录筛选">
      <div className="model-facts-filter-summary">
        <span className="heading-with-hint">当前匹配 <strong>{list.data?.total ?? '—'}</strong> 个模型<HelpTip label="模型资料来源与价格口径" text={`来源：${catalogSourceLabel(list.data?.catalog_source || '') || '未知'}。零参考价仅描述已知 token 价目；缓存写入、按次费用、站点倍率与实际账单需分别核对。`} /></span>
        <span>目录采集：{catalogTime(list.data?.catalog_fetched_at)}</span>
      </div>
      <form className="model-facts-search" onSubmit={(event) => { event.preventDefault(); if (!searchInvalid) chooseFilter({ search: searchDraft.trim() }) }}>
        <label>搜索模型或完整别名<input aria-label="搜索模型资料" value={searchDraft} aria-invalid={searchInvalid || undefined} aria-describedby={searchInvalid ? 'catalog-search-error' : undefined} onChange={(event) => setSearchDraft(boundedRouteText(event.target.value, 512))} placeholder="输入模型名或别名" /></label>
        <button className="secondary-button" type="submit" disabled={searchInvalid}>搜索</button>
        {searchInvalid && <small id="catalog-search-error" role="alert">搜索不能包含控制字符。</small>}
      </form>
      <label>供应商<select aria-label="供应商筛选" value={filters.provider || ''} onChange={(event) => chooseFilter({ provider: event.target.value })}><option value="">全部供应商</option>{list.data?.providers.map((provider) => <option key={provider} value={provider}>{provider}</option>)}</select></label>
      <label>能力<select aria-label="能力筛选" value={filters.capability || ''} onChange={(event) => chooseFilter({ capability: event.target.value })}><option value="">全部能力状态</option><option value="tools">已知工具调用</option><option value="structured_output">已知结构化输出</option><option value="reasoning">已知模型推理</option><option value="image">已知图像输入</option><option value="context">已知上下文</option></select></label>
      <label>价目<select aria-label="价格状态筛选" value={filters.pricing_status || ''} onChange={(event) => chooseFilter({ pricing_status: event.target.value })}><option value="">全部价格状态</option><option value="known">已知参考价</option><option value="unknown">价格未知</option><option value="stale">旧参考价</option><option value="conflict">来源冲突</option></select></label>
      <label>来源<select aria-label="来源筛选" value={filters.source || ''} onChange={(event) => chooseFilter({ source: event.target.value })}><option value="">全部来源</option>{['builtin', 'models.dev', 'channel_configuration', 'cliproxy_static', 'manual_override'].map((source) => <option key={source} value={source}>{catalogSourceLabel(source)}</option>)}</select></label>
      <label className="model-facts-zero"><input type="checkbox" checked={filters.free_only || false} onChange={(event) => chooseFilter({ free_only: event.target.checked })} />仅零参考 token 价</label>
      <form className="model-facts-manual-entry" onSubmit={submitManualModel}>
        <label>添加仅人工记录<input aria-label="新增人工模型名" value={manualModelDraft} onChange={(event) => { setManualModelDraft(boundedRouteText(event.target.value, 512)); setManualModelError('') }} placeholder="输入完整模型名" aria-invalid={Boolean(manualModelError) || undefined} /></label>
        <button className="secondary-button" type="submit">新增人工资料</button>
        {manualModelError && <small role="alert">{manualModelError}</small>}
      </form>
    </section>
    <section className="model-facts-observation" aria-label="模型可用性检查">
      <header><div className="heading-with-hint"><h2>模型可用性检查</h2><HelpTip label="模型可用性检查" text="选择完整模型名后，按客户端协议和令牌范围检查准入情况、候选数量与限制原因。目录记录不代表令牌权限或上游接受性。" /></div></header>
      {scope.error ? <p className="model-facts-alert" role="alert">{scope.error}<Link to="/model-catalog">重新选择</Link></p> : <>
        <form className="model-facts-scope-form" onSubmit={submitModel}>
          <label>模型名称<input aria-label="模型名称" value={modelDraft} onChange={(event) => { setModelDraft(boundedRouteText(event.target.value, 512)); setModelError('') }} placeholder="输入完整模型名，或从下方卡片选择" aria-invalid={Boolean(modelError) || undefined} aria-describedby={modelError ? 'catalog-model-error' : undefined} /></label>
          <label>客户端协议<select aria-label="检查客户端协议" value={scope.clientProtocol} onChange={(event) => chooseScope({ clientProtocol: event.target.value })}>{routeProtocols.map((item) => <option key={item.value} value={item.value}>{item.label}</option>)}</select></label>
          <label>使用令牌<select aria-label="检查所用令牌" value={scope.tokenId} onChange={(event) => chooseScope({ tokenId: event.target.value })}><option value="">全局管理员（不限令牌）</option>{missingToken && <option value={scope.tokenId}>所选令牌 #{scope.tokenId} 未载入</option>}{options.map((item) => <option key={item.id} value={String(item.id)}>#{item.id} · {item.description || '未命名令牌'}</option>)}</select></label>
          <button type="submit" className="secondary-button">检查可用性</button>
          {modelError && <small id="catalog-model-error" role="alert">{modelError}</small>}
        </form>
        {scope.model && <label className="model-facts-token-search">查找令牌<input aria-label="查找所用令牌" value={tokenSearch} onChange={(event) => setTokenSearch(boundedRouteText(event.target.value, 512))} placeholder="名称或 ID，预览最多 50 项" aria-invalid={tokenSearchInvalid || undefined} />{tokenSearchInvalid && <small role="alert">令牌搜索不能包含控制字符。</small>}</label>}
        {tokens.error && <p className="model-facts-alert" role="alert">令牌清单读取失败，当前选择保留。<button type="button" className="text-button" onClick={tokens.refresh}>重试令牌清单</button></p>}
        {scope.model && (observation.loading && !observation.data ? <LoadingState label="正在检查模型可用性" /> : observation.error && !observation.data ? <ErrorState message={observation.error} retry={observation.refresh} /> : diagnostic && <>
          {observation.stale && <p className="model-facts-alert" role="alert">可用性检查读取失败，保留上次结果：{observation.error}<button className="text-button" type="button" onClick={observation.refresh}>重试检查</button></p>}
          <div className="model-facts-scope-result" aria-label="模型可用性检查结果"><strong>{diagnostic.model}</strong><span>{diagnostic.token.scope === 'global' ? '全局管理员' : diagnostic.token.admission === 'allowed' ? '令牌准入允许' : diagnostic.token.admission === 'blocked' ? '令牌准入被阻断' : '令牌准入未知'}</span><span>{diagnostic.policy.candidate_count} 个候选，{diagnostic.policy.attemptable_count} 个当前可尝试</span><time dateTime={diagnostic.observed_at}>{catalogTime(diagnostic.observed_at)}</time><Link to={modelRouteURL(scope)}>查看完整路由</Link></div>
          {!!diagnostic.token.reasons.length && <ul className="model-facts-note">{diagnostic.token.reasons.map((reason, index) => <li key={index}>{reason.message}</li>)}</ul>}
          {!!diagnostic.warnings.length && <ul className="model-facts-note">{diagnostic.warnings.map((warning) => <li key={warning}>{routeWarningLabel(warning)}</li>)}</ul>}
        </>)}
      </>}
    </section>
    <section aria-label="模型资料清单" className="model-facts-results" aria-busy={list.loading}>
      {list.loading && !list.data ? <LoadingState label="读取模型资料目录" /> : list.error && !list.data ? <ErrorState message={list.error} retry={list.refresh} /> : list.data && <>
        {list.stale && <p className="model-facts-alert" role="alert">目录读取失败，保留当前范围的上次结果：{list.error}<button className="text-button" type="button" onClick={list.refresh}>重试目录</button></p>}
        {overrideNotice && <p className="model-facts-alert" role="status">{overrideNotice}</p>}
        {!list.data.items.length ? <div className="model-facts-empty"><EmptyState label="当前筛选没有模型资料" /><button className="secondary-button" type="button" onClick={() => { setFilters({}); setSearchDraft(''); setPage(1) }}>清除筛选</button></div> : <div className="model-facts-grid">{list.data.items.map((fact) => <ModelCatalogCard fact={fact} scope={scope} onEdit={setEditingModel} key={fact.model} />)}</div>}
        <Pagination label="模型资料分页" page={page} pageSize={PAGE_SIZE} total={list.data.total} onPage={setPage} />
      </>}
    </section>
    {editingModel && <ModelCatalogOverrideEditor key={editingModel} model={editingModel} close={() => setEditingModel('')} saved={(message) => finishOverride(editingModel, message)} />}
  </div>
}

export function ModelCatalogCard({ fact, scope, onEdit }: { fact: ModelCatalogFact; scope: ModelRouteScope; onEdit?: (model: string) => void }) {
  const route = catalogRouteLink(fact.model, scope)
  const summaryFields = [['工具调用', fact.capabilities.tools], ['结构化', fact.capabilities.structured_output], ['推理', fact.capabilities.reasoning]] as const
  const rawProvider = fact.provider.status === 'unknown' ? '' : fact.provider.value.trim()
  const providerName = rawProvider ? PROVIDER_LABELS[rawProvider.toLowerCase()] || rawProvider : ''
  const providerLabel = providerName ? `${providerName}${fact.provider.status === 'conflict' ? '（冲突）' : fact.provider.status === 'stale' ? '（旧值）' : ''}` : '供应商未知'
  const providerVendor = vendorMarkKey(rawProvider)
  const vendorKey = providerVendor === 'other' ? vendorMarkKey(fact.model) : providerVendor
  const canonicalDiffers = fact.canonical_model !== fact.model
  const identityTitle = [canonicalDiffers ? `统一名：${fact.canonical_model}` : '', fact.variant_family ? `系列：${fact.variant_family}` : ''].filter(Boolean).join(' · ')
  const observedAt = catalogTime(fact.pricing.observed_at)
  const compactObservedAt = observedAt === '时间未知' ? observedAt : observedAt.replace(/^\d{4}\//, '').replace(/:\d{2}$/, '')
  const [detailsOpen, setDetailsOpen] = useState(false)
  return <article className={`model-facts-card model-vendor--${vendorKey}`} data-model={fact.model}>
    <div className="model-facts-card-summary">
      <header className="model-facts-card-head">
        <span className="model-facts-vendor" aria-hidden="true" title={providerLabel}><VendorMark vendor={vendorKey} size={22} /></span>
        <div className="model-facts-heading">
          <h3 title={fact.model}>{fact.model}</h3>
          <div className="model-facts-provider" data-status={fact.provider.status} title={rawProvider && rawProvider !== providerName ? `${providerLabel} · ${rawProvider}` : providerLabel}>
            <span>{providerLabel}</span>
            {fact.override && <small className="model-facts-override-badge">人工覆盖 · r{fact.override.revision}</small>}
          </div>
        </div>
        <button className="model-facts-details-button" type="button" aria-label={`查看 ${fact.model} 的能力、价格与资料来源`} title="查看能力、价格与资料来源" onClick={() => setDetailsOpen(true)}><FileText size={15} aria-hidden="true" /></button>
      </header>
      <p className="model-facts-identity" title={identityTitle || undefined}>
        {canonicalDiffers && <span>统一名：{fact.canonical_model}</span>}
        {fact.variant_family && <span>系列：{fact.variant_family}</span>}
      </p>
      <dl className="model-facts-capabilities"><div><dt>上下文</dt><dd>{catalogCountLabel(fact.capabilities.context_tokens)}</dd></div>{summaryFields.map(([label, field]) => <div key={label}><dt>{label}</dt><dd data-status={field.status}>{catalogBooleanLabel(field)}</dd></div>)}</dl>
      <div className="model-facts-pricing" data-status={fact.pricing.status}>
        <div className="model-facts-pricing-head"><span>{fact.override?.fields.includes('pricing') ? '人工参考价' : '厂商参考价'} · USD / 百万 token</span><small title={`价目观察：${observedAt}`}>价目观察：{compactObservedAt}</small></div>
        <div className="model-facts-pricing-values"><span>输入<strong>{catalogPriceLabel(fact.pricing, 'input_price')}</strong></span><span>输出<strong>{catalogPriceLabel(fact.pricing, 'output_price')}</strong></span></div>
      </div>
      <footer>
        <span className="model-facts-channel-count">启用 / 已配置渠道：{fact.enabled_channels} / {fact.configured_channels}</span>
        <div className="model-facts-card-actions">{route && <a href={`#${route.replace('/routing?', '/model-catalog?')}`}>检查此模型</a>}{onEdit && <button type="button" className="text-button" onClick={() => onEdit(fact.model)}>编辑人工覆盖</button>}</div>
      </footer>
    </div>
    {detailsOpen && <Modal title="能力、价格与资料来源" id={fact.model} eyebrow="模型资料详情" close={() => setDetailsOpen(false)} wide><ModelCatalogEvidence fact={fact} scope={scope} /></Modal>}
  </article>
}

export function ModelCatalogEvidence({ fact, scope }: { fact: ModelCatalogFact; scope: ModelRouteScope }) {
  const route = catalogRouteLink(fact.model, scope)
  const booleanFields = [['工具调用', fact.capabilities.tools], ['结构化输出', fact.capabilities.structured_output], ['模型推理', fact.capabilities.reasoning]] as const
  return <div className="model-facts-evidence">
    <p>显式别名 {fact.alias_count} 个：{fact.aliases?.join('、') || '无预览'}{fact.alias_count > (fact.aliases?.length || 0) ? '（仅展示前 8 项，可搜索完整别名）' : ''}</p>
    <EvidenceList evidence={fact.sources} />
    <dl><div><dt>供应商</dt><dd><EvidenceList evidence={fact.provider.evidence} /></dd></div>
      <div><dt>输入模态</dt><dd>{modalityLabel(fact.capabilities.input_modalities)}<EvidenceList evidence={fact.capabilities.input_modalities.evidence} /></dd></div>
      <div><dt>输出模态</dt><dd>{modalityLabel(fact.capabilities.output_modalities)}<EvidenceList evidence={fact.capabilities.output_modalities.evidence} /></dd></div>
      <div><dt>上下文</dt><dd>{catalogCountLabel(fact.capabilities.context_tokens)}<EvidenceList evidence={fact.capabilities.context_tokens.evidence} /></dd></div>
      <div><dt>最大输出</dt><dd>{catalogCountLabel(fact.capabilities.max_output_tokens)}<EvidenceList evidence={fact.capabilities.max_output_tokens.evidence} /></dd></div>
      {[...booleanFields, ['转换器思考参数', fact.capabilities.translation_thinking] as const].map(([label, field]) => <div key={label}><dt>{label}</dt><dd>{catalogBooleanLabel(field)}<EvidenceList evidence={field.evidence} /></dd></div>)}
      {([['缓存读取', 'cache_read_price'], ['缓存写入', 'cache_write_price'], ['按次价格', 'per_call_price']] as const).map(([label, key]) => <div key={key}><dt>{label}</dt><dd>{catalogPriceLabel(fact.pricing, key)}{key === 'per_call_price' ? ' / 次' : ' / 百万 token'}</dd></div>)}
    </dl>
    {!!fact.pricing.tiers?.length && <div className="model-facts-tiers" aria-label="分档参考价">{fact.pricing.tiers.map((tier, index) => <p key={index}>输入边界 {tier.max_input_tokens || '无上限'}：输入 {tier.input_price}，输出 {tier.output_price}，缓存读取 {tier.cache_read_price ?? '未知'}（USD / 百万 token{fact.pricing.stale ? '，旧值' : ''}）</p>)}</div>}
    <EvidenceList evidence={fact.pricing.sources} />
    <p>模型推理与转换器思考参数分别记录；静态转换支持不能证明模型接受请求。人工覆盖仅补充参考资料，不改变路由或账单，也不鉴定上游模型身份；厂商参考价与站点价目、倍率及实际已记录金额分别核对。</p>
    {route && <a href={`#${route}`}>查看此模型路由</a>}
  </div>
}

const PROVIDER_LABELS: Record<string, string> = {
  openai: 'OpenAI',
  anthropic: 'Anthropic',
  google: 'Google',
  xai: 'xAI',
  deepseek: 'DeepSeek',
  alibaba: '通义千问',
  zai: '智谱',
  minimax: 'MiniMax',
  moonshotai: 'Kimi',
  xiaomi: '小米',
  mistral: 'Mistral',
  meta: 'Meta',
}

function modalityLabel(field: CatalogField<string[] | null>): string {
  if (field.status === 'conflict') return '来源冲突'
  if (field.status === 'unsupported') return '明确不支持'
  return ['known', 'stale'].includes(field.status) && field.value?.length ? `${field.value.join('、')}${field.status === 'stale' ? '（旧值）' : ''}` : '未知'
}

function EvidenceList({ evidence }: { evidence?: CatalogEvidence[] }) {
  return evidence?.length ? <ul className="model-facts-sources">{evidence.map((item, index) => <li key={index}>{catalogSourceLabel(item.source)} · {catalogTime(item.observed_at)}{item.stale ? ' · 旧值' : ''}{item.detail && <small>{item.detail}</small>}</li>)}</ul> : <small>来源未知</small>
}
