import type { RequestCacheStats } from '../types.ts'

export interface RequestCacheSavingsMetric {
  value: string
  detail: string
  known: boolean
}

export interface RequestCacheSavingsView {
  eligibility: RequestCacheSavingsMetric
  latency: RequestCacheSavingsMetric
  cost: RequestCacheSavingsMetric
}

export function requestCacheSavings(stats: RequestCacheStats): RequestCacheSavingsView {
  const eligibility = stats.requests === 0
    ? {
        value: '暂无请求',
        detail: '本进程尚未观察到进入缓存准入判断的请求。',
        known: false,
      }
    : {
        value: formatPercent(stats.eligible, stats.requests),
        detail: `${formatInteger(stats.eligible)} / ${formatInteger(stats.requests)} 个请求进入可复用范围。`,
        known: true,
      }

  let latency: RequestCacheSavingsMetric
  if (stats.hits === 0) {
    latency = {
      value: '暂无命中',
      detail: '只有完整写出成功的缓存命中才计入收益。',
      known: false,
    }
  } else if (stats.savings_latency_hits === 0) {
    latency = {
      value: '未知',
      detail: `命中 ${formatInteger(stats.hits)} 次，但没有可核对的至少 1 ms 首次填充耗时收益；不按 0 收益展示。`,
      known: false,
    }
  } else {
    const average = Math.round(stats.saved_latency_ms / stats.savings_latency_hits)
    const unknown = stats.savings_latency_unknown_hits > 0
      ? `；另有 ${formatInteger(stats.savings_latency_unknown_hits)} 次未形成至少 1 ms 可核对收益。`
      : '。'
    latency = {
      value: formatDuration(stats.saved_latency_ms),
      detail: `按 ${formatInteger(stats.savings_latency_hits)} 次可核对命中，平均 ${formatDuration(average)}${unknown}`,
      known: true,
    }
  }

  let cost: RequestCacheSavingsMetric
  if (stats.hits === 0) {
    cost = {
      value: '暂无命中',
      detail: '只有完整写出成功的缓存命中才计入收益。',
      known: false,
    }
  } else if (stats.savings_cost_hits === 0) {
    cost = {
      value: '无法计价',
      detail: `命中 ${formatInteger(stats.hits)} 次，但首次填充的价目或用量未知，或金额按微美元四舍五入后为 0；不以 0 冒充节省。`,
      known: false,
    }
  } else {
    const zero = stats.saved_cost_micro_usd === 0 ? '（零价或本地免费渠道）' : ''
    const unknown = stats.savings_cost_unknown_hits > 0
      ? `；另有 ${formatInteger(stats.savings_cost_unknown_hits)} 次无法按微美元精度核对。`
      : '。'
    cost = {
      value: formatMicroUSD(stats.saved_cost_micro_usd),
      detail: `按 ${formatInteger(stats.savings_cost_hits)} 次可计价命中的首次填充本地记账口径估算${zero}${unknown}不是账单。`,
      known: true,
    }
  }

  return { eligibility, latency, cost }
}

function formatPercent(part: number, total: number): string {
  return `${new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 1 }).format(part / total * 100)}%`
}

function formatDuration(milliseconds: number): string {
  if (milliseconds < 1_000) return `${formatInteger(milliseconds)} ms`
  return `${new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 1 }).format(milliseconds / 1_000)} s`
}

function formatMicroUSD(micro: number): string {
  return `$${new Intl.NumberFormat('en-US', { minimumFractionDigits: 6, maximumFractionDigits: 6 }).format(micro / 1_000_000)}`
}

function formatInteger(value: number): string {
  return new Intl.NumberFormat('zh-CN').format(value)
}
