import { useCallback, useEffect, useRef, useState, type Dispatch, type SetStateAction } from 'react'
import { getChannelEditor } from '../api'
import type { Channel, ChannelEditorSnapshot, ChannelModel } from '../types'
import { boundedOAuthRead, mergeOAuthModelDraft } from './channelOAuthDraft'

export default function useOAuthEditorDraft<T extends { models: ChannelModel[] }>(channelId: number | undefined, snapshot: ChannelEditorSnapshot | null, form: T, setForm: Dispatch<SetStateAction<T>>, selected: Set<number>, setSelected: Dispatch<SetStateAction<Set<number>>>) {
  const draft = useRef({ form, selected }); draft.current = { form, selected }
  const baseModels = useRef<ChannelModel[]>([])
  const latest = useRef<{ channel: Channel; revision: string } | null>(null)
  const [credentialBusy, setCredentialBusyState] = useState(false)
  const busyRef = useRef(false)
  const [syncing, setSyncing] = useState(false)
  const [error, setErrorState] = useState('')
  const errorRef = useRef('')
  const [conflict, setConflictState] = useState<ChannelModel[] | null>(null)
  const conflictRef = useRef<ChannelModel[] | null>(null)
  const sequence = useRef(0)
  const flight = useRef<AbortController | null>(null)
  useEffect(() => {
    if (snapshot) { baseModels.current = snapshot.channel.models; latest.current = { channel: snapshot.channel, revision: snapshot.oauth_model_revision || '' } }
  }, [snapshot])
  useEffect(() => () => { sequence.current++; flight.current?.abort(); flight.current = null }, [])
  const setCredentialBusy = useCallback((value: boolean) => { busyRef.current = value; setCredentialBusyState(value) }, [])
  const sync = useCallback(async (signal?: AbortSignal) => {
    if (!channelId) return
    const generation = ++sequence.current
    flight.current?.abort()
    const controller = new AbortController(); flight.current = controller
    const abort = () => controller.abort()
    if (signal?.aborted) abort(); else signal?.addEventListener('abort', abort, { once: true })
    setSyncing(true); errorRef.current = ''; setErrorState('')
    try {
      const data = await boundedOAuthRead((readSignal) => getChannelEditor(channelId, readSignal), controller.signal)
      if (controller.signal.aborted || generation !== sequence.current) return
      if (data.channel.id !== channelId || !['codex_oauth', 'antigravity_oauth'].includes(data.channel.auth_type || '') || !/^[a-f0-9]{64}$/u.test(data.oauth_model_revision || '')) throw new Error('配置身份或版本不匹配')
      const current = draft.current
      const merged = mergeOAuthModelDraft(baseModels.current, current.form.models, current.selected, data.channel.models)
      latest.current = { channel: data.channel, revision: data.oauth_model_revision! }
      baseModels.current = data.channel.models
      conflictRef.current = merged.conflict ? data.channel.models : null
      setConflictState(conflictRef.current)
      if (!merged.conflict) { setForm((value) => ({ ...value, models: merged.models })); setSelected(merged.selected) }
    } catch (reason) {
      if (!controller.signal.aborted && generation === sequence.current) {
        errorRef.current = '凭证已保存，但配置核对未完成。当前草稿已保留，请重新核对后保存。'
        setErrorState(errorRef.current)
      }
      throw reason
    } finally {
      signal?.removeEventListener('abort', abort)
      if (generation === sequence.current) { flight.current = null; setSyncing(false) }
    }
  }, [channelId, setForm, setSelected])
  const chooseModels = (useLatest: boolean) => {
    if (useLatest && conflictRef.current) {
      const models = conflictRef.current
      setForm((value) => ({ ...value, models })); setSelected(new Set(models.map((_, index) => index)))
    }
    conflictRef.current = null; setConflictState(null)
  }
  const isBlocked = () => busyRef.current || Boolean(flight.current) || Boolean(errorRef.current) || Boolean(conflictRef.current)
  return { credentialBusy, setCredentialBusy, syncing, error, conflict, sync, chooseModels, isBlocked,
    blocked: credentialBusy || syncing || Boolean(error) || Boolean(conflict), channel: () => latest.current?.channel,
    revision: () => latest.current?.revision }
}
