import type { BalanceDiagnostics } from '../types'

const statusText: Record<string, string> = {
  ready: '余额历史可解释',
  empty: '当前范围还没有采样记录',
  unavailable: '余额历史无法读取，不能当作零或无变化',
  partial_history: '部分历史读取失败，已保留可确认记录',
}

export function balanceDiagnosticSummary(diagnostic: BalanceDiagnostics): {
  schedule: string
  status: string
  coverage: string
  failures: string
} {
  const minutes = diagnostic.schedule.interval_minutes
  const cadence = !diagnostic.schedule.enabled ? '自动采样已关闭'
    : minutes === 1440 ? `每日 ${diagnostic.schedule.time}`
    : minutes === 60 ? '每小时'
    : minutes < 60 ? `每 ${minutes} 分钟`
    : `每 ${minutes / 60} 小时`
  const latest = diagnostic.history.at(-1)
  const coverage = latest ? `${latest.compared_accounts}/${latest.accounts} 个账号参与比较；成功观测 ${latest.successful_observations}，失败 ${latest.failed_observations}，未知 ${latest.unknown_observations}` : '当前范围没有可汇总账号'
  const errorCodes = latest?.error_codes.map((item) => `${item.code}×${item.count}`).join('、') || '无'
  return {
    schedule: `${cadence} · ${diagnostic.schedule.timezone} · 业务日 ${diagnostic.business_day}`,
    status: statusText[diagnostic.history_status] ?? '余额历史状态未知',
    coverage,
    failures: errorCodes,
  }
}
