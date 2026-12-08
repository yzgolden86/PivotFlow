import { normalizeClientGatewayRoot, type ClientKind, type ClientShell } from './clientConnection.ts'

export interface ConnectPreferences { tokenId: number; client: ClientKind; shell: ClientShell; gatewayRoot: string; model: string }
const defaults: ConnectPreferences = { tokenId: 0, client: 'codex', shell: 'powershell', gatewayRoot: '', model: '' }
type StoragePort = Pick<Storage, 'getItem' | 'setItem'>

function safePreferences(value: unknown): ConnectPreferences {
  const raw = value && typeof value === 'object' ? value as Record<string, unknown> : {}
  const client = raw.client === 'claude' || raw.client === 'gemini' || raw.client === 'openai-python' ? raw.client : 'codex'
  const shell = raw.shell === 'bash' ? 'bash' : 'powershell'
  let gatewayRoot = ''
  if (typeof raw.gatewayRoot === 'string' && raw.gatewayRoot.length <= 2048) {
    try { gatewayRoot = normalizeClientGatewayRoot(client, raw.gatewayRoot) } catch { /* Invalid addresses do not enter saved preferences. */ }
  }
  return {
    tokenId: Number.isSafeInteger(raw.tokenId) && Number(raw.tokenId) >= 0 ? Number(raw.tokenId) : 0,
    client, shell, gatewayRoot,
    model: typeof raw.model === 'string' && raw.model.length <= 2048 && !/[\u0000-\u001f\u007f]/u.test(raw.model) ? raw.model : '',
  }
}

// No secret, generated artifact, header or request body is accepted here.
export class ConnectPreferencesStore {
  private storage?: StoragePort
  private current: ConnectPreferences | undefined
  constructor(storage?: StoragePort) { this.storage = storage }
  read(): ConnectPreferences {
    if (!this.current) {
      try { this.current = safePreferences(JSON.parse(this.storage?.getItem('pivotflow.connect-preferences.v1') || '{}')) }
      catch { this.current = { ...defaults } }
    }
    return { ...this.current }
  }
  write(input: unknown) {
    this.current = safePreferences(input)
    try { this.storage?.setItem('pivotflow.connect-preferences.v1', JSON.stringify(this.current)) } catch { /* The current page retains its selection in memory. */ }
  }
}
