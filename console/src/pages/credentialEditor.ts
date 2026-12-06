import type { CredentialType } from '../siteCredentials.ts'
import type { SiteCredentialVerification } from '../types.ts'

export type CredentialForm = {
  credential_type: CredentialType
  credential: string
  username: string
  password: string
  user_id: number
  refresh_token: string
  expires_at: string
}

export function credentialPayload(form: CredentialForm, platform: string) {
  if (form.credential_type === 'username_password') return { username: form.username.trim(), password: form.password }
  if (form.credential_type === 'api_key') return { api_key: form.credential }
  if (form.credential_type === 'cookie') return { cookie: form.credential, user_id: form.user_id }
  const expiresAt = platform === 'sub2api' && /^\d+$/.test(form.expires_at.trim()) ? Number(form.expires_at.trim()) : 0
  return { access_token: form.credential, ...(form.user_id > 0 ? { user_id: form.user_id } : {}), ...(platform === 'sub2api' && form.refresh_token.trim() ? { refresh_token: form.refresh_token.trim() } : {}), ...(expiresAt > 0 ? { expires_at: expiresAt } : {}) }
}

type CredentialRequest = { credential_type: string; credential: ReturnType<typeof credentialPayload> }
type VerificationTicket = { revision: number; accountId: number; payload: CredentialRequest }

// Kept only in the mounted editor. Tickets bind async responses to the account
// and exact submitted values; invalidation discards the verified snapshot.
export class CredentialEditorVerification {
  private revision = 0
  private verified: { ticket: VerificationTicket; generation: string } | null = null

  invalidate(): void {
    this.revision += 1
    this.verified = null
  }

  begin(accountId: number, payload: CredentialRequest): VerificationTicket {
    this.invalidate()
    return { revision: this.revision, accountId, payload: { credential_type: payload.credential_type, credential: { ...payload.credential } } }
  }

  isCurrent(ticket: VerificationTicket): boolean {
    return ticket.revision === this.revision
  }

  accept(ticket: VerificationTicket, result: SiteCredentialVerification): boolean {
    if (!this.isCurrent(ticket) || !result.credential_generation) return false
    this.verified = { ticket, generation: result.credential_generation }
    return true
  }

  patch(accountId: number, payload: CredentialRequest) {
    const verified = this.verified
    if (!verified || verified.ticket.accountId !== accountId || !this.isCurrent(verified.ticket)
      || JSON.stringify(verified.ticket.payload) !== JSON.stringify(payload)) return null
    return { ...verified.ticket.payload, credential_generation: verified.generation }
  }
}

export function credentialConflict(reason: unknown): boolean {
  return reason instanceof Error && /^credential_conflict(?:$|:)/.test(reason.message)
}
