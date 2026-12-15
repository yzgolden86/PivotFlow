import type { SiteAccountCapabilities } from '../types.ts'

export type AccountCapabilityReadState =
  | { accountId: number; status: 'loading' }
  | { accountId: number; status: 'ready'; data: SiteAccountCapabilities }
  | { accountId: number; status: 'error'; error: 'timeout' | 'unavailable' }

type CapabilityFetch = (accountId: number, signal: AbortSignal) => Promise<SiteAccountCapabilities>

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function oneOf(value: unknown, allowed: readonly string[]): boolean {
  return typeof value === 'string' && allowed.includes(value)
}

function optionalTimestamp(value: unknown): boolean {
  return value === undefined || (typeof value === 'number' && Number.isSafeInteger(value) && value >= 0)
}

function isNativeAsset(value: unknown): boolean {
  if (value === undefined) return true
  if (!isRecord(value) || !oneOf(value.state, ['unknown', 'current', 'stale', 'unavailable']) || !optionalTimestamp(value.checked_at)) return false
  if (value.state === 'unknown' || value.state === 'unavailable') return ['quantity', 'unit', 'source', 'protocol', 'observed_at'].every((key) => value[key] === undefined)
  return typeof value.quantity === 'number' && Number.isSafeInteger(value.quantity) && value.unit === 'quota' && value.source === 'api_user_self.quota' && value.protocol === 'newapi_self_quota_v1'
    && typeof value.observed_at === 'number' && Number.isSafeInteger(value.observed_at) && value.observed_at > 0
    && typeof value.checked_at === 'number' && Number.isSafeInteger(value.checked_at) && value.checked_at >= value.observed_at
}

function isCheckinReset(value: unknown): boolean {
  return value === undefined || (isRecord(value) && value.state === 'unknown' && value.source === 'unknown' && typeof value.local_timezone === 'string' && value.local_timezone.length > 0 && value.local_timezone.length <= 100)
}

function isCapabilitySnapshot(value: unknown, accountId: number): value is SiteAccountCapabilities {
  if (!isRecord(value) || value.account_id !== accountId || !Number.isSafeInteger(value.site_id) || Number(value.site_id) <= 0 || typeof value.provider_id !== 'string' || !Number.isSafeInteger(value.generated_at) || Number(value.generated_at) <= 0) return false
  if (!oneOf(value.activation, ['enabled', 'site_disabled', 'account_disabled'])) return false
  if (!isNativeAsset(value.native_asset) || !isCheckinReset(value.checkin_reset)) return false
  const capabilities = value.capabilities
  if (!isRecord(capabilities)) return false
  for (const name of ['models', 'balance', 'announcements', 'server_checkin', 'browser_checkin', 'credential_refresh']) {
    const fact = capabilities[name]
    if (!isRecord(fact) || !oneOf(fact.state, ['supported', 'unsupported', 'unknown', 'requires_browser']) || !oneOf(fact.source, ['adapter_declaration', 'credential_type', 'site_observation', 'local_credential', 'unknown']) || !optionalTimestamp(fact.observed_at)) return false
  }
  const credential = value.credential
  if (!isRecord(credential) || !oneOf(credential.state, ['configured', 'missing', 'locked', 'unreadable', 'unknown']) || !oneOf(credential.expiry_state, ['valid', 'expired', 'unknown']) || !optionalTimestamp(credential.expires_at)) return false
  const recovery = value.recovery
  if (!isRecord(recovery) || !oneOf(recovery.action, ['none', 'replace_credentials', 'refresh_available', 'exchange_unknown', 'save_pending', 'rate_limited', 'user_id_required', 'browser_required', 'unsupported', 'unknown']) || !optionalTimestamp(recovery.retry_after_at)) return false
  return recovery.error_code === undefined || oneOf(recovery.error_code, ['expired', 'unsupported', 'browser_required', 'user_id_required', 'provider_timeout', 'provider_rate_limited', 'invalid_response', 'request_failed', 'exchange_unknown'])
}

export class AccountCapabilityReader {
  private generation = 0
  private controller: AbortController | null = null
  private timer: ReturnType<typeof setTimeout> | null = null
  private readonly fetchSnapshot: CapabilityFetch
  private readonly publish: (state: AccountCapabilityReadState) => void

  constructor(fetchSnapshot: CapabilityFetch, publish: (state: AccountCapabilityReadState) => void) {
    this.fetchSnapshot = fetchSnapshot
    this.publish = publish
  }

  load(accountId: number): void {
    this.dispose()
    const generation = this.generation
    const controller = new AbortController()
    this.controller = controller
    this.publish({ accountId, status: 'loading' })
    this.timer = setTimeout(() => {
      if (generation !== this.generation) return
      this.generation += 1
      this.timer = null
      this.controller = null
      controller.abort()
      this.publish({ accountId, status: 'error', error: 'timeout' })
    }, 8000)
    const unavailable = () => {
      if (generation !== this.generation || controller.signal.aborted) return
      this.finish()
      this.publish({ accountId, status: 'error', error: 'unavailable' })
    }
    try {
      this.fetchSnapshot(accountId, controller.signal).then((data) => {
        if (generation !== this.generation || controller.signal.aborted) return
        if (!isCapabilitySnapshot(data, accountId)) {
          unavailable()
          return
        }
        this.finish()
        this.publish({ accountId, status: 'ready', data })
      }).catch(unavailable)
    } catch {
      unavailable()
    }
  }

  private finish(): void {
    if (this.timer !== null) clearTimeout(this.timer)
    this.timer = null
    this.controller = null
  }

  dispose(): void {
    this.generation += 1
    this.controller?.abort()
    this.finish()
  }
}
