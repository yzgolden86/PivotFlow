import type { StatsSnapshot } from '../types.ts'

type BalanceSnapshot = Pick<StatsSnapshot, 'balance_history' | 'balance_as_of_day' | 'balance_history_status' | 'balance_schedule'>

// A degraded read is not authoritative about absent dates. In particular,
// merging it into older legacy records could resurrect superseded calculations.
export function refreshedBalanceHistory(previous: BalanceSnapshot, next: BalanceSnapshot): BalanceSnapshot {
  const degraded = next.balance_history_status === 'unavailable' || next.balance_history_status === 'partial_history'
  return {
    balance_history: degraded ? previous.balance_history : next.balance_history,
    balance_as_of_day: degraded ? previous.balance_as_of_day : next.balance_as_of_day,
    balance_schedule: next.balance_schedule,
    balance_history_status: next.balance_history_status,
  }
}
