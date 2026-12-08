import { getChannels, getSiteInventory } from '../api.ts'

export const readConnectInventory = (signal: AbortSignal) => getSiteInventory(signal, { isolated: true })
export const readConnectChannels = (signal: AbortSignal) => getChannels({ status: 'enabled', limit: 1000, offset: 0 }, signal, { isolated: true })
