import { useId, useRef } from 'react'
import { createPortal } from 'react-dom'
import { X } from 'lucide-react'
import { isAbortError } from '../api'
import type { Site, SiteAccount } from '../types'
import useFocusLayer from '../components/useFocusLayer'
import '../u03DetailPresentation.css'

export function Modal({ title, children, close, wide = false, id = '', eyebrow = '详情', closeDisabled = false }: {
  title: string
  children: React.ReactNode
  close: () => void
  wide?: boolean
  id?: string
  eyebrow?: string
  closeDisabled?: boolean
}) {
  const dialogRef = useRef<HTMLElement>(null)
  const titleId = useId()
  const dismiss = closeDisabled ? () => {} : close
  useFocusLayer(dialogRef, { modal: true, close: dismiss })
  // 必须挂到 body，不能留在页面容器里。.workspace-page/.dashboard-page 都带
  // `animation: page-enter ... both`，而 page-enter 动的是 opacity——fill-mode
  // both 让这个 opacity 一直生效，元素因此成为层叠上下文，把 position:fixed 的
  // .modal-layer 也一起关了进去。于是 z-index:80 只在页面容器内部有效，
  // 比不过外面 z-index:30 的侧边栏，窗口不够宽时弹窗左半边被侧边栏压住。
  return createPortal(
    <div className="modal-layer" role="presentation" onMouseDown={(event) => { if (!closeDisabled && event.target === event.currentTarget) close() }}>
      <section ref={dialogRef} className={`console-modal${wide ? ' console-modal--wide' : ''}`} role="dialog" aria-modal="true" aria-labelledby={titleId} tabIndex={-1}>
        <header>
          <div className="modal-title-block">
            <small>{eyebrow}</small>
            <h2 id={titleId}>{title}</h2>
            {id && <code className="modal-title-id" title={id}>{id}</code>}
          </div>
          <button className="icon-button icon-button--surface" type="button" onClick={close} disabled={closeDisabled} aria-label="关闭弹窗"><X size={17} /></button>
        </header>
        {children}
      </section>
    </div>,
    document.body,
  )
}

export function StatusBadge({ status }: { status?: string }) {
  return <span className={`status-badge status-badge--${statusTone(status)}`}>{statusLabel(status)}</span>
}

export function statusTone(status?: string): string {
  if (['healthy', 'success', 'already_checked', 'active', 'recognized'].includes(status || '')) return 'success'
  if (['degraded', 'partial', 'browser_required', 'running', 'queued', 'pending', 'prepared', 'in_flight', 'unknown', 'unrecognized'].includes(status || '')) return 'warning'
  if (['expired', 'error', 'failed', 'unreachable', 'probe_failed'].includes(status || '')) return 'danger'
  return 'muted'
}

export function statusLabel(status?: string): string {
  const labels: Record<string, string> = {
    healthy: '正常', degraded: '降级', expired: '已过期', disabled: '已禁用', active: '启用', inactive: '已停用', error: '异常', unknown: '待确认',
    success: '成功', recognized: '已识别', unrecognized: '平台未识别', unreachable: '站点无法访问', probe_failed: '探测失败', not_probed: '未探测', failed: '失败', already_checked: '已签到', browser_required: '需浏览器', unsupported: '不支持',
    running: '运行中', queued: '排队中', pending: '等待中', partial: '部分成功', cancelled: '已取消', never: '未发送',
    prepared: '准备中', in_flight: '请求已发出',
  }
  return labels[status || ''] || status || '未知'
}

const BROWSER_CHECKIN_PATHS: Record<string, string> = {
  'new-api-family': '/console/personal',
  veloera: '/app/me',
}

// 站点管理页只认用户显式填写的签到地址：早先这里对 New API 系和 Veloera 兜底拼出
// 个人页，结果每个站点都长出一枚「打开签到页」按钮，把手工配置的入口淹没了。
// 签到中心仍需要这个兜底（那里本来就是「签到受阻时跳去上游手动完成」的场景），
// 所以两个用途拆成两个函数，不再共用一份带兜底的实现。
export function siteConfiguredCheckinURL(site?: Pick<Site, 'external_checkin_url'>): string {
  return site?.external_checkin_url?.trim() || ''
}

export function siteBrowserCheckinURL(site?: Pick<Site, 'base_url' | 'external_checkin_url' | 'platform'>): string {
  const configured = siteConfiguredCheckinURL(site)
  if (configured) return configured
  const path = BROWSER_CHECKIN_PATHS[site?.platform || '']
  if (!site?.base_url || !path) return ''
  try {
    const target = new URL(site.base_url)
    target.pathname = path
    target.search = ''
    target.hash = ''
    return target.toString()
  } catch {
    return ''
  }
}

export function formatAccountBalance(account: SiteAccount): string {
  if (account.balance == null) return '—'
  const currency = (account.balance_currency || 'USD').toUpperCase()
  const symbol = currency === 'CNY' || currency === 'RMB' ? '￥' : currency === 'EUR' ? '€' : currency === 'GBP' ? '£' : currency === 'JPY' ? '¥' : currency === 'USD' || currency === 'USDT' ? '$' : `${currency} `
  return `${symbol}${new Intl.NumberFormat('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 }).format(account.balance)}`
}

export function siteErrorMessage(reason: unknown): string {
  if (isAbortError(reason)) return '请求已取消'
  const raw = reason instanceof Error ? reason.message : String(reason || '请求失败')
	if (/^(?:TypeError:\s*)?(?:Failed to fetch|Load failed|NetworkError when attempting to fetch resource\.?)$/i.test(raw.trim())) return '网络请求失败，请检查网络连接后重试'
	const separator = raw.indexOf(': ')
	const code = separator > 0 ? raw.slice(0, separator) : raw
	const detail = separator > 0 ? raw.slice(separator + 2).trim() : ''
  const labels: Record<string, string> = {
	credential_locked: '凭证加密密钥不可用，请检查数据目录是否可写或主密钥配置是否正确', browser_required: '上游站点返回了浏览器验证页（WAF 人机校验），本次请求未完成；通常是短时触发，等几分钟重试即可',
    site_unreachable: '站点无法访问，请检查地址、网络或代理设置', provider_timeout: '站点请求超时', provider_rate_limited: '站点触发限流，请稍后再试', api_key_required: '投影需要 API Key',
    site_task_queue_full: '维护任务队列已满，请稍后重试', server_shutting_down: '服务正在停止，请恢复连接后重试', cancelled: '任务已取消',
    observation_interrupted: '操作结果尚未确认，请先核实上游状态，避免重复操作', site_task_lease_lost: '任务失去执行租约，请确认其他实例的运行状态',
    checkin_outcome_unknown: '无法确认本次签到是否成功，请先核实上游签到记录', site_outcome_pending: '操作结果仍在上游确认中，请稍后重新检查', site_outcome_unavailable: '暂时无法读取操作结果，请稍后重新检查',
    checkin_balance_pending: '签到已完成，但余额刷新尚未确认', task_incomplete: '任务执行未完成，请重新检查后再操作',
		models_required: '请先同步账号模型', routing_api_key_unavailable: '没有读取到可用的模型 API Key，请先在上游站点创建一个 Key 后再次同步', unsupported: '当前站点不支持此操作', conflict: '已有任务运行或投影存在冲突', expired: '系统访问令牌或登录会话已失效，请在账号管理中更新凭证',
		user_id_required: '无法识别或验证上游用户 ID，请核对用户个人中心显示的数字 ID', credential_required: '请填写新的登录凭证', site_name_exists: '已有同名站点，请修改名称或检查未删除的数据',
	request_failed: '上游请求失败', invalid_response: '上游返回了无法识别的数据', webdav_html_response: 'WebDAV 返回了网页而不是备份文件，请确认填写的是 WebDAV 服务地址，而不是网页登录地址',
		'cookie credential requires session cookie and user_id': 'Session Cookie 账号必须填写上游用户 ID',
  }
	const label = labels[code]
	if (code.startsWith('webdav_http_')) {
		const status = code.slice('webdav_http_'.length)
		return detail || `WebDAV 请求失败（HTTP ${status}）`
	}
	return label ? detail ? `${label}：${detail}` : label : raw
}
