// Package a6pool 实现 a6api 上游「智能入池」：按规则从广场渠道里筛选、
// 评分、取 top-N，维护「令牌 × 模型」路由池的手动渠道集合。
//
// 与 sub2api 网关完全解耦：本包只调用 a6api 的用户开发 API，不参与请求转发，
// 不注册平台、不影响现有账号/分组/调度。
package a6pool

import "time"

// Channel 是 /api/marketplace/channels/search 返回的一行（只保留用到的字段）。
//
// 注意：score 结构依赖这些字段的语义，取值单位见各字段注释。
type Channel struct {
	ListingID   int64  `json:"listing_id"`
	ChannelID   int64  `json:"channel_id"`
	SupplierID  int64  `json:"supplier_id"`
	ChannelName string `json:"channel_name"`
	ModelName   string `json:"model_name"`

	ChargeType       string `json:"charge_type"`
	PricingUnit      string `json:"pricing_unit"`
	InputMicros      int64  `json:"input_price_micros"`
	OutputMicros     int64  `json:"output_price_micros"`
	CacheReadMicros  int64  `json:"cache_read_price_micros"`
	CacheWriteMicros int64  `json:"cache_write_price_micros"`
	PerRequestMicros int64  `json:"per_request_price_micros"`

	// 万分比：10000 = 100%
	RecentSuccessRate int `json:"recent_success_rate"`
	// 毫秒，首字延迟
	P50TTFTMs int `json:"p50_ttft_ms"`
	// 毫秒，总耗时（仅展示）
	RecentP50Ms int `json:"recent_p50_ms"`
	// tokens/s
	ThroughputTPS float64 `json:"throughput_tps"`
	// 万分比 + 状态；state 取值 rate/no_calls/zero/no_data
	CacheHitRate24h int    `json:"cache_hit_rate_24h"`
	CacheHitState   string `json:"cache_hit_state"`

	SampleCount int `json:"sample_count"`

	// 倍率（销售价 / 官方价）
	RealtimeRatioUSD      float64 `json:"realtime_ratio_usd"`
	RealtimeRatioCNY      float64 `json:"realtime_ratio_cny"`
	RealtimeRatioDomestic bool    `json:"realtime_ratio_domestic"`

	SmartRoutingLabels []string `json:"smart_routing_labels"`

	AuthenticityGuaranteed bool   `json:"authenticity_guaranteed"`
	AuthenticityBadgeKey   string `json:"authenticity_guarantee_badge_key"`

	ListingAvailability     int  `json:"listing_availability"` // 1 可用，0 不可用
	SupplierChannelDisabled bool `json:"supplier_channel_disabled"`
	UserChannelDisabled     bool `json:"user_channel_disabled"`
	IsSeed                  bool `json:"is_seed"`

	PriceChangeDirection string `json:"price_change_direction"` // up/down/""
	LastFailureCode      string `json:"last_failure_code"`
	LastSampleAt         int64  `json:"last_sample_at"`

	// 上游的"检测"相关字段（上游前端用 SVG 图标/链接展示）。
	SVGTestProtocolEnabled  bool   `json:"svg_test_protocol_enabled"` // 是否开启 SVG 协议检测
	SVGCustomTestEnabled    bool   `json:"svg_custom_test_enabled"`   // 是否支持自定义 SVG 检测
	SVGPromptVersion        int    `json:"svg_prompt_version"`
	TestEndpoint            string `json:"test_endpoint"` // chat / responses …
	LastTestResponseMs      int    `json:"last_test_response_ms"`
	LastTestTime            int64  `json:"last_test_time"` // unix 秒，0 = 从未检测
	ModelDetectionSupported bool   `json:"model_detection_supported"`
	RefImagesSupported      bool   `json:"ref_images_supported"`
	CustomImageTest         bool   `json:"custom_image_test"`
	ClaudeCapabilityBadge   bool   `json:"claude_capability_badge"`
	ClaudeCodeRecommended   bool   `json:"claude_code_recommended"`
	Brand                   string `json:"brand"`
	SupplierName            string `json:"supplier_name"`
	Description             string `json:"description"`

	MerchantBlockStats *MerchantBlockStats `json:"merchant_block_stats"`

	OfficialPrice *OfficialPrice `json:"official_price"`
}

// MerchantBlockStats 是该渠道被用户屏蔽的统计，用于口碑判断。
type MerchantBlockStats struct {
	Scope         string `json:"scope"`
	BlockCount    int    `json:"block_count"`
	EligibleUsers int    `json:"eligible_users"`
}

// OfficialPrice 是官方价（micros），用于换算倍率。
type OfficialPrice struct {
	Source       string `json:"source"`
	ProviderID   string `json:"provider_id"`
	ModelID      string `json:"model_id"`
	InputMicros  int64  `json:"input_price_micros"`
	OutputMicros int64  `json:"output_price_micros"`
}

// PelicanLatest 是某渠道某模型"最近一次鹈鹕 SVG 检测"的结果。
type PelicanLatest struct {
	HoverEnabled  bool          `json:"hover_enabled"`
	Item          *PelicanImage `json:"item"`
	PromptVersion int           `json:"prompt_version"`
}

// PelicanImage 是一张鹈鹕 SVG（base64，可直接嵌成 data URL）。
type PelicanImage struct {
	CreatedAt     int64  `json:"created_at"`
	PromptName    string `json:"prompt_name"`
	PromptVersion int    `json:"prompt_version"`
	SVGBase64     string `json:"svg_base64"`
}

// Concurrency 是并发查询接口返回的一项（按 listing 聚合）。
type Concurrency struct {
	ChannelID    int64   `json:"channel_id"`
	SupplierID   int64   `json:"supplier_id"`
	ListingIDs   []int64 `json:"listing_ids"`
	Active       int     `json:"active"`
	Quality      string  `json:"quality"`
	SampledAtMs  int64   `json:"sampled_at_ms"`
	StaleAfterMs int64   `json:"stale_after_ms"`
	Limit        struct {
		State string `json:"state"` // configured / unset
		Value int    `json:"value"`
	} `json:"limit"`
}

// Pool 是 /api/subscriptions/{id} 返回的路由池（只保留用到的字段）。
type Pool struct {
	ID                 int64             `json:"id"`
	ConfigVersion      int64             `json:"config_version"`
	TokenID            int64             `json:"token_id"`
	TokenName          string            `json:"token_name"`
	ModelName          string            `json:"model_name"`
	SortStrategy       string            `json:"sort_strategy"`
	UserPriorities     map[string]int    `json:"user_priorities"`
	Caps               Caps              `json:"caps"`
	FallbackEnabled    bool              `json:"fallback_enabled"`
	FallbackEffective  bool              `json:"fallback_effective"`
	AutoPoolEnabled    bool              `json:"auto_pool_enabled"`
	MinRatio           string            `json:"min_ratio"`
	MaxRatio           string            `json:"max_ratio"`
	RatioCurrency      string            `json:"ratio_currency"`
	MinCacheHitRateBps *int              `json:"min_cache_hit_rate_bps"`
	HealthStatus       string            `json:"health_status"`
	HealthReason       string            `json:"health_reason"`
	Channels           []PoolChannel     `json:"channels"`
	AutoChannels       []PoolAutoChannel `json:"auto_channels"`
}

// PoolChannel 是池里的手动渠道。removed_at != 0 表示已移除的历史记录。
type PoolChannel struct {
	ChannelID      int64  `json:"channel_id"`
	ChannelName    string `json:"channel_name"`
	State          string `json:"state"`
	RouteEffective bool   `json:"route_effective"`
	UserPriority   *int   `json:"user_priority"`
	RemovedAt      int64  `json:"removed_at"`

	// 以下指标由广场搜索结果补齐（仅展示，不参与池配置）。
	Ratio           float64 `json:"ratio,omitempty"`
	SuccessRateBp   int     `json:"success_rate_bp,omitempty"`
	TTFTMs          int     `json:"ttft_ms,omitempty"`
	CacheHitRateBps int     `json:"cache_hit_rate_bps,omitempty"`
	CacheHitState   string  `json:"cache_hit_state,omitempty"`
	SampleCount     int     `json:"sample_count,omitempty"`
}

// PoolAutoChannel 是平台自动池当前选中的渠道。
type PoolAutoChannel struct {
	ChannelID       int64  `json:"channel_id"`
	ChannelName     string `json:"channel_name"`
	State           string `json:"state"`
	RouteEffective  bool   `json:"route_effective"`
	PoolSource      string `json:"pool_source"`
	RatioStatus     string `json:"ratio_status"`
	CacheHitRateBps int    `json:"cache_hit_rate_bps"`
	RemainQuota     int64  `json:"remain_quota"`

	Ratio         float64 `json:"ratio,omitempty"`
	SuccessRateBp int     `json:"success_rate_bp,omitempty"`
	TTFTMs        int     `json:"ttft_ms,omitempty"`
	CacheHitState string  `json:"cache_hit_state,omitempty"`
	SampleCount   int     `json:"sample_count,omitempty"`
}

// Caps 是池的价格上限（micros，0 表示不限）。
type Caps struct {
	InputMicros      int64 `json:"input_price_micros"`
	OutputMicros     int64 `json:"output_price_micros"`
	CacheReadMicros  int64 `json:"cache_read_price_micros"`
	CacheWriteMicros int64 `json:"cache_write_price_micros"`
	PerRequestMicros int64 `json:"per_request_price_micros"`
}

// ActiveChannels 返回当前生效的手动渠道（过滤掉已移除的历史记录）。
func (p *Pool) ActiveChannels() []PoolChannel {
	out := make([]PoolChannel, 0, len(p.Channels))
	for _, ch := range p.Channels {
		if ch.RemovedAt == 0 {
			out = append(out, ch)
		}
	}
	return out
}

// ActiveChannelIDs 返回当前生效的手动渠道编号集合。
func (p *Pool) ActiveChannelIDs() map[int64]struct{} {
	ids := make(map[int64]struct{}, len(p.Channels))
	for _, ch := range p.Channels {
		if ch.RemovedAt == 0 {
			ids[ch.ChannelID] = struct{}{}
		}
	}
	return ids
}

// Token 是 /api/token/{id} 返回的令牌（只保留用到的字段）。
type Token struct {
	ID                int64  `json:"id"`
	Name              string `json:"name"`
	Status            int    `json:"status"` // 1 启用 / 2 停用 / 3 过期 / 4 额度用尽
	RemainQuota       int64  `json:"remain_quota"`
	UnlimitedQuota    bool   `json:"unlimited_quota"`
	ExpiredTime       int64  `json:"expired_time"` // -1 永不过期
	RoutingPreference string `json:"routing_preference"`
}

// Usable 判断令牌此刻能否调用。
func (t *Token) Usable(now time.Time) bool {
	if t == nil || t.Status != 1 {
		return false
	}
	if t.ExpiredTime > 0 && t.ExpiredTime < now.Unix() {
		return false
	}
	if !t.UnlimitedQuota && t.RemainQuota <= 0 {
		return false
	}
	return true
}
