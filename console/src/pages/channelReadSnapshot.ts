import type { Channel, ChannelFilters, PaginatedResult } from '../types.ts'

export interface ChannelReadState {
  key: string
  generation: number
  data?: PaginatedResult<Channel>
  loading: boolean
  error: string
}

export function channelReadKey(filters: ChannelFilters): string {
  return JSON.stringify([filters.search || '', filters.status || 'all', filters.source || 'all', filters.sort || 'priority', filters.limit, filters.offset])
}

export function channelReadView(state: ChannelReadState, key: string): ChannelReadState {
  return state.key === key ? state : { key, generation: state.generation, loading: true, error: '' }
}

export function beginChannelRead(state: ChannelReadState, key: string, generation: number, cached?: PaginatedResult<Channel>): ChannelReadState {
  return { key, generation, data: cached ?? (state.key === key ? state.data : undefined), loading: true, error: '' }
}

export function settleChannelRead(state: ChannelReadState, key: string, generation: number, data?: PaginatedResult<Channel>, error = ''): ChannelReadState {
  if (state.key !== key || state.generation !== generation) return state
  return { ...state, data: data ?? state.data, loading: false, error }
}

export function updateChannelRead(state: ChannelReadState, key: string, update: (data: PaginatedResult<Channel>) => PaginatedResult<Channel>): ChannelReadState {
  return state.key === key && state.data ? { ...state, data: update(state.data) } : state
}

// Account for the current observation, since a read may already contain a
// successful mutation whose acknowledgement arrived later.
export function setChannelEnabledSnapshot(result: PaginatedResult<Channel>, id: number, enabled: boolean, status: string): PaginatedResult<Channel> {
  const previous = result.data.find((channel) => channel.id === id)
  if (!previous) return result
  const changed = result.data.map((channel) => channel.id === id ? { ...channel, enabled } : channel)
  const data = changed.filter((channel) => status === 'enabled' ? channel.enabled : status === 'disabled' ? !channel.enabled : true)
  return { ...result, data, count: result.count - (changed.length - data.length),
    enabled_count: result.enabled_count === undefined ? undefined : result.enabled_count + Number(enabled) - Number(previous.enabled) }
}
