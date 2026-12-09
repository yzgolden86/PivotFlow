import { useCallback, useEffect, useId, useRef, useState } from 'react'
import { RefreshCw, ShieldCheck, AlertCircle } from 'lucide-react'
import { apiMutation, apiRequest, invalidateChannels } from '../api'
import useReadSnapshot from '../components/useReadSnapshot'
import useFocusLayer from '../components/useFocusLayer'
import { oauthRecovery, oauthRecoveryCopy, oauthRecoveryFailure, parseOAuthRecovery, type OAuthRecovery } from './channelOAuthRecovery'
import './channelOAuthRecovery.css'

export default function ChannelOAuthRecoveryPanel({ channelId, authType, disabled = false, onBusy, onSettled }: { channelId: number; authType: string; disabled?: boolean; onBusy?: (busy: boolean) => void; onSettled?: (signal: AbortSignal) => Promise<void> }) {
  const titleId = useId()
  const read = useCallback(async (signal: AbortSignal) => parseOAuthRecovery(await apiRequest<unknown>(`/admin/channels/${channelId}/oauth-recovery`, signal)), [channelId])
  const observation = useReadSnapshot(`oauth-recovery:${channelId}:${authType}`, read)
  const [local, setLocal] = useState<OAuthRecovery>()
  const [notice, setNotice] = useState('')
  const [confirm, setConfirm] = useState(false)
  const [busy, setBusy] = useState(false)
  const trigger = useRef<HTMLButtonElement>(null)
  const confirmation = useRef<HTMLDivElement>(null)
  useFocusLayer(confirmation, { open: confirm, modal: false, tabThrough: true,
    close: () => { setConfirm(false); trigger.current?.focus() }, returnFocus: () => trigger.current })
  const sequence = useRef(0)
  const active = useRef<{ controller: AbortController; timer: number } | null>(null)
  useEffect(() => () => {
    sequence.current++
    if (active.current) { window.clearTimeout(active.current.timer); active.current.controller.abort(); active.current = null }
  }, [channelId, authType])
  const current = local ?? (observation.error ? oauthRecovery('unavailable') : observation.data)
  const state = current ?? oauthRecovery('unavailable')
  const copy = oauthRecoveryCopy[state.kind]
  const waiting = observation.loading || busy
  const cancelConfirmation = () => { setConfirm(false); trigger.current?.focus() }
  const reread = () => {
    if (active.current) return
    setConfirm(false); setLocal(undefined); setNotice(''); observation.refresh()
  }
  const start = async (recoverOnly: boolean) => {
    if (active.current || disabled || observation.loading || (recoverOnly ? !state.canRecover : !state.canRefresh)) return
    setConfirm(false); setBusy(true); onBusy?.(true); setNotice('')
    const generation = ++sequence.current
    const controller = new AbortController()
    const timer = window.setTimeout(() => {
      controller.abort()
      if (generation !== sequence.current) return
      active.current = null; setBusy(false); onBusy?.(false); setLocal(oauthRecovery('unknown'))
      setNotice('等待已结束，结果尚未确认。请重新读取状态，再决定下一步。')
    }, 120_000)
    active.current = { controller, timer }
    try {
      const provider = authType === 'antigravity_oauth' ? 'antigravity' : 'codex'
      // Discard the authenticated legacy credential payload; this panel uses
      // only the acknowledged outcome and never keeps token material.
      await apiMutation<unknown>(`/admin/channels/${channelId}/${provider}-credential/refresh`, { recover_only: recoverOnly }, 'POST', controller.signal)
      if (controller.signal.aborted || generation !== sequence.current) return
      invalidateChannels(); setLocal(oauthRecovery('ready'))
      setNotice(recoverOnly ? '恢复完成，凭证与附属信息已确认保存。' : '凭证已保存，附属信息已核对。')
    } catch (reason) {
      if (!controller.signal.aborted && generation === sequence.current) {
        const failure = oauthRecoveryFailure(reason)
        if (failure.saved) invalidateChannels()
        setLocal(failure)
      }
    } finally {
      if (generation === sequence.current && !controller.signal.aborted) {
        try { await onSettled?.(controller.signal) } catch { /* Parent retains its explicit configuration-recheck gate. */ }
      }
      window.clearTimeout(timer)
      if (generation === sequence.current && !controller.signal.aborted) { active.current = null; setBusy(false); onBusy?.(false) }
    }
  }
  return <section className="oauth-recovery-panel" role="region" aria-labelledby={titleId} aria-busy={waiting}>
    <header><div className="oauth-recovery-heading"><ShieldCheck size={18} aria-hidden="true" /><h3 id={titleId}>OAuth 凭证</h3></div><span className={`oauth-recovery-badge oauth-recovery-badge--${state.kind}`}>{busy ? '处理中' : observation.loading ? '核对中' : state.saved ? '已保存' : '待核对'}</span></header>
    <div className="oauth-recovery-state" role="status" aria-live="polite"><strong>{busy ? '正在处理凭证，请稍候' : observation.loading ? '正在读取恢复状态' : copy.title}</strong><p>{busy ? '可关闭面板稍后重新读取状态；已返回的新凭证会继续保存。' : observation.loading ? '正在核对渠道当前的凭证状态。' : notice || copy.detail}</p></div>
    <div className="oauth-recovery-actions"><button ref={trigger} className="secondary-button" type="button" onClick={() => setConfirm(true)} disabled={waiting || disabled || !state.canRefresh} aria-expanded={confirm}><RefreshCw size={14} aria-hidden="true" />刷新凭证</button>{state.canRecover && <button className="secondary-button" type="button" disabled={waiting || disabled} onClick={() => void start(true)}>恢复已知结果</button>}<button className="text-button" type="button" disabled={waiting} onClick={reread}>重新读取状态</button></div>
    {confirm && <div ref={confirmation} className="oauth-refresh-confirm" role="group" aria-label="确认刷新凭证"><p><AlertCircle size={16} aria-hidden="true" />将向上游刷新当前凭证并立即保存。是否继续？</p><div><button className="secondary-button" type="button" onClick={cancelConfirmation}>取消刷新</button><button className="secondary-button oauth-refresh-commit" type="button" disabled={waiting || disabled} onClick={() => void start(false)}>确认刷新</button></div></div>}
  </section>
}
