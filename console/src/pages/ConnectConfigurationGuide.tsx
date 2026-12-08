import { useState } from 'react'
import { ArrowRight, Check, ChevronDown, Terminal } from 'lucide-react'
import { getSiteModels } from '../api'
import { readConnectInventory, readConnectChannels } from './connectConfigurationReads'
import ReadFeedback from '../components/ReadFeedback'
import useReadSnapshot from '../components/useReadSnapshot'
import { buildConnectionGuide } from './connectPresentation'

const readFacts = (signal: AbortSignal) => getSiteModels({ limit: 2000 }, signal)

export default function ConnectConfigurationGuide({ tokens, configured, verified }: { tokens: number | null; configured: boolean; verified: boolean }) {
  const [expanded, setExpanded] = useState(false)
  const inventory = useReadSnapshot('connect:configuration:inventory', readConnectInventory, expanded)
  const channels = useReadSnapshot('connect:configuration:channels', readConnectChannels, expanded)
  const facts = useReadSnapshot('connect:configuration:facts', readFacts, expanded)
  const guide = buildConnectionGuide({
    configuration: {
      sites: !inventory.loading && !inventory.error ? inventory.data?.sites ?? null : null,
      accounts: !inventory.loading && !inventory.error ? inventory.data?.accounts ?? null : null,
      channels: !channels.loading && !channels.error ? channels.data?.data ?? null : null,
      facts: !facts.loading && !facts.error ? facts.data?.data ?? null : null,
    },
    tokens, configured, verified, loading: inventory.loading || channels.loading || facts.loading,
  })
  return <details className="connect-guide" aria-label="接入步骤" open={expanded}>
    <summary onClick={(event) => { event.preventDefault(); setExpanded((value) => !value) }}><span className="connect-guide-summary"><strong>{expanded ? guide.summary : '配置条件 · 展开后检查'}</strong></span><ChevronDown size={17} aria-hidden="true" /></summary>
    {expanded && <div className="connect-guide-body">
      <ReadFeedback label="站点与账号条件" read={{ ...inventory, data: undefined }} retryLabel="重试站点与账号条件" />
      <ReadFeedback label="渠道条件" read={{ ...channels, data: undefined }} retryLabel="重试渠道条件" />
      <ReadFeedback label="站点模型条件" read={{ ...facts, data: undefined }} retryLabel="重试站点模型条件" />
      <ol aria-label="配置条件">{guide.steps.filter((step) => step.scope === 'configuration').map((step, index) => <li key={step.id} className={step.state === 'ready' ? 'is-ready' : ''}><span className="connect-step-number" aria-hidden="true">{step.state === 'ready' ? <Check size={14} /> : step.state === 'unknown' ? '?' : index + 1}</span><div><header><h3>{step.label}</h3><span className="connect-step-status">{step.state === 'ready' ? '已配置' : step.state === 'unknown' ? '未确认' : '待配置'}</span></header><p>{step.detail}</p>{step.links.length > 0 && <div className="connect-step-links">{step.links.map(([label, href]) => <a href={href} key={href}>{label}<ArrowRight size={11} /></a>)}</div>}</div></li>)}</ol>
      <p className="connect-guide-note">前三项是配置前置条件，不代表已经完成真实调用测试。第四项只表示当前客户端配置模板可以生成。</p>
      <section className={`connect-guide-verification${guide.verification.ready ? ' is-ready' : ''}`} aria-labelledby="connect-guide-verification-title"><span className="connect-step-number" aria-hidden="true">{guide.verification.ready ? <Check size={14} /> : <Terminal size={14} />}</span><div><header><h3 id="connect-guide-verification-title">{guide.verification.label}</h3><span className="connect-step-status">{guide.verification.ready ? '本次已通过' : '单独执行'}</span></header><p>{guide.verification.detail}</p></div></section>
    </div>}
  </details>
}
