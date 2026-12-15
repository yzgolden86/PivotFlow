import { useCallback, useEffect, useState } from 'react'
import { FlaskConical, RotateCcw, Save, SlidersHorizontal } from 'lucide-react'
import { APIRequestError, deleteModelRoutePolicy, getModelRoutePolicy, saveModelRoutePolicy } from '../api'
import useReadSnapshot from '../components/useReadSnapshot'
import HelpTip from '../components/HelpTip'
import type { ModelRouteDiagnosticResponse, ModelRoutePolicyPreset } from '../types'
import {
  buildModelRoutePolicyRequest, parseModelRoutePolicyConflict, policyDraftFromView, policyExperimentTone,
  policyModeLabel, policyPresetLabel, policyShareLabel, policyStatusLabel, policyWeightSourceLabel,
} from './modelRoutePolicyPresentation'
import type { ModelRoutePolicyDraft } from './modelRoutePolicyPresentation'
import { ErrorState, formatMoney, LoadingState } from './shared'

const presetDescriptions: Record<ModelRoutePolicyPreset, string> = {
  balanced: '完全沿用启用 Key 数减冷却数，不增加偏好。',
  manual: '只把人工倍率乘入同层平滑轮询；未配置渠道保持 1×。',
  reliability: '达到样本门槛后按近期成功率降低低可靠渠道的同层权重。',
  latency: '达到首字样本门槛后降低平均首字较慢渠道的同层权重。',
  cost: '只比较已知本地参考价；未知价格保持 1×，不会当作免费。',
}

export default function ModelRoutePolicyPanel({ snapshot, onChanged }: {
  snapshot: ModelRouteDiagnosticResponse
  onChanged: () => void
}) {
  const canonical = snapshot.canonical_model
  const read = useCallback((signal: AbortSignal) => getModelRoutePolicy(canonical, signal), [canonical])
  const policy = useReadSnapshot(`model-route-policy:${canonical}`, read)
  const experiment = snapshot.policy.model_group_policy
  const candidates = snapshot.channels.filter((channel) => channel.candidate)
  const [editing, setEditing] = useState(false)
  const [draft, setDraft] = useState<ModelRoutePolicyDraft | null>(null)
  const [saving, setSaving] = useState(false)
  const [message, setMessage] = useState('')
  const [formError, setFormError] = useState('')
  const [conflictRevision, setConflictRevision] = useState('')
  const [deleting, setDeleting] = useState(false)

  useEffect(() => {
    setEditing(false)
    setDraft(null)
    setMessage('')
    setFormError('')
    setConflictRevision('')
  }, [canonical])

  useEffect(() => {
    if (!editing || !draft || !policy.data) return
    setDraft((current) => {
      if (!current) return current
      const weights = { ...current.weights }
      let changed = false
      for (const channel of candidates) {
        const key = String(channel.channel_id)
        if (weights[key] !== undefined) continue
        const configured = policy.data?.policy?.weights?.find((item) => item.channel_id === channel.channel_id)?.multiplier || 1
        weights[key] = String(configured)
        changed = true
      }
      return changed ? { ...current, weights } : current
    })
  }, [candidates, draft, editing, policy.data])

  const beginEdit = () => {
    if (!policy.data) return
    setDraft(policyDraftFromView(policy.data, snapshot.channels))
    setEditing(true)
    setMessage('')
    setFormError('')
    setConflictRevision('')
  }

  const updateDraft = <K extends keyof ModelRoutePolicyDraft>(key: K, value: ModelRoutePolicyDraft[K]) => {
    setDraft((current) => current ? { ...current, [key]: value } : current)
  }

  const refreshAfterConflict = (reason: unknown, fallback: string) => {
    const conflict = reason instanceof APIRequestError && reason.status === 409 ? parseModelRoutePolicyConflict(reason.data) : null
    if (conflict) {
      setConflictRevision(conflict.current_revision)
      setMessage('策略已在其他窗口更新。当前草稿已保留，正在读取最新 revision；核对后再保存。')
    } else if (!(reason instanceof APIRequestError) || reason.status >= 500) {
      setMessage(`${fallback} 当前草稿已保留，正在重新读取最新 revision；不会自动重发。`)
    } else {
      setFormError(reason instanceof Error ? reason.message : fallback)
    }
    policy.refresh()
  }

  const save = async (event: React.FormEvent) => {
    event.preventDefault()
    if (!policy.data || !draft || saving || policy.loading) return
    setFormError('')
    setMessage('')
    let request
    try {
      const editedIDs = Object.keys(draft.weights).map(Number).filter((value) => Number.isSafeInteger(value) && value > 0)
      request = buildModelRoutePolicyRequest(policy.data, draft, editedIDs)
    } catch (reason) {
      setFormError(reason instanceof Error ? reason.message : '请检查组策略草稿。')
      return
    }
    setSaving(true)
    try {
      await saveModelRoutePolicy(request)
      setEditing(false)
      setDraft(null)
      setConflictRevision('')
      setMessage(request.mode === 'enabled' ? '组策略已启用并热生效；只改变同层平滑轮询权重。' : '影子策略已保存；真实选路保持不变。')
      policy.refresh()
      onChanged()
    } catch (reason) {
      refreshAfterConflict(reason, '保存结果暂未确认。')
    } finally {
      setSaving(false)
    }
  }

  const restoreGlobal = async () => {
    if (!policy.data?.policy || deleting || policy.loading) return
    if (!window.confirm(`删除 ${policy.data.canonical_model} 的组路由实验并恢复全局策略？影子与启用偏好都会立即移除。`)) return
    setMessage('')
    setFormError('')
    setDeleting(true)
    try {
      await deleteModelRoutePolicy(policy.data.canonical_model, policy.data.revision)
      setEditing(false)
      setDraft(null)
      setConflictRevision('')
      setMessage('已删除该模型组的实验策略，立即恢复全局路由行为。')
      policy.refresh()
      onChanged()
    } catch (reason) {
      refreshAfterConflict(reason, '恢复全局策略的结果暂未确认。')
    } finally {
      setDeleting(false)
    }
  }

  return <section className="model-route-policy" aria-label="组路由实验">
    <header>
      <div>
        <span className="model-route-policy-kicker"><FlaskConical size={14} />组路由实验</span>
        <h2>{experiment.configured ? `${policyModeLabel(experiment.mode)} · ${policyPresetLabel(experiment.preset)}` : '跟随全局路由策略'}</h2>
      </div>
      <div className="model-route-policy-actions">
        {policy.data?.policy && <button className="text-button model-route-policy-danger" type="button" disabled={deleting || saving} onClick={() => void restoreGlobal()}><RotateCcw size={14} />{deleting ? '恢复中…' : '恢复全局策略'}</button>}
        {!editing && <button className="secondary-button" type="button" disabled={!policy.data || saving || deleting} onClick={beginEdit}><SlidersHorizontal size={15} />{policy.data?.policy ? '编辑策略' : '新建实验'}</button>}
      </div>
    </header>

    <div className={`model-route-policy-state is-${policyExperimentTone(experiment.status)}`}>
      <span>{policyStatusLabel(experiment.status)}</span>
      {experiment.configured ? <>
        <span>样本门槛 {experiment.min_samples}</span>
        <span>迟滞 {experiment.hysteresis_percent}%</span>
        <span>{experiment.applied_to_requests ? '正在影响真实选路' : '仅参考，不改变真实选路'}</span>
      </> : <span>没有保存按组实验；当前完全沿用全局 balanced/sticky 与健康排序。</span>}
      <HelpTip label="组路由实验边界" text="实验只改变同层平滑轮询倍率。基础权重仍是启用 Key 数减当前冷却数；优先级、冷却、令牌准入、Key/URL/RPM/并发检查和失败转移均不改变。影子不会推进轮询、占用容量或访问上游。" />
    </div>
    {experiment.summary.length > 0 && <ul className="model-route-policy-summary">{experiment.summary.map((text, index) => <li key={index}>{text}</li>)}</ul>}

    {policy.loading && !policy.data ? <LoadingState label="读取组策略与 revision" /> : policy.error && !policy.data ? <ErrorState message={policy.error} retry={policy.refresh} /> : policy.data && <>
      {policy.stale && <p className="model-route-alert" role="alert">策略快照读取失败，保留上次内容：{policy.error}<button className="text-button" type="button" onClick={policy.refresh}>重试策略</button></p>}
      {message && <p className="model-route-policy-message" role="status">{message}{conflictRevision && <code>当前 revision {conflictRevision.slice(0, 12)}…</code>}</p>}
      {formError && <p className="model-route-field-error" role="alert">{formError}</p>}

      {!editing && <PolicyComparison snapshot={snapshot} />}
      {editing && draft && <form className="model-route-policy-form" onSubmit={(event) => void save(event)}>
        <div className="model-route-policy-fields">
          <label>生效模式<select aria-label="策略生效模式" value={draft.mode} onChange={(event) => updateDraft('mode', event.target.value as ModelRoutePolicyDraft['mode'])}><option value="shadow">shadow · 影子对照</option><option value="enabled">enabled · 启用选路</option></select><small>{draft.mode === 'enabled' ? '启用后会立即改变匹配模型组的同层首选分布。' : '默认安全模式：只计算参考，不改变真实流量。'}</small></label>
          <label>预设<select aria-label="策略预设" value={draft.preset} onChange={(event) => updateDraft('preset', event.target.value as ModelRoutePolicyPreset)}>{(Object.keys(presetDescriptions) as ModelRoutePolicyPreset[]).map((preset) => <option value={preset} key={preset}>{policyPresetLabel(preset)}</option>)}</select><small>{presetDescriptions[draft.preset]}</small></label>
          <label>样本门槛<input type="number" min="1" max="10000" step="1" aria-label="策略样本门槛" value={draft.minSamples} onChange={(event) => updateDraft('minSamples', event.target.value)} /><small>可靠性看健康样本；延迟看首字样本。低于门槛的渠道保持基础权重。</small></label>
          <label>迟滞阈值 %<input type="number" min="0" max="90" step="0.1" aria-label="策略迟滞阈值" value={draft.hysteresisPercent} onChange={(event) => updateDraft('hysteresisPercent', event.target.value)} /><small>与最佳候选差异不超过此比例时保持高倍率，避免快照抖动。</small></label>
        </div>
        {draft.preset === 'manual' && <div className="model-route-policy-manual">
          <div><strong>当前页候选渠道倍率</strong><span>1–20×；未显示渠道沿用已保存倍率。基础 Key 容量不会被覆盖。</span></div>
          {candidates.length ? <div className="model-route-policy-weight-grid">{candidates.map((channel) => <label key={channel.channel_id}><span>{channel.channel_name}<small>#{channel.channel_id} · 基础 {channel.policy_experiment?.baseline_weight ?? channel.routing_weight}</small></span><input type="number" min="1" max="20" step="1" aria-label={`${channel.channel_name} 人工倍率`} value={draft.weights[String(channel.channel_id)] ?? '1'} onChange={(event) => updateDraft('weights', { ...draft.weights, [String(channel.channel_id)]: event.target.value })} /></label>)}</div> : <p className="model-route-hint">当前页没有候选渠道；人工倍率仍可保存，但只对之后命中的同组候选生效。</p>}
        </div>}
        <footer className="model-route-policy-form-actions">
          <span>Revision {policy.data.revision.slice(0, 12)}… · 保存使用 revision CAS</span>
          <div><button className="secondary-button" type="button" disabled={saving} onClick={() => { setEditing(false); setDraft(null); setFormError('') }}>取消</button><button className="primary-button" type="submit" disabled={saving || policy.loading || Boolean(policy.error)}><Save size={15} />{saving ? '保存中…' : '保存组策略'}</button></div>
        </footer>
      </form>}
    </>}
  </section>
}

function PolicyComparison({ snapshot }: { snapshot: ModelRouteDiagnosticResponse }) {
  const rows = snapshot.channels.filter((channel) => channel.policy_experiment)
  if (!rows.length) return <p className="model-route-hint">当前页没有可展示的组策略权重对照。</p>
  const applied = snapshot.policy.model_group_policy.applied_to_requests
  return <div className="model-route-policy-comparison" role="table" aria-label="组策略权重对照">
    <div className="model-route-policy-comparison-head" role="row"><span role="columnheader">渠道</span><span role="columnheader">基础 → {applied ? '生效' : '策略参考'}</span><span role="columnheader">倍率</span><span role="columnheader">同层占比</span><span role="columnheader">依据</span></div>
    {rows.map((channel) => {
      const item = channel.policy_experiment!
      return <div className={`model-route-policy-comparison-row is-${item.status}`} role="row" data-channel-id={channel.channel_id} key={channel.channel_id}>
        <span role="cell" data-label="渠道"><strong>{channel.channel_name}</strong><small>#{channel.channel_id}{channel.candidate ? '' : ' · 非候选'}</small></span>
        <span role="cell" data-label="基础 → 策略后"><strong>{item.baseline_weight} → {item.effective_weight}</strong><small>真实权重 {channel.routing_weight}</small></span>
        <span role="cell" data-label="倍率"><strong>{item.weight_multiplier}×</strong><small>{policyStatusLabel(item.status)}</small></span>
        <span role="cell" data-label="同层占比"><strong>{policyShareLabel(item.effective_share)}</strong><small>基线 {policyShareLabel(item.baseline_share)}</small></span>
        <span role="cell" data-label="依据"><span>{policyWeightSourceLabel(item)}</span>{item.reference_cost_usd !== undefined && <small>参考价 {formatMoney(item.reference_cost_usd)}</small>}{item.cheapest_known_cost_usd !== undefined && <small>组内已知最低 {formatMoney(item.cheapest_known_cost_usd)}</small>}</span>
      </div>
    })}
  </div>
}
