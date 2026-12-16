import { useId, type ReactNode } from 'react'
import { Modal } from './siteShared'
import './resourceDetailsPresentation.css'

export interface ResourceFact {
  label: string
  value: ReactNode
  wide?: boolean
}

export interface ResourceFactGroup {
  title: string
  facts: ResourceFact[]
}

export default function ResourceDetails({ title, facts, groups = [], close }: {
  title: string
  facts: ResourceFact[]
  groups?: ResourceFactGroup[]
  close: () => void
}) {
  const headingId = useId()
  return <Modal title={title} close={close} wide>
    <div className="resource-details resource-details--compact">
      {[{ title: '基本信息', facts }, ...groups].map((group, index) => <section className="resource-details-group" key={index} aria-labelledby={`${headingId}-${index}`}>
        <h3 id={`${headingId}-${index}`}>{group.title}</h3>
        <div className="resource-details-table-wrap">
          <table className="resource-details-table" aria-labelledby={`${headingId}-${index}`}>
            <tbody>
              {group.facts.map(({ label, value }) => <tr key={label}>
                <th scope="row">{label}</th>
                <td>{value ?? '未知'}</td>
              </tr>)}
            </tbody>
          </table>
        </div>
      </section>)}
    </div>
  </Modal>
}

export function DetailURL({ value }: { value?: string }) {
  if (!value) return <>未配置</>
  let display = value
  let credentialsHidden = false
  let link = false
  try {
    const url = new URL(value)
    // URL 用户信息可能是代理/上游凭证。详情不扩展凭证的展示范围。
    if (url.username || url.password) {
      url.username = ''
      url.password = ''
      display = url.href
      credentialsHidden = true
    }
    link = ['https:', 'http:'].includes(url.protocol)
  } catch {
    // 无效的主机仍可能带有 userinfo；保留地址文本前先去除该部分。
    display = value.replace(/^(\s*[a-z][a-z\d+.-]*:\/\/)[^/?#]*@/i, '$1')
    credentialsHidden = display !== value
  }
  return <>{link ? <a href={display} target="_blank" rel="noreferrer">{display}</a> : display}
    {credentialsHidden && <small>地址中的登录凭证已隐藏</small>}</>
}

export function DetailList({ values, empty = '未配置' }: { values: ReactNode[]; empty?: string }) {
  return values.length ? <ul className="resource-detail-list" tabIndex={0}>{values.map((value, index) => <li key={index}>{value}</li>)}</ul> : <>{empty}</>
}

export function detailDate(value?: number | string): string {
  if (value == null || value === '') return '尚未记录'
  const date = new Date(value)
  return Number.isFinite(date.getTime()) ? date.toLocaleString('zh-CN', { hour12: false }) : '未知'
}
