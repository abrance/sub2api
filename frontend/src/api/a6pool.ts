/**
 * 上游管理（智能入池）API
 *
 * 该模块与网关解耦：只管理上游侧的「令牌 × 模型」路由池。
 */

import { apiClient } from './client'

export interface A6ChannelErrorStat {
  account_id: number
  channel_id: number
  channel_name: string
  model_name: string
  requests: number
  successes: number
  failed_requests: number
  failed_attempts: number
  quality_errors: number
  /** A6 提交流后商家断流（smart_route_stream_commit_failure），A6 侧记成功，只有 sub2api 能看到 */
  stream_aborts?: number
  rate_limit_errors: number
  quality_error_rate: number
  error_concentration?: number
  stream_abort_rate?: number
  error_rate_with_429: number
  linked_requests: number
  client_successes: number
  client_failures: number
  blacklisted: boolean
}

export interface A6BlacklistRecord {
  id: number
  account_id: number
  channel_id: number
  channel_name: string
  model_name: string
  reason: string
  notes: string
  enabled: boolean
}

export interface A6LogSyncStatus {
  account_id: number
  last_sync_at: string | null
  last_sync_status: string
  last_sync_message: string
}

export const getChannelErrorStats = (params: { account_id: number; window_hours: number; model?: string; min_requests?: number; blacklist?: 'all' | 'only' | 'exclude'; sort?: string; order?: 'asc' | 'desc'; page: number; page_size: number }) =>
  apiClient.get('/admin/a6pool/channel-error-stats', { params })
export const getLogSyncStatus = () => apiClient.get('/admin/a6pool/log-sync-status')
export const syncUpstreamLogs = (accountId: number) => apiClient.post('/admin/a6pool/log-sync', null, { params: { account_id: accountId } })
export const getBlacklist = (accountId: number) => apiClient.get('/admin/a6pool/blacklist', { params: { account_id: accountId, include_disabled: 1 } })
export const addBlacklist = (payload: Omit<A6BlacklistRecord, 'id' | 'enabled'>) => apiClient.post('/admin/a6pool/blacklist', payload)
export const updateBlacklist = (id: number, payload: { enabled?: boolean; reason?: string; notes?: string }) => apiClient.put(`/admin/a6pool/blacklist/${id}`, payload)

export interface A6Account {
  ID: number
  Name: string
  BaseURL: string
  UserID: number
  Enabled: boolean
  LastCheckAt: string | null
  LastCheckOK: boolean | null
  CreatedAt: string
  UpdatedAt: string
}

export interface A6Token {
  id: number
  name: string
  status: number
  remain_quota: number
  unlimited_quota: boolean
  expired_time: number
  routing_preference: string
}

export interface A6Channel {
  listing_id: number
  channel_id: number
  supplier_id: number
  channel_name: string
  model_name: string
  input_price_micros: number
  output_price_micros: number
  recent_success_rate: number
  p50_ttft_ms: number
  recent_p50_ms: number
  throughput_tps: number
  cache_hit_rate_24h: number
  cache_hit_state: string
  sample_count: number
  realtime_ratio_usd: number
  realtime_ratio_cny: number
  realtime_ratio_domestic: boolean
  smart_routing_labels: string[] | null
  listing_availability: number
  supplier_channel_disabled: boolean
  user_channel_disabled: boolean
  is_seed: boolean
  last_failure_code: string
  svg_test_protocol_enabled: boolean
  svg_custom_test_enabled: boolean
  svg_prompt_version: number
  test_endpoint: string
  last_test_response_ms: number
  last_test_time: number
  model_detection_supported: boolean
  ref_images_supported: boolean
  custom_image_test: boolean
  claude_capability_badge: boolean
  claude_code_recommended: boolean
  brand: string
  supplier_name: string
}

export interface A6PelicanImage {
  created_at: number
  prompt_name: string
  prompt_version: number
  svg_base64: string
}

export interface A6PelicanLatest {
  hover_enabled: boolean
  item: A6PelicanImage | null
  prompt_version: number
}

export const getPelicanLatest = (accountId: number, channelId: number, model: string) =>
  apiClient.get('/admin/a6pool/pelican-latest', {
    params: { account_id: accountId, channel_id: channelId, model }
  })

export interface A6Snapshot {
  ID: number
  SubscriptionID: number
  ConfigVersion: number
  Body: Record<string, unknown> | null
  Channels: unknown[] | null
  Reason: string
  CreatedAt: string
}

export interface A6PoolChannel {
  channel_id: number
  channel_name: string
  state: string
  route_effective: boolean
  user_priority: number | null
  removed_at: number
  ratio?: number
  success_rate_bp?: number
  ttft_ms?: number
  cache_hit_rate_bps?: number
  cache_hit_state?: string
  sample_count?: number
}

export interface A6PoolAutoChannel {
  channel_id: number
  channel_name: string
  state: string
  route_effective: boolean
  pool_source?: string
  ratio_status?: string
  cache_hit_rate_bps?: number
  remain_quota?: number
  ratio?: number
  success_rate_bp?: number
  ttft_ms?: number
  cache_hit_state?: string
  sample_count?: number
}

export interface A6Pool {
  id: number
  config_version: number
  token_id: number
  token_name: string
  model_name: string
  sort_strategy: string
  caps: Record<string, number>
  fallback_enabled: boolean
  auto_pool_enabled: boolean
  min_ratio: string
  max_ratio: string
  min_cache_hit_rate_bps: number | null
  health_status: string
  channels: A6PoolChannel[] | null
  auto_channels: A6PoolAutoChannel[] | null
}

export interface A6Rule {
  ID: number
  AccountID: number
  TokenID: number
  ModelName: string
  Enabled: boolean
  IntervalMinutes: number
  MaxRatioCNY: number
  MinRatioCNY: number
  MaxRatioUSD: number
  MinSuccessRateBp: number
  MaxSuccessRateBp: number
  MaxTTFTMs: number
  MinTTFTMs: number
  MinCacheHitRateBps: number | null
  MaxCacheHitRateBps: number | null
  MaxConcurrencyRatio: number
  MinSampleCount: number
  RequiredTags: string[] | null
  ExcludedTags: string[] | null
  RequireSVGTest: boolean
  WRatio: number
  WSuccess: number
  WLatency: number
  WCache: number
  TopN: number
  ScoreEnter: number
  ScoreExit: number
  MaxRatioDriftPct: number
  MaxChangeRatio: number
  DailyChangeLimit: number
  MinPoolSize: number
  LastRunAt: string | null
  NextRunAt: string | null
  LastRunStatus: string
  LastRunMessage: string
  MemberCount: number
}

export interface A6PlanItem {
  channel_id: number
  channel_name: string
  priority?: number
  score: number
  ratio: number
  ttft_ms: number
  success_rate_bp: number
  cache_hit_rate_bps: number
  labels?: string[] | null
  reason?: string
}

export interface A6RunResult {
  rule_id: number
  token_id: number
  model_name: string
  pool_id: number
  config_version_before: number
  config_version_after: number
  status: string
  message: string
  pool_size_before: number
  pool_size_after: number
  add: A6PlanItem[] | null
  remove: A6PlanItem[] | null
  keep: A6PlanItem[] | null
  skip: A6PlanItem[] | null
  target: A6PlanItem[] | null
  deferred: A6PlanItem[] | null
  caps: Record<string, number>
  warnings: string[] | null
  duration_ms: number
  request_id?: string
  snapshot_at?: string
}

export const getAccounts = () => apiClient.get('/admin/a6pool/accounts')
export const upsertAccount = (payload: {
  name: string
  base_url?: string
  user_id: number
  access_token?: string
  enabled?: boolean
}) =>
  apiClient.post('/admin/a6pool/accounts', payload)
export const testAccount = (id: number) => apiClient.post(`/admin/a6pool/accounts/${id}/test`)

export const getTokens = (accountId: number, refresh = false) =>
  apiClient.get('/admin/a6pool/tokens', { params: { account_id: accountId, refresh: refresh ? 1 : undefined } })
export const getTokenPools = (tokenId: number, accountId: number) =>
  apiClient.get(`/admin/a6pool/tokens/${tokenId}/pools`, { params: { account_id: accountId } })

export const getChannels = (params: {
  account_id: number
  model?: string
  token_id?: number
  page?: number
  page_size?: number
  sort?: string
}) => apiClient.get('/admin/a6pool/channels', { params })

export interface A6DraftItem {
  channel_id: number
  listing_id: number
  channel_name: string
  model_name: string
  ratio: number
  success_rate_bp: number
  ttft_ms: number
  cache_hit_rate_bps: number
  cache_hit_state: string
  sample_count: number
  labels: string[] | null
  score: number
  candidate: boolean
}

export interface A6DraftPreview {
  model_name: string
  total: number
  eligible: number
  top_n: number
  candidates: number
  items: A6DraftItem[]
  rejected: Record<string, number> | null
  snapshot_at: string
}

export const previewDraft = (payload: Record<string, unknown>) =>
  apiClient.post('/admin/a6pool/rules/preview-draft', payload)

export const getRules = (accountId: number) =>
  apiClient.get('/admin/a6pool/rules', { params: { account_id: accountId } })
export const createRule = (payload: Record<string, unknown>) => apiClient.post('/admin/a6pool/rules', payload)
export const updateRule = (id: number, payload: Record<string, unknown>) =>
  apiClient.put(`/admin/a6pool/rules/${id}`, payload)
export const deleteRule = (id: number) => apiClient.delete(`/admin/a6pool/rules/${id}`)
export const previewRule = (id: number) => apiClient.post(`/admin/a6pool/rules/${id}/preview`)
export const runRule = (id: number) => apiClient.post(`/admin/a6pool/rules/${id}/run`)
export const getSnapshots = (id: number) => apiClient.get(`/admin/a6pool/rules/${id}/snapshots`)
export const rollbackRule = (id: number, snapshotId: number) =>
  apiClient.post(`/admin/a6pool/rules/${id}/rollback`, { snapshot_id: snapshotId })
export const getLogs = (params: { rule_id?: number; action?: string; page?: number; page_size?: number }) =>
  apiClient.get('/admin/a6pool/logs', { params })
