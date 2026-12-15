import { useEffect, useState } from 'react'
import { getSiteAccountCapabilities } from '../api'
import type { SiteAccountCapabilities, SiteAccountCapabilityFact } from '../types'
import { AccountCapabilityReader } from './accountCapabilityReader'
import type { AccountCapabilityReadState } from './accountCapabilityReader'
import './accountCapabilities.css'

const capabilityNames: Record<keyof SiteAccountCapabilities['capabilities'], string> = {
  models: '模型读取', balance: '余额读取', announcements: '公告读取',
  server_checkin: '服务端签到', browser_checkin: '浏览器签到', credential_refresh: '凭证续期',
}

const states: Record<SiteAccountCapabilityFact['state'], string> = {
  supported: '可尝试', unsupported: '不支持', unknown: '未知', requires_browser: '需要浏览器',
}

const sources: Record<SiteAccountCapabilityFact['source'], string> = {
  adapter_declaration: '适配器声明', credential_type: '凭证类型',
  site_observation: '站点观察', local_credential: '本地凭据', unknown: '来源未知',
}

const recoveryText: Record<SiteAccountCapabilities['recovery']['action'], string> = {
  none: '当前没有已知的凭证恢复待办。',
  replace_credentials: '请在下方填写并验证新的凭证；认证被拒绝不一定代表自然到期。',
  refresh_available: '有可用的续期路径。可使用账号的刷新操作恢复；此处读取不会自动续期。',
  exchange_unknown: '兑换结果未知：不要重复兑换同一 Refresh Token，请使用上游新会话的凭证。',
  save_pending: '新凭证已返回，只重试保存即可，无需再次兑换。',
  rate_limited: '上游已限流，请等待已记录的冷却时间后再操作。',
  user_id_required: '需要上游用户 ID，请核对后在下方填写。',
  browser_required: '需要浏览器验证，请前往上游完成后再确认。',
  unsupported: '当前凭证或站点不支持该操作，请核对凭证类型。',
  unknown: '恢复状态未知，请先重试读取；仍可手工更新凭证。',
}

function timeText(value?: number): string {
  if (!value || !Number.isFinite(value)) return ''
  const date = new Date(value)
  return Number.isNaN(date.valueOf()) ? '' : date.toLocaleString('zh-CN', { hour12: false })
}

export function AccountCapabilitiesContent({ state, retry }: { state: AccountCapabilityReadState; retry: () => void }) {
  if (state.status === 'loading') return <section className="account-capabilities" aria-label="账号能力与恢复"><h4>账号能力与恢复</h4><p role="status">读取账号能力…</p></section>
  if (state.status === 'error') return <section className="account-capabilities" aria-label="账号能力与恢复"><h4>账号能力与恢复</h4><div className="account-capabilities-error" role="status"><p>{state.error === 'timeout' ? '读取超时，仍可手工更新凭证。' : '暂时无法读取账号能力，仍可手工更新凭证。'}</p><button className="secondary-button" type="button" onClick={retry}>重试</button></div></section>
  const data = state.data
  const credentialStates: Record<SiteAccountCapabilities['credential']['state'], string> = {
    configured: '已配置', missing: '未配置', locked: '加密密钥不可用', unreadable: '无法解密', unknown: '未知',
  }
  const activation = data.activation === 'account_disabled' ? '账号已停用' : data.activation === 'site_disabled' ? '站点已停用' : '账号已启用'
  const expiry = data.credential.expiry_state === 'expired' ? '已记录到期' : data.credential.expiry_state === 'valid' ? '尚未到期' : '到期时间未知'
  return <section className="account-capabilities" aria-label="账号能力与恢复">
    <h4>账号能力与恢复</h4>
    <p className="account-capabilities-hint">{activation} · 能力表示可尝试，实际权限由上游决定。</p>
    <dl className="account-capabilities-grid">{Object.entries(capabilityNames).map(([name, label]) => {
      const fact = data.capabilities[name as keyof typeof capabilityNames]
      const observed = timeText(fact.observed_at)
      return <div key={name}><dt>{label}</dt><dd><strong>{states[fact.state] ?? '未知'}</strong><small>{sources[fact.source] ?? '来源未知'}{observed && ` · ${observed}`}</small></dd></div>
    })}</dl>
    <p className="account-capabilities-hint">凭证：{credentialStates[data.credential.state] ?? '未知'} · {expiry}{timeText(data.credential.expires_at) && `（${timeText(data.credential.expires_at)}）`}</p>
    <div className="account-capabilities-recovery" role="status">{recoveryText[data.recovery.action] ?? recoveryText.unknown}{timeText(data.recovery.retry_after_at) && <small>已记录的限流重试时间：{timeText(data.recovery.retry_after_at)}</small>}</div>
    <div className="account-capabilities-recovery">
      <h4>原生额度</h4>
      {data.native_asset?.quantity !== undefined && (data.native_asset.state === 'current' || data.native_asset.state === 'stale')
        ? <><p>{data.native_asset.state === 'stale' ? '上次观察（已过期）' : '最近观察'}：{data.native_asset.quantity.toLocaleString('zh-CN')} 额度</p><small>来源：New API /api/user/self · quota（原始额度）</small><small>观察于 {timeText(data.native_asset.observed_at)}</small></>
        : <p>{data.native_asset?.state === 'unavailable' ? '暂时无法读取原生额度，请重试读取。' : '原生额度：未知，尚无可用的原始字段观察。'}</p>}
      <small>换算与付款资产：未知。原生额度与已有折算余额分别展示。</small>
      <p>本地签到调度时区：{data.checkin_reset?.local_timezone ?? '未知'}</p>
      <small>上游实际重置时间：未知；本地调度配置不能确认上游时区。</small>
    </div>
  </section>
}

export default function AccountCapabilities({ accountId }: { accountId: number }) {
  const [state, setState] = useState<AccountCapabilityReadState>({ accountId, status: 'loading' })
  const [attempt, setAttempt] = useState(0)
  useEffect(() => {
    const current = new AccountCapabilityReader(getSiteAccountCapabilities, setState)
    current.load(accountId)
    return () => current.dispose()
  }, [accountId, attempt])
  const visibleState: AccountCapabilityReadState = state.accountId === accountId ? state : { accountId, status: 'loading' }
  return <AccountCapabilitiesContent state={visibleState} retry={() => setAttempt((value) => value + 1)} />
}
