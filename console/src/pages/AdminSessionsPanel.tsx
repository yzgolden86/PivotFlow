import { useEffect, useRef, useState } from 'react'
import { LogOut } from 'lucide-react'
import { endWebSession } from '../sessionActions'
import { Modal } from './siteShared'

export default function AdminSessionsPanel() {
  const [confirm, setConfirm] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const pending = useRef(false)
  const observer = useRef<AbortController | null>(null)
  useEffect(() => () => observer.current?.abort(), [])
  const close = () => { if (!pending.current) setConfirm(false) }
  const revoke = async () => {
    if (pending.current) return
    pending.current = true; setBusy(true); setError('')
    const controller = new AbortController()
    observer.current = controller
    try {
      const result = await endWebSession('all-admin', controller.signal)
      if (result === 'ended') window.location.replace('/web/auth/')
      else { setConfirm(false); setError('登录会话已变化，已保留新会话。请刷新页面核对。') }
    } catch (reason) {
      if (!controller.signal.aborted) setError(reason instanceof Error ? reason.message : '全部退出未完成，请重试')
    } finally {
      pending.current = false
      if (!controller.signal.aborted) setBusy(false)
    }
  }
  return <section className="system-access-panel admin-sessions-panel" aria-label="管理员会话">
    <header className="system-access-head"><strong>管理员会话</strong><button className="secondary-button danger-button" type="button" disabled={busy} onClick={() => { setError(''); setConfirm(true) }}><LogOut size={16} />退出所有管理员会话</button></header>
    <p>包含当前浏览器。更换部署配置中的管理员密码并重启，也会让旧管理员会话失效。</p>
    {error && !confirm && <div className="session-action-error" role="alert"><span>{error}</span><button className="secondary-button" type="button" onClick={() => window.location.reload()}>重新检查登录状态</button></div>}
    {confirm && <Modal title="退出所有管理员会话？" close={close}><div className="admin-session-confirm">
      <p>所有浏览器都需要重新登录，包括当前窗口。模型调用令牌和 Token 自助会话继续可用。</p>
      {error && <div className="session-action-error" role="alert"><span>{error}</span><button className="secondary-button" type="button" onClick={() => window.location.reload()}>重新检查登录状态</button></div>}
      <div className="session-action-buttons"><button className="secondary-button" type="button" disabled={busy} onClick={close}>取消</button><button className="primary-button session-revoke-confirm" type="button" disabled={busy} onClick={() => void revoke()}>{busy ? '正在确认退出' : error ? '重试全部退出' : '确认全部退出'}</button></div>
    </div></Modal>}
  </section>
}
