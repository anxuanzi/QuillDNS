import { useQuery } from '@pinia/colada'
import { api } from './api'

// Queries used by more than one page share a cache key, so the sidebar, the
// dashboard and the settings page never fetch the same thing twice.

export const useRecords = () => useQuery({ key: ['records'], query: api.records, staleTime: 5_000 })
export const useResolver = () => useQuery({ key: ['resolver'], query: api.resolver, staleTime: 2_000 })
export const useSystem = () => useQuery({ key: ['system'], query: api.system, staleTime: 10_000 })
export const useSession = () => useQuery({ key: ['session'], query: api.session, staleTime: 60_000 })
