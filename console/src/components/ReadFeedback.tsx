import './readFeedback.css'

interface ReadObservation { data?: unknown; loading: boolean; error: string; refresh: () => void }

// Read failures belong to their region and stay visible until it recovers.
export default function ReadFeedback({ label, read, retryLabel, showLoading = true, busyLabel = '等待相关读取完成。' }: { label: string; read: ReadObservation; retryLabel: string; showLoading?: boolean; busyLabel?: string }) {
  if (read.error) return <div className="read-feedback read-feedback--error" role="alert">
    <span>{label}读取失败：{read.error.length > 160 ? `${read.error.slice(0, 80)}…` : read.error}。{read.data !== undefined ? '显示上次已确认结果。' : '数据暂不可用。'}{read.loading ? ` ${busyLabel}` : ''}</span>
    {read.error.length > 160 && <details><summary>查看完整错误</summary><p>{read.error}</p></details>}
    <button className="text-button" type="button" onClick={read.refresh} disabled={read.loading}>{retryLabel}</button>
  </div>
  return showLoading && read.loading && read.data === undefined ? <p className="read-feedback" role="status">正在读取{label}</p> : null
}
