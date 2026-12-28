import { defineStore } from 'pinia'
import { ref } from 'vue'
import api from '../lib/api'

export interface DailyStat {
  /** 0 on the instance-wide rows of /stats/overview. */
  api_key_id: number
  date: string
  challenges_issued: number
  verifications_ok: number
  verifications_fail: number
  his_observations: number
  his_bot_suspected: number
}

export interface CountryStat {
  /** ISO 3166-1 alpha-2 code; empty string means an unlocatable source. */
  country: string
  verifications_ok: number
  verifications_fail: number
  total: number
}

export interface StatsOverview {
  total_challenges: number
  total_verifications_ok: number
  total_verifications_fail: number
  total_his_observations: number
  total_his_bot_suspected: number
  active_keys: number
  daily: DailyStat[]
  countries: CountryStat[]
}

export interface KeyStatsSummary {
  api_key_id: number
  challenges_issued: number
  verifications_ok: number
  verifications_fail: number
  his_observations: number
  his_bot_suspected: number
  last_used_at: string
}

export interface HISScoreBucket {
  lo: number
  hi: number
  count: number
}

export interface HISCalibration {
  samples: number
  suspected: number
  threshold: number
  score_histogram: HISScoreBucket[]
  avg_duration_ms: number
  avg_pointer_events: number
  no_motion_pct: number
}

// Defined at module scope: it captures no store state, so it needn't be
// recreated on every store instantiation.
async function fetchHISCalibration(keyId?: number, days = 30): Promise<HISCalibration> {
  const params = new URLSearchParams({ days: String(days) })
  if (keyId != null) params.set('key_id', String(keyId))
  const { data } = await api.get(`/his/calibration?${params.toString()}`)
  return data as HISCalibration
}

export interface HISSamplesExport {
  csv: Blob
  /** The window held more rows than one export carries; the oldest were left out. */
  truncated: boolean
}

/**
 * The rows behind the calibration histogram, as CSV. Fetched through the API
 * client rather than linked to, because the endpoint needs the bearer token and
 * a plain `<a href>` would not send it.
 */
async function fetchHISSamplesCSV(keyId?: number, days = 30): Promise<HISSamplesExport> {
  const params = new URLSearchParams({ days: String(days), format: 'csv' })
  if (keyId != null) params.set('key_id', String(keyId))
  const res = await api.get(`/his/samples?${params.toString()}`, { responseType: 'blob' })
  return { csv: res.data as Blob, truncated: res.headers?.['x-gatecha-truncated'] === 'true' }
}

export const useStatsStore = defineStore('stats', () => {
  const overview = ref<StatsOverview | null>(null)
  const keyStats = ref<DailyStat[]>([])
  const keyCountries = ref<CountryStat[]>([])
  const keysSummary = ref<Record<string, KeyStatsSummary>>({})
  // Every key's daily rows in one request, for the dashboard's keys list and
  // the keys page status (GET /stats/keys-daily).
  const keysDaily = ref<DailyStat[]>([])

  async function fetchOverview(days = 30) {
    const { data } = await api.get(`/stats/overview?days=${days}`)
    overview.value = data
  }

  async function fetchKeyStats(keyId: number, days = 30) {
    const { data } = await api.get(`/stats/keys/${keyId}?days=${days}`)
    keyStats.value = data.days
    keyCountries.value = data.countries ?? []
  }

  async function fetchKeysDaily(days = 30) {
    const { data } = await api.get(`/stats/keys-daily?days=${days}`)
    keysDaily.value = data.stats ?? []
  }

  async function fetchKeysSummary() {
    const { data } = await api.get('/stats/keys-summary')
    keysSummary.value = data.keys
  }

  return {
    overview,
    keyStats,
    keyCountries,
    keysSummary,
    keysDaily,
    fetchOverview,
    fetchKeysDaily,
    fetchKeyStats,
    fetchKeysSummary,
    fetchHISCalibration,
    fetchHISSamplesCSV,
  }
})
