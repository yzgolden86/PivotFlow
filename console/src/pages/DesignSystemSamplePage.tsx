import { useState } from 'react'
import { Gauge, RefreshCw } from 'lucide-react'
import { PageHeader, OperationNotice } from './shared'

export default function DesignSystemSamplePage() {
  const [density, setDensity] = useState<'comfortable' | 'compact'>('comfortable')
  const [notice, setNotice] = useState(false)
  const [enabled, setEnabled] = useState(true)

  return (
    <div className="pf-page" data-density={density}>
      <PageHeader icon={Gauge} title="页头：界面规范样例" tone="green" actions={<span className="status-badge status-badge--success">状态：规范预览</span>} />

      <section className="data-panel" aria-labelledby="u01-toolbar">
        <div className="panel-header"><h2 id="u01-toolbar">工具栏：按钮与切换控件</h2></div>
        <div className="pf-toolbar">
          <button className="primary-button" type="button" onClick={() => setNotice(true)}>主按钮</button>
          <button className="secondary-button" type="button"><RefreshCw size={15} />次按钮</button>
          <label className="pf-switch"><input type="checkbox" checked={enabled} onChange={(event) => setEnabled(event.target.checked)} />启用</label>
          <label className="pf-switch"><input type="radio" name="density" checked={density === 'comfortable'} onChange={() => setDensity('comfortable')} />舒适</label>
          <label className="pf-switch"><input type="radio" name="density" checked={density === 'compact'} onChange={() => setDensity('compact')} />紧凑</label>
        </div>
      </section>

      <section className="data-panel" aria-labelledby="u01-list">
        <div className="panel-header"><h2 id="u01-list">列表行：身份与操作状态</h2></div>
        <div className="pf-row">
          <div><strong>示例资源</strong><div className="pf-detail-note">辅助信息使用统一小字样式</div></div>
          <div className="pf-row__actions"><span className="status-badge status-badge--success">正常</span><span className="status-badge status-badge--warning">待处理</span><button className="icon-button" type="button" aria-label="刷新示例">刷新</button></div>
        </div>
      </section>

      <section className="data-panel" aria-labelledby="u01-detail">
        <div className="panel-header"><h2 id="u01-detail">详情：键值布局</h2></div>
        <dl className="pf-detail">
          <div><dt>字段</dt><dd>值在长文本下也能换行</dd></div>
          <div><dt>时间</dt><dd>2026-12-10 12:00</dd></div>
        </dl>
      </section>

      <section className="data-panel" aria-labelledby="u01-states">
        <div className="panel-header"><h2 id="u01-states">空状态 / 错误状态 / 加载状态</h2></div>
        <div className="pf-state">空状态：暂无数据</div>
        <div className="pf-state pf-state--error">错误状态：读取失败，可重试</div>
        <div className="pf-state pf-state--loading">加载状态：正在读取</div>
      </section>

      {notice && <OperationNotice tone="success" onDismiss={() => setNotice(false)}>提示：操作结果使用统一反馈样式</OperationNotice>}
    </div>
  )
}
