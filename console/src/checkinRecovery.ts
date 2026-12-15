import type { CheckinAttempt, CheckinRecoveryResponse } from './types.ts'

export type CheckinRecoveryFeedback = {
  tone: 'success' | 'warning'
  message: string
}

export function checkinDayForTimezone(timezone: string, now = new Date()): string {
  const zone = timezone.trim() || 'Asia/Shanghai'
  try {
    const parts = new Intl.DateTimeFormat('en-US', {
      timeZone: zone,
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
    }).formatToParts(now)
    const value = Object.fromEntries(parts.map((part) => [part.type, part.value]))
    if (value.year && value.month && value.day) return `${value.year}-${value.month}-${value.day}`
  } catch {
    // The server falls back to UTC+08:00 for an invalid configured timezone.
  }
  const shifted = new Date(now.getTime() + 8 * 60 * 60 * 1000)
  return `${shifted.getUTCFullYear()}-${String(shifted.getUTCMonth() + 1).padStart(2, '0')}-${String(shifted.getUTCDate()).padStart(2, '0')}`
}

export function isIdentifiedUnknownCheckin(attempt: Pick<CheckinAttempt, 'id' | 'attempt_no' | 'status'>): boolean {
  return attempt.status === 'unknown'
    && Number.isSafeInteger(attempt.id) && attempt.id > 0
    && Number.isSafeInteger(attempt.attempt_no) && attempt.attempt_no > 0
}

export function isRecoverableUnknownCheckin(
  attempt: Pick<CheckinAttempt, 'id' | 'attempt_no' | 'status' | 'local_day'>,
  currentDay: string,
): boolean {
  return isIdentifiedUnknownCheckin(attempt) && attempt.local_day === currentDay
}

export function checkinRecoveryFeedback(result: Pick<CheckinRecoveryResponse, 'status' | 'source'>): CheckinRecoveryFeedback {
  if (result.status === 'already_checked') {
    return {
      tone: 'success',
      message: result.source === 'upstream_status'
        ? '上游已确认今日签到，原记录已安全结算'
        : '已记录你的人工核对结论，原签到记录已安全结算',
    }
  }
  return {
    tone: 'warning',
    message: '上游尚未确认签到；原记录保持待确认，系统不会重复签到',
  }
}

export function canForgetUnknownTask(kind: string): boolean {
  return kind !== 'checkin'
}
