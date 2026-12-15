import { useCallback, useEffect, useRef, useState } from 'react'
import { APIRequestError, getModelCatalogOverride, saveModelCatalogOverride } from '../api'
import useReadSnapshot from '../components/useReadSnapshot'
import type { CatalogOverrideField, CatalogOverrideFields, CatalogOverridePricing } from '../types'
import { Modal } from './siteShared'
import { catalogOverrideNumber, catalogOverrideRequest, mergeCatalogOverrideDraft } from './modelCatalogOverrides'
import type { CatalogOverrideDraft, CatalogOverrideDraftKey } from './modelCatalogOverrides'
import { catalogTime } from './modelCatalogPresentation'
import { ErrorState, LoadingState } from './shared'

const booleanOverrides = [
  ['工具调用', 'tools'], ['结构化输出', 'structured_output'], ['模型推理', 'reasoning'],
] as const
const modalityOptions = ['text', 'image', 'audio', 'video', 'pdf']

export default function ModelCatalogOverrideEditor({ model, close, saved }: { model: string; close: () => void; saved: (message: string) => void }) {
  const read = useCallback((signal: AbortSignal) => getModelCatalogOverride(model, signal), [model])
  const snapshot = useReadSnapshot(`model-catalog-override:${model}`, read)
  const [revision, setRevision] = useState(0)
  const [fields, setFields] = useState<CatalogOverrideFields>({})
  const [note, setNote] = useState('')
  const [initialized, setInitialized] = useState(false)
  const [saving, setSaving] = useState(false)
  const [refreshRequired, setRefreshRequired] = useState(false)
  const [message, setMessage] = useState('')
  const [formError, setFormError] = useState('')
  const mounted = useRef(true)
  const saveController = useRef<AbortController | null>(null)
  const baseline = useRef<CatalogOverrideDraft | null>(null)
  const localDraft = useRef<CatalogOverrideDraft>({ fields, note })
  localDraft.current = { fields, note }
  const [reconciliation, setReconciliation] = useState<{ latest: CatalogOverrideDraft; remoteChanges: CatalogOverrideDraftKey[]; conflicts: CatalogOverrideDraftKey[] } | null>(null)

  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
      saveController.current?.abort()
    }
  }, [])

  useEffect(() => {
    if (!snapshot.data || snapshot.loading || snapshot.error) return
    setRevision(snapshot.data.revision)
    const latest = { fields: snapshot.data.fields, note: snapshot.data.note || '' }
    if (!baseline.current) {
      setFields(snapshot.data.fields)
      setNote(snapshot.data.note || '')
      setInitialized(true)
    } else {
      const merged = mergeCatalogOverrideDraft(baseline.current, localDraft.current, latest)
      setFields(merged.fields)
      setNote(merged.note)
      setReconciliation((current) => {
        const pending = (current?.conflicts || []).filter((key) => overrideDraftValue(localDraft.current, key) !== overrideDraftValue(latest, key))
        return { latest, remoteChanges: [...new Set([...(current?.remoteChanges || []), ...merged.remoteChanges])], conflicts: [...new Set([...pending, ...merged.conflicts])] }
      })
    }
    baseline.current = latest
    setRefreshRequired(false)
  }, [snapshot.data, snapshot.loading, snapshot.error])

  const refreshLatest = () => {
    setRefreshRequired(true)
    snapshot.refresh()
  }

  const save = async (nextFields: CatalogOverrideFields) => {
    if (!snapshot.data || saving || snapshot.loading || snapshot.error || refreshRequired || !initialized || reconciliation?.conflicts.length) return
    setFormError('')
    let request
    try {
      validateCatalogOverrideFields(nextFields)
      request = catalogOverrideRequest(model, revision, nextFields, note)
    } catch (reason) {
      setFormError(reason instanceof Error ? reason.message : '请检查人工覆盖内容。')
      return
    }
    setSaving(true)
    const controller = new AbortController()
    saveController.current = controller
    const timeout = window.setTimeout(() => controller.abort(), 15_000)
    try {
      const result = await saveModelCatalogOverride(request, controller.signal)
      if (mounted.current) saved(result.replica_degraded ? '人工覆盖已保存；本地只读缓存同步失败，页面已重新读取主数据。' : '人工覆盖已保存。')
    } catch (reason) {
      if (!mounted.current) return
      if (reason instanceof APIRequestError && reason.status === 409) {
        setMessage('记录已被其他编辑更新。正在读取并合并最新字段；无关修改会保留，同字段冲突需逐项选择。')
        refreshLatest()
      } else if (reason instanceof APIRequestError && reason.status === 503) {
        setMessage('保存结果暂不确定。已重新读取主数据；未自动重发，请核对当前 revision 后再决定是否保存。')
        refreshLatest()
      } else if (!(reason instanceof APIRequestError) || reason.status >= 500) {
        setMessage('保存结果可能尚未确认。已重新读取当前 revision；未自动重发，请核对后再决定是否保存。')
        refreshLatest()
      } else {
        setFormError(reason instanceof Error ? reason.message : '保存失败，草稿已保留。')
      }
    } finally {
      window.clearTimeout(timeout)
      if (saveController.current === controller) saveController.current = null
      if (mounted.current) setSaving(false)
    }
  }

  const clear = () => { void save({}) }
  const resolveConflict = (key: CatalogOverrideDraftKey, useLatest: boolean) => {
    if (!reconciliation) return
    if (useLatest) {
      if (key === 'note') setNote(reconciliation.latest.note)
      else setFields((current) => {
        const next = { ...current }
        if (reconciliation.latest.fields[key] === undefined) delete next[key]
        else Object.assign(next, { [key]: reconciliation.latest.fields[key] })
        return next
      })
    }
    setReconciliation((current) => current ? { ...current, conflicts: current.conflicts.filter((item) => item !== key) } : null)
  }
  const updateField = <K extends keyof CatalogOverrideFields>(key: K, value: CatalogOverrideFields[K] | undefined) => {
    setFields((current) => {
      const next = { ...current }
      if (value === undefined) delete next[key]
      else next[key] = value
      return next
    })
  }
  const numberField = (label: string, key: 'context_tokens' | 'max_output_tokens') => {
    const current = fields[key]
    return <label key={key}>{label}<select aria-label={`${label}覆盖状态`} value={current?.status || 'inherit'} onChange={(event) => {
      const status = event.target.value
      if (status === 'inherit') updateField(key, undefined)
      else if (status === 'unknown') updateField(key, { status: 'unknown', value: 0 })
      else updateField(key, { status: 'known', value: current?.value || 1 })
    }}><option value="inherit">沿用现有来源</option><option value="unknown">明确未知</option><option value="known">设置已知值</option></select>{current?.status === 'known' && <input type="number" min="1" step="1" value={current.value} aria-label={`${label}数值`} onChange={(event) => updateField(key, { status: 'known', value: positiveInteger(event.target.value) ?? 0 })} />}</label>
  }
  const modalityField = (label: string, key: 'input_modalities' | 'output_modalities') => {
    const current = fields[key]
    return <label key={key}>{label}<select aria-label={`${label}覆盖状态`} value={!current ? 'inherit' : current.status} onChange={(event) => {
      const status = event.target.value
      if (status === 'inherit') updateField(key, undefined)
      else if (status === 'unknown') updateField(key, { status: 'unknown', value: [] })
      else if (status === 'unsupported') updateField(key, { status: 'unsupported', value: [] })
      else updateField(key, { status: 'known', value: Array.isArray(current?.value) && current.value.length ? current.value : ['text'] })
    }}><option value="inherit">沿用现有来源</option><option value="unknown">明确未知</option><option value="unsupported">明确不支持</option><option value="known">选择已知模态</option></select>{current?.status === 'known' && <select multiple aria-label={`${label}模态`} value={current.value} onChange={(event) => updateField(key, { status: 'known', value: Array.from(event.target.selectedOptions, (option) => option.value) })}>{modalityOptions.map((item) => <option value={item} key={item}>{item}</option>)}</select>}</label>
  }
  const pricing = fields.pricing
  const setPricing = (value: CatalogOverridePricing | undefined) => updateField('pricing', value)

  return <Modal title="模型资料人工覆盖" id={model} close={close} closeDisabled={saving} wide eyebrow="仅补充参考资料，不更改调用权限或计费，也不鉴定模型身份">
    {snapshot.loading && !snapshot.data ? <LoadingState label="读取当前覆盖与 revision" /> : snapshot.error && !snapshot.data ? <ErrorState message={snapshot.error} retry={refreshLatest} /> : snapshot.data && <form className="catalog-override-form" onSubmit={(event) => { event.preventDefault(); void save(fields) }}>
      <div className="catalog-override-meta"><strong>Revision {revision}</strong><span>最近更新：{catalogTime(snapshot.data.updated_at)}</span>{snapshot.data.note && <span>说明：{snapshot.data.note}</span>}</div>
      {message && <p className="model-facts-alert" role="status">{message}<button type="button" className="text-button" onClick={refreshLatest}>重新读取</button></p>}
      {reconciliation && <section className="catalog-override-reconciliation" aria-label="核对最新资料" role="region">
        <h3>核对最新资料</h3><p>未编辑字段已合并其他窗口的修改。保存前请确认下列差异；同字段冲突必须明确选择。</p>
        {reconciliation.remoteChanges.length ? <ul>{reconciliation.remoteChanges.map((key) => <li key={key}>
          <strong>{overrideFieldLabels[key]}</strong>
          <div>最新值：<code>{overrideDraftValue(reconciliation.latest, key)}</code></div>
          <div>待保存草稿：<code>{overrideDraftValue({ fields, note }, key)}</code></div>
          {reconciliation.conflicts.includes(key) && <div className="catalog-override-conflict-actions"><button type="button" className="secondary-button" onClick={() => resolveConflict(key, true)}>使用最新{overrideFieldLabels[key]}</button><button type="button" className="secondary-button" onClick={() => resolveConflict(key, false)}>保留我的{overrideFieldLabels[key]}</button></div>}
        </li>)}</ul> : <p>最新字段与原基线一致，草稿已保留。</p>}
        {!!reconciliation.conflicts.length && <p role="alert">还有 {reconciliation.conflicts.length} 项同字段冲突待选择，暂不能保存。</p>}
      </section>}
      {refreshRequired && snapshot.error && <p className="model-facts-alert" role="alert">当前版本尚未确认：{snapshot.error} 请重新读取成功后再保存。</p>}
      <fieldset><legend>供应商与能力</legend>
        <OverrideTextField label="供应商" field={fields.provider} onChange={(value) => updateField('provider', value)} />
        {numberField('上下文 token 上限', 'context_tokens')}
        {numberField('最大输出 token', 'max_output_tokens')}
        {modalityField('输入模态', 'input_modalities')}
        {modalityField('输出模态', 'output_modalities')}
        {booleanOverrides.map(([label, key]) => <OverrideBooleanField key={key} label={label} field={fields[key]} onChange={(value) => updateField(key, value)} />)}
      </fieldset>
      <fieldset><legend>整块厂商参考价（USD / 百万 token）</legend>
        <label>价格覆盖状态<select aria-label="价格覆盖状态" value={pricing ? pricing.status : 'inherit'} onChange={(event) => {
          if (event.target.value === 'inherit') setPricing(undefined)
          else if (event.target.value === 'unknown') setPricing({ status: 'unknown', kind: 'unknown' })
          else setPricing({ status: 'known', kind: 'token', currency: 'USD' })
        }}><option value="inherit">沿用现有来源</option><option value="unknown">明确未知（整块价格）</option><option value="known">设置人工参考价</option></select></label>
        {pricing?.status === 'known' && <>
          <label>价格类型<select aria-label="参考价类型" value={pricing.kind || 'token'} onChange={(event) => {
            const kind = event.target.value as CatalogOverridePricing['kind']
            if (kind === 'call') setPricing({ ...pricing, kind, input_price: undefined, output_price: undefined, cache_read_price: undefined, cache_write_price: undefined, tiers: undefined })
            else if (kind === 'token') setPricing({ ...pricing, kind, per_call_price: undefined })
            else setPricing({ ...pricing, kind })
          }}><option value="token">按 token</option><option value="call">按次</option><option value="mixed">按 token + 按次</option></select></label>
          {pricing.kind !== 'call' && <>
            <PriceInput label="输入参考价" field="input_price" pricing={pricing} onChange={setPricing} />
            <PriceInput label="输出参考价" field="output_price" pricing={pricing} onChange={setPricing} />
            <PriceInput label="缓存读取参考价（可选）" field="cache_read_price" pricing={pricing} onChange={setPricing} />
            <PriceInput label="缓存写入参考价（可选）" field="cache_write_price" pricing={pricing} onChange={setPricing} />
          </>}
          {pricing.kind !== 'token' && <PriceInput label="每次参考价" field="per_call_price" pricing={pricing} onChange={setPricing} />}
          {pricing.kind !== 'call' && <div className="catalog-override-tier-list"><h3>Token 分档参考价</h3>{(pricing.tiers || []).map((tier, index) => <div className="catalog-override-tier" key={index}><label>最大输入 token<input type="number" min="1" step="1" value={tier.max_input_tokens} onChange={(event) => setPricing({ ...pricing, tiers: updateCatalogOverrideTier(pricing, index, { max_input_tokens: positiveInteger(event.target.value) ?? 0 }) })} /></label><PriceInput label={`第 ${index + 1} 档输入价`} field="input_price" pricing={{ ...pricing, input_price: tier.input_price }} onChange={(next) => setPricing({ ...pricing, tiers: updateCatalogOverrideTier(pricing, index, { input_price: next.input_price }) })} /><PriceInput label={`第 ${index + 1} 档输出价`} field="output_price" pricing={{ ...pricing, output_price: tier.output_price }} onChange={(next) => setPricing({ ...pricing, tiers: updateCatalogOverrideTier(pricing, index, { output_price: next.output_price }) })} /><PriceInput label={`第 ${index + 1} 档缓存读取价`} field="cache_read_price" pricing={{ ...pricing, cache_read_price: tier.cache_read_price }} onChange={(next) => setPricing({ ...pricing, tiers: updateCatalogOverrideTier(pricing, index, { cache_read_price: next.cache_read_price }) })} /><button className="text-button" type="button" onClick={() => setPricing({ ...pricing, tiers: (pricing.tiers || []).filter((_, tierIndex) => tierIndex !== index) })}>移除分档</button></div>)}{(pricing.tiers || []).length < 20 && <button className="secondary-button" type="button" onClick={() => setPricing({ ...pricing, tiers: [...(pricing.tiers || []), { max_input_tokens: 1 }] })}>添加价格分档</button>}</div>}
          <p className="model-facts-note">保存已知价格前，按价格类型填写所有必需数值。0 是明确的零参考价；不会改写请求结算。</p>
        </>}
      </fieldset>
      <label>人工说明（最多 1024 字节）<input maxLength={1024} value={note} onChange={(event) => setNote(event.target.value)} /></label>
      {snapshot.data.history.length > 0 && <details className="catalog-override-history"><summary>最近变更记录（最多 10 条）</summary><ol>{snapshot.data.history.slice().reverse().map((entry) => <li key={entry.revision}><strong>Revision {entry.revision}</strong> · {catalogTime(entry.updated_at)}{entry.note ? ` · ${entry.note}` : ' · 无说明'}<details><summary>查看当时字段（可手动恢复）</summary><pre>{JSON.stringify(entry.previous, null, 2)}</pre></details></li>)}</ol></details>}
      {formError && <p className="model-facts-alert" role="alert">{formError}</p>}
      <footer><button className="secondary-button" type="button" disabled={saving || snapshot.loading || refreshRequired || snapshot.error !== '' || Boolean(reconciliation?.conflicts.length) || revision === 0 || Object.keys(fields).length === 0} onClick={clear}>撤销覆盖并恢复来源</button><button className="secondary-button" type="button" disabled={saving} onClick={close}>取消</button><button className="primary-button" type="submit" disabled={saving || snapshot.loading || snapshot.error !== '' || refreshRequired || !initialized || Boolean(reconciliation?.conflicts.length)}>{saving ? '保存中…' : '保存人工覆盖'}</button></footer>
    </form>}
  </Modal>
}

const overrideFieldLabels: Record<CatalogOverrideDraftKey, string> = { provider: '供应商', input_modalities: '输入模态', output_modalities: '输出模态', context_tokens: '上下文上限', max_output_tokens: '最大输出', tools: '工具调用', structured_output: '结构化输出', reasoning: '模型推理', pricing: '参考价格', note: '说明' }

function overrideDraftValue(draft: CatalogOverrideDraft, key: CatalogOverrideDraftKey): string {
  if (key === 'note') return draft.note || '无说明'
  const field = draft.fields[key]
  if (!field) return '沿用现有来源'
  if (field.status === 'unknown') return '明确未知'
  if (field.status === 'unsupported') return '明确不支持'
  return JSON.stringify('value' in field ? field.value : field)
}

function OverrideTextField({ label, field, onChange }: { label: string; field?: CatalogOverrideField<string>; onChange: (value: CatalogOverrideField<string> | undefined) => void }) {
  return <label>{label}<select aria-label={`${label}覆盖状态`} value={field?.status || 'inherit'} onChange={(event) => {
    if (event.target.value === 'inherit') onChange(undefined)
    else if (event.target.value === 'unknown') onChange({ status: 'unknown', value: '' })
    else onChange({ status: 'known', value: field?.value || '' })
  }}><option value="inherit">沿用现有来源</option><option value="unknown">明确未知</option><option value="known">设置已知值</option></select>{field?.status === 'known' && <input aria-label={`${label}名称`} maxLength={128} value={field.value} onChange={(event) => onChange({ status: 'known', value: event.target.value })} />}</label>
}

function OverrideBooleanField({ label, field, onChange }: { label: string; field?: CatalogOverrideField<boolean>; onChange: (value: CatalogOverrideField<boolean> | undefined) => void }) {
  return <label>{label}<select aria-label={`${label}覆盖状态`} value={field?.status || 'inherit'} onChange={(event) => {
    const status = event.target.value
    if (status === 'inherit') onChange(undefined)
    else if (status === 'unknown') onChange({ status: 'unknown', value: false })
    else if (status === 'unsupported') onChange({ status: 'unsupported', value: false })
    else onChange({ status: 'known', value: true })
  }}><option value="inherit">沿用现有来源</option><option value="unknown">明确未知</option><option value="known">已知支持</option><option value="unsupported">明确不支持</option></select></label>
}

function PriceInput({ label, field, pricing, onChange }: { label: string; field: 'input_price' | 'output_price' | 'cache_read_price' | 'cache_write_price' | 'per_call_price'; pricing: CatalogOverridePricing; onChange: (pricing: CatalogOverridePricing) => void }) {
  return <label>{label}<input type="number" min="0" step="any" aria-label={label} value={pricing[field] ?? ''} onChange={(event) => {
    try { onChange({ ...pricing, [field]: catalogOverrideNumber(event.target.value) }) }
    catch { onChange({ ...pricing, [field]: undefined }) }
  }} /></label>
}

function positiveInteger(value: string): number | undefined {
  if (!value.trim()) return undefined
  const number = Number(value)
  return Number.isSafeInteger(number) && number > 0 ? number : undefined
}

function updateCatalogOverrideTier(pricing: CatalogOverridePricing, index: number, patch: Partial<NonNullable<CatalogOverridePricing['tiers']>[number]>) {
  return (pricing.tiers || []).map((tier, tierIndex) => tierIndex === index ? { ...tier, ...patch } : tier)
}

function validateCatalogOverrideFields(fields: CatalogOverrideFields) {
  for (const key of ['context_tokens', 'max_output_tokens'] as const) {
    const field = fields[key]
    if (field?.status === 'known' && (!Number.isSafeInteger(field.value) || field.value <= 0)) throw new Error(`${key === 'context_tokens' ? '上下文上限' : '最大输出'}必须是正安全整数`)
  }
  if (fields.provider?.status === 'known' && (!fields.provider.value.trim() || fields.provider.value.length > 128 || /[\u0000-\u001f\u007f]/.test(fields.provider.value))) throw new Error('供应商须为 1–128 字且不能包含控制字符')
  for (const [label, field] of [['输入模态', fields.input_modalities], ['输出模态', fields.output_modalities]] as const) {
    if (field?.status === 'known' && (field.value.length === 0 || field.value.length > 5 || field.value.some((item) => !modalityOptions.includes(item)) || new Set(field.value).size !== field.value.length)) throw new Error(`${label}必须选择有效且不重复的模态`)
  }
  const pricing = fields.pricing
  if (!pricing || pricing.status !== 'known') return
  if (!['token', 'call', 'mixed'].includes(pricing.kind || '') || pricing.currency !== 'USD') throw new Error('参考价类型或币种无效')
  for (const key of ['input_price', 'output_price', 'cache_read_price', 'cache_write_price', 'per_call_price'] as const) {
    const value = pricing[key]
    if (value !== undefined && (!Number.isFinite(value) || value < 0)) throw new Error('参考价必须是有限且不小于零的数字')
  }
  if ((pricing.kind === 'token' || pricing.kind === 'mixed') && (pricing.input_price === undefined || pricing.output_price === undefined)) throw new Error('按 token 计价必须填写输入和输出价格')
  if ((pricing.kind === 'call' || pricing.kind === 'mixed') && pricing.per_call_price === undefined) throw new Error('按次计价必须填写每次价格')
  if (pricing.kind === 'call' && (pricing.input_price !== undefined || pricing.output_price !== undefined || pricing.cache_read_price !== undefined || pricing.cache_write_price !== undefined || (pricing.tiers || []).length > 0)) throw new Error('按次价格不能同时包含 token 价目')
  if (pricing.kind === 'token' && pricing.per_call_price !== undefined) throw new Error('按 token 价格不能同时包含按次费用')
  if ((pricing.tiers || []).length > 20) throw new Error('价格分档最多 20 项')
  let previous = 0
  for (const tier of pricing.tiers || []) {
    if (!Number.isSafeInteger(tier.max_input_tokens) || tier.max_input_tokens <= previous || tier.input_price === undefined || tier.output_price === undefined || !Number.isFinite(tier.input_price) || tier.input_price < 0 || !Number.isFinite(tier.output_price) || tier.output_price < 0 || (tier.cache_read_price !== undefined && (!Number.isFinite(tier.cache_read_price) || tier.cache_read_price < 0))) throw new Error('价格分档边界必须升序，且所有必需价格都要填写有效的非负数字')
    previous = tier.max_input_tokens
  }
}
