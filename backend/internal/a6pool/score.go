package a6pool

import (
	"fmt"
	"math"
	"sort"
	"time"
)

// Spec 是一条规则的全部筛选/评分参数（与 a6_pool_rule 对应）。
type Spec struct {
	MaxRatioCNY float64
	MinRatioCNY float64
	MaxRatioUSD float64

	MinSuccessRateBp int
	MaxSuccessRateBp int // 0 = 不限

	MinTTFTMs int // 0 = 不限
	MaxTTFTMs int

	MinCacheHitRateBps  *int // nil 不限
	MaxCacheHitRateBps  *int // nil 不限
	MaxConcurrencyRatio float64
	MinSampleCount      int
	RequiredTags        []string
	ExcludedTags        []string
	// RequireSVGTest 为 true 时只接受开启 SVG 协议检测的渠道。
	RequireSVGTest bool

	WRatio   float64
	WSuccess float64
	WLatency float64
	WCache   float64

	TopN             int
	ScoreEnter       float64
	ScoreExit        float64
	MaxRatioDriftPct int
}

// DefaultSpec 返回默认参数（已按实测分布校准）。
func DefaultSpec() Spec {
	cache := 3000
	return Spec{
		MaxRatioCNY:         0.12,
		MaxRatioUSD:         0.12,
		MinSuccessRateBp:    9500,
		MaxTTFTMs:           8000,
		MinCacheHitRateBps:  &cache,
		MaxConcurrencyRatio: 0.85,
		MinSampleCount:      10,
		WRatio:              0.40,
		WSuccess:            0.30,
		WLatency:            0.10,
		WCache:              0.20,
		TopN:                3,
		// score_enter/exit 是"综合分下限"，不是绝对质量分：权重归一化后
		// 一个各项都不错的渠道大约落在 0.5~0.9。门槛过高会导致池子长期选不出东西
		// （实测 deepseek-v4.1-flash 224 条里最高综合分约 0.69）。
		ScoreEnter:       0.50,
		ScoreExit:        0.35,
		MaxRatioDriftPct: 20,
	}
}

// RejectReason 是候选被硬阈值淘汰的原因码。
const (
	ReasonUnavailable      = "unavailable"
	ReasonSupplierDisabled = "supplier_channel_disabled"
	ReasonUserDisabled     = "user_channel_disabled"
	ReasonLowSample        = "sample_count_below_min"
	ReasonLowSuccess       = "success_rate_below_min"
	ReasonNoTTFT           = "ttft_missing"
	ReasonSlowTTFT         = "ttft_above_max"
	ReasonLowRatio         = "ratio_below_min"
	ReasonHighRatio        = "ratio_above_max"
	ReasonHighSuccess      = "success_rate_above_max"
	ReasonFastTTFT         = "ttft_below_min"
	ReasonHighCache        = "cache_hit_above_max"
	ReasonLowCache         = "cache_hit_below_min"
	ReasonMissingTag       = "required_tag_missing"
	ReasonExcludedTag      = "tag_excluded"
	ReasonHighConcurrency  = "concurrency_above_max"
	ReasonSVGTestRequired  = "svg_test_required"
)

// Candidate 是评分后的一个候选渠道。
type Candidate struct {
	Channel Channel
	Score   float64
	// Ratios 是用于评分的倍率（国产模型用 cny，否则 usd）。
	Ratio float64
	// CacheUsed 为 false 表示缓存维度无数据，评分时已重新归一化权重。
	CacheUsed bool
	// Parts 是各维度归一化得分，便于 UI 展示。
	Parts Parts
	// Rejected 非空表示被硬阈值淘汰。
	Rejected string
}

// Parts 是各维度归一化得分（0..1）。
type Parts struct {
	Ratio   float64 `json:"ratio"`
	Success float64 `json:"success"`
	Latency float64 `json:"latency"`
	Cache   float64 `json:"cache"`
}

// ConcurrencyLookup 返回某 channel 当前并发占用（active/limit），ok=false 表示无数据。
type ConcurrencyLookup func(channelID int64) (active, limit int, ok bool)

// Evaluate 对一个渠道做硬阈值过滤 + 加权评分。
//
// 规则：
//   - 硬阈值任一不满足 → Rejected 非空，Score=0，但 Parts/Ratio 仍填好以便 UI 展示；
//   - 缓存率无数据（no_calls/no_data）时跳过该维度并重新归一化权重；
//   - 倍率方向"越小越好"，归一化用上限做分母。
func Evaluate(ch Channel, spec Spec, conc ConcurrencyLookup) Candidate {
	cand := Candidate{Channel: ch}
	cand.Ratio = effectiveRatio(ch)
	cand.Parts = Parts{
		Ratio:   clamp01((spec.MaxRatioCNY - cand.Ratio) / math.Max(spec.MaxRatioCNY, 1e-9)),
		Success: clamp01(float64(ch.RecentSuccessRate-spec.MinSuccessRateBp+500) / 1000.0),
		Latency: clamp01(1 - float64(ch.P50TTFTMs)/math.Max(float64(spec.MaxTTFTMs), 1)),
	}

	// 缓存维度：只有 state=rate 才算有数据；zero 是真 0%。
	if spec.MinCacheHitRateBps != nil {
		switch ch.CacheHitState {
		case "rate", "zero":
			cand.Parts.Cache = clamp01(float64(ch.CacheHitRate24h) / 10000.0)
			cand.CacheUsed = true
		default: // no_calls / no_data / 空
			cand.CacheUsed = false
		}
	}

	// 失败原因按"便宜的先判"顺序，便于 UI 给出最相关原因。
	switch {
	case ch.ListingAvailability != 1:
		cand.Rejected = ReasonUnavailable
	case ch.SupplierChannelDisabled:
		cand.Rejected = ReasonSupplierDisabled
	case ch.UserChannelDisabled:
		cand.Rejected = ReasonUserDisabled
	case ch.SampleCount < spec.MinSampleCount:
		cand.Rejected = ReasonLowSample
	case ch.RecentSuccessRate < spec.MinSuccessRateBp:
		cand.Rejected = ReasonLowSuccess
	case spec.MaxSuccessRateBp > 0 && ch.RecentSuccessRate > spec.MaxSuccessRateBp:
		cand.Rejected = ReasonHighSuccess
	case ch.P50TTFTMs <= 0:
		cand.Rejected = ReasonNoTTFT
	case ch.P50TTFTMs > spec.MaxTTFTMs:
		cand.Rejected = ReasonSlowTTFT
	case spec.MinTTFTMs > 0 && ch.P50TTFTMs < spec.MinTTFTMs:
		cand.Rejected = ReasonFastTTFT
	case cand.Ratio > effectiveRatioCap(ch, spec):
		cand.Rejected = ReasonHighRatio
	case spec.MinRatioCNY > 0 && cand.Ratio < spec.MinRatioCNY:
		cand.Rejected = ReasonLowRatio
	case spec.MinCacheHitRateBps != nil && cand.CacheUsed && ch.CacheHitRate24h < *spec.MinCacheHitRateBps:
		cand.Rejected = ReasonLowCache
	case spec.MaxCacheHitRateBps != nil && cand.CacheUsed && ch.CacheHitRate24h > *spec.MaxCacheHitRateBps:
		cand.Rejected = ReasonHighCache
	case !hasRequiredTags(ch, spec.RequiredTags):
		cand.Rejected = ReasonMissingTag
	case hasExcludedTag(ch, spec.ExcludedTags):
		cand.Rejected = ReasonExcludedTag
	case spec.RequireSVGTest && !ch.SVGTestProtocolEnabled:
		cand.Rejected = ReasonSVGTestRequired
	}

	if cand.Rejected == "" && conc != nil && spec.MaxConcurrencyRatio > 0 {
		if active, limit, ok := conc(ch.ChannelID); ok && limit > 0 {
			if float64(active)/float64(limit) > spec.MaxConcurrencyRatio {
				cand.Rejected = ReasonHighConcurrency
			}
		}
	}

	if cand.Rejected == "" {
		cand.Score = weightedScore(cand.Parts, spec, cand.CacheUsed)
	}
	return cand
}

func weightedScore(p Parts, spec Spec, cacheUsed bool) float64 {
	if !cacheUsed {
		// 缓存维度无数据：只用手头三个维度，并按原始权重归一化
		w := spec.WRatio + spec.WSuccess + spec.WLatency
		if w <= 0 {
			return 0
		}
		return (spec.WRatio*p.Ratio + spec.WSuccess*p.Success + spec.WLatency*p.Latency) / w
	}
	w := spec.WRatio + spec.WSuccess + spec.WLatency + spec.WCache
	if w <= 0 {
		return 0
	}
	return (spec.WRatio*p.Ratio + spec.WSuccess*p.Success +
		spec.WLatency*p.Latency + spec.WCache*p.Cache) / w
}

// effectiveRatio 返回用于评分的倍率：国产模型看 CNY（不乘汇率），否则看 USD。
func effectiveRatio(ch Channel) float64 {
	if ch.RealtimeRatioDomestic || ch.RealtimeRatioUSD <= 0 {
		if ch.RealtimeRatioCNY > 0 {
			return ch.RealtimeRatioCNY
		}
		return ch.RealtimeRatioUSD
	}
	if ch.RealtimeRatioUSD > 0 {
		return ch.RealtimeRatioUSD
	}
	return ch.RealtimeRatioCNY
}

func effectiveRatioCap(ch Channel, spec Spec) float64 {
	if ch.RealtimeRatioDomestic {
		if spec.MaxRatioCNY > 0 {
			return spec.MaxRatioCNY
		}
		return spec.MaxRatioUSD
	}
	if spec.MaxRatioUSD > 0 {
		return spec.MaxRatioUSD
	}
	return spec.MaxRatioCNY
}

func hasRequiredTags(ch Channel, required []string) bool {
	if len(required) == 0 {
		return true
	}
	have := make(map[string]struct{}, len(ch.SmartRoutingLabels))
	for _, t := range ch.SmartRoutingLabels {
		have[t] = struct{}{}
	}
	for _, t := range required {
		if _, ok := have[t]; !ok {
			return false
		}
	}
	return true
}

func hasExcludedTag(ch Channel, excluded []string) bool {
	for _, t := range excluded {
		for _, got := range ch.SmartRoutingLabels {
			if t == got {
				return true
			}
		}
	}
	return false
}

func clamp01(v float64) float64 {
	switch {
	case math.IsNaN(v):
		return 0
	case v < 0:
		return 0
	case v > 1:
		return 1
	}
	return v
}

// Rank 对候选排序（合格项按分数降序，同分按 channel_id 升序保证稳定；不合格项按 id 排在后面）。
func Rank(cands []Candidate) []Candidate {
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if (a.Rejected == "") != (b.Rejected == "") {
			return a.Rejected == ""
		}
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		return a.Channel.ChannelID < b.Channel.ChannelID
	})
	return cands
}

// DisplaceMargin 是新候选顶替健康在池渠道所需的分数优势（滞回，防来回抖动）。
const DisplaceMargin = 0.03

// ConfirmRounds 是"排名波动/样本不足"这类非紧急原因移出前需要连续确认的轮数。
const ConfirmRounds = 2

// SelectTarget 选择目标集合，并在"新候选 vs 在池渠道"之间做滞回：
//   - 在池渠道只要没被硬阈值淘汰、分数不低于 score_exit、倍率未漂移，就优先保留；
//   - 空位按名次补入 score >= score_enter 的候选；
//   - 满员时新候选必须比当前最弱的在池渠道高出 DisplaceMargin 才顶替。
//
// 这样指标小幅波动不会导致每轮换人，只有真的变差/明显更优才会变更。
func SelectTarget(ranked []Candidate, members []MemberSnapshot, spec Spec) []Candidate {
	n := spec.TopN
	if n <= 0 {
		n = 3
	}
	snap := make(map[int64]MemberSnapshot, len(members))
	for _, m := range members {
		snap[m.ChannelID] = m
	}

	chosen := make([]Candidate, 0, n)
	inChosen := make(map[int64]struct{}, n)

	// 第一轮：健康的在池渠道先占位（在池渠道优先于任何新候选）。
	for _, c := range ranked {
		if c.Rejected != "" {
			break // ranked 已把淘汰项排在最后
		}
		m, isMember := snap[c.Channel.ChannelID]
		if !isMember {
			continue
		}
		if c.Score < spec.ScoreExit {
			continue
		}
		if RatioDrifted(m.SnapRatio, c.Ratio, spec.MaxRatioDriftPct) {
			continue
		}
		if len(chosen) >= n {
			break
		}
		chosen = append(chosen, c)
		inChosen[c.Channel.ChannelID] = struct{}{}
	}

	// 第二轮：补空位 / 明显更优才顶替最弱的在池渠道。
	for _, c := range ranked {
		if c.Rejected != "" {
			break
		}
		id := c.Channel.ChannelID
		if _, ok := inChosen[id]; ok {
			continue
		}
		if _, isMember := snap[id]; isMember {
			// 已在池但第一轮没占到位（分数跌破 exit / 漂移 / 超出 topN），
			// 不参与"顶替自己人"。
			continue
		}
		if c.Score < spec.ScoreEnter {
			continue
		}
		if len(chosen) < n {
			chosen = append(chosen, c)
			inChosen[id] = struct{}{}
			continue
		}
		weakest := 0
		for i := range chosen {
			if chosen[i].Score < chosen[weakest].Score {
				weakest = i
			}
		}
		if c.Score >= chosen[weakest].Score+DisplaceMargin {
			delete(inChosen, chosen[weakest].Channel.ChannelID)
			chosen[weakest] = c
			inChosen[id] = struct{}{}
		}
	}
	sort.SliceStable(chosen, func(i, j int) bool {
		if chosen[i].Score != chosen[j].Score {
			return chosen[i].Score > chosen[j].Score
		}
		return chosen[i].Channel.ChannelID < chosen[j].Channel.ChannelID
	})
	return chosen
}

// isAvailabilityReason 判断是否属于"渠道已经不可用"的硬原因（立即移出、不走防抖）。
func isAvailabilityReason(reason string) bool {
	switch reason {
	case ReasonUnavailable, ReasonSupplierDisabled, ReasonUserDisabled:
		return true
	}
	return false
}

// Select 返回应入池的候选（top-N 且分数达到 score_enter）。
func Select(ranked []Candidate, spec Spec) []Candidate {
	n := spec.TopN
	if n <= 0 {
		n = 3
	}
	out := make([]Candidate, 0, n)
	for _, c := range ranked {
		if c.Rejected != "" {
			break
		}
		if c.Score < spec.ScoreEnter {
			continue
		}
		out = append(out, c)
		if len(out) == n {
			break
		}
	}
	return out
}

// Priorities 按排名分配优先级。
//
// top_n <= 10 时用设计里的 100/90/80…；超过 10 条时按 10..100 均匀展开，
// 避免"第 10 名之后全是 10"的并列（并列时平台无法按我们的意图排序）。
func Priorities(n int) []int {
	out := make([]int, n)
	for i := 0; i < n; i++ {
		var p int
		if n <= 10 {
			p = 100 - i*10
		} else {
			p = 100 - int(math.Round(float64(i)*90/float64(n-1)))
		}
		if p < 10 {
			p = 10
		}
		out[i] = p
	}
	return out
}

// CapsFor 用池内渠道的最高价生成价格上限（0 表示该维度不限）。
func CapsFor(cands []Candidate) Caps {
	var caps Caps
	for _, c := range cands {
		ch := c.Channel
		if ch.InputMicros > caps.InputMicros {
			caps.InputMicros = ch.InputMicros
		}
		if ch.OutputMicros > caps.OutputMicros {
			caps.OutputMicros = ch.OutputMicros
		}
		if ch.CacheReadMicros > caps.CacheReadMicros {
			caps.CacheReadMicros = ch.CacheReadMicros
		}
		if ch.CacheWriteMicros > caps.CacheWriteMicros {
			caps.CacheWriteMicros = ch.CacheWriteMicros
		}
		if ch.PerRequestMicros > caps.PerRequestMicros {
			caps.PerRequestMicros = ch.PerRequestMicros
		}
	}
	return caps
}

// RatioDrifted 报告当前倍率相对入池快照是否上涨超过阈值。
func RatioDrifted(snapRatio, currentRatio float64, pct int) bool {
	if snapRatio <= 0 || pct <= 0 {
		return false
	}
	return currentRatio > snapRatio*(1+float64(pct)/100)
}

// Action 是一次 reconcile 里对单个渠道的处理动作。
type Action string

const (
	ActionAdd        Action = "add"
	ActionRemove     Action = "remove"
	ActionKeep       Action = "keep"
	ActionSkip       Action = "skip"
	ActionDefer      Action = "defer"
	ActionCreatePool Action = "create_pool"
	ActionError      Action = "error"
	ActionRollback   Action = "rollback"
	// ActionReprioritize 表示只重排了池内优先级（成员不变）。
	ActionReprioritize Action = "reprioritize"
	// ActionEnforce 表示成员不变、只把池子的管理配置改成我们的（关自动池/排序/兜底等）。
	ActionEnforce Action = "enforce"
)

// Plan 是一次 reconcile 的计算结果（不产生任何写请求）。
type Plan struct {
	RuleID   int64
	TokenID  int64
	Model    string
	PoolID   int64
	Version  int64
	Selected []Candidate // 理想目标集合（已按分数排序，未受单轮幅度限制）
	Final    []Candidate // 本轮实际写入集合（顺序即优先级），空池保护后才会有值
	Priority map[int64]int
	Caps     Caps

	Add            []Candidate
	Remove         []MemberSnapshot
	RemoveReason   map[int64]string
	Keep           []Candidate
	Skip           []Candidate
	Defer          []Candidate      // 因单轮幅度限制被推迟的新增
	DeferredRemove []MemberSnapshot // 因单轮幅度限制被推迟的移除
	ConfirmRemove  []int64          // 本轮累加"待确认移除"计数的渠道

	PoolSizeBefore int
	PoolSizeAfter  int
	Warnings       []string
}

// MemberSnapshot 是我们本地记录的池成员（含入池快照）。
type MemberSnapshot struct {
	ChannelID    int64
	ChannelName  string
	Priority     int
	JoinedAt     time.Time
	SnapRatio    float64
	SnapScore    float64
	SnapSuccess  int
	SnapTTFT     int
	SnapCacheBps int
	// PendingRemove 是连续被判"应移出"的轮数（防抖用）。
	PendingRemove int
}

// BuildPlan 计算 diff：目标集合 vs 当前池成员。
//
// 规则（与设计稿一致）：
//   - 目标集合 = Select 的结果；
//   - add = 目标中不在池里的；
//   - remove = 池里的，但不满足硬阈值/跌出 top-N/倍率漂移/分数低于 exit；
//   - 幅度限制：变更总数 <= ceil(len(pool)*maxChangeRatio)，最小 1；
//   - 空池保护：若移除后池会小于 minPoolSize，则取消移除。
func BuildPlan(ruleID, tokenID int64, model string, poolID, version int64,
	ranked []Candidate, members []MemberSnapshot, spec Spec,
	maxChangeRatio float64, minPoolSize int, now time.Time, minDwell time.Duration) Plan {

	plan := Plan{
		RuleID: ruleID, TokenID: tokenID, Model: model,
		PoolID: poolID, Version: version,
		Priority:     make(map[int64]int),
		RemoveReason: make(map[int64]string),
	}
	if minPoolSize <= 0 {
		minPoolSize = 1
	}

	target := SelectTarget(ranked, members, spec)
	plan.Selected = target
	plan.Caps = CapsFor(target)
	plan.PoolSizeBefore = len(members)

	memberByID := make(map[int64]MemberSnapshot, len(members))
	for _, m := range members {
		memberByID[m.ChannelID] = m
	}
	scoreByID := make(map[int64]Candidate, len(ranked))
	for _, c := range ranked {
		scoreByID[c.Channel.ChannelID] = c
	}
	targetSet := make(map[int64]struct{}, len(target))
	for _, c := range target {
		targetSet[c.Channel.ChannelID] = struct{}{}
	}

	// 目标里新增 / 保留
	var adds []Candidate
	var keeps []Candidate
	for _, c := range target {
		if _, ok := memberByID[c.Channel.ChannelID]; ok {
			keeps = append(keeps, c)
		} else {
			adds = append(adds, c)
		}
	}

	// 需要移除的，按紧急程度排序：硬阈值/不可用/漂移 先动，rank_out 最后
	type removal struct {
		member MemberSnapshot
		reason string
		urgent bool
	}
	var removals []removal
	for _, m := range members {
		if _, keep := targetSet[m.ChannelID]; keep {
			continue
		}
		cand, seen := scoreByID[m.ChannelID]
		reason, urgent := "rank_out", false
		switch {
		case !seen:
			reason, urgent = ReasonUnavailable, true
		case cand.Rejected != "":
			reason, urgent = cand.Rejected, isAvailabilityReason(cand.Rejected)
		case cand.Score < spec.ScoreExit:
			reason, urgent = "score_below_exit", false
		case RatioDrifted(m.SnapRatio, cand.Ratio, spec.MaxRatioDriftPct):
			reason, urgent = "ratio_drift", false
		}
		// 指标类原因（成功率/延迟/缓存/倍率/排名/样本）都是噪声大户：
		// 先看"刚入池保护期"，再看"连续两轮确认"；只有不可用类原因立即动。
		if !urgent && minDwell > 0 && !m.JoinedAt.IsZero() && now.Sub(m.JoinedAt) < minDwell {
			// 保护期内不移出，但确认计数照常累计：保护期一过即可按已确认次数处理
			plan.DeferredRemove = append(plan.DeferredRemove, m)
			plan.ConfirmRemove = append(plan.ConfirmRemove, m.ChannelID)
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("dwell_hold:%d(%s)", m.ChannelID, reason))
			continue
		}
		if !urgent && m.PendingRemove+1 < ConfirmRounds {
			plan.DeferredRemove = append(plan.DeferredRemove, m)
			plan.ConfirmRemove = append(plan.ConfirmRemove, m.ChannelID)
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("pending_confirm:%d(%d/%d)", m.ChannelID, m.PendingRemove+1, ConfirmRounds))
			continue
		}
		removals = append(removals, removal{member: m, reason: reason, urgent: urgent})
	}
	sort.SliceStable(removals, func(i, j int) bool {
		if removals[i].urgent != removals[j].urgent {
			return removals[i].urgent
		}
		return removals[i].member.Priority > removals[j].member.Priority
	})

	// 单轮幅度：一次"换人"算一处变更（删除 + 同批补位），池子不满 topN 时补位不计预算。
	limit := changeLimit(len(members), maxChangeRatio, spec.TopN)
	addQueue := append([]Candidate(nil), adds...)
	removedSet := make(map[int64]struct{}, len(removals))
	var appliedAdds []Candidate
	budget := limit
	for _, rm := range removals {
		if budget <= 0 {
			plan.DeferredRemove = append(plan.DeferredRemove, rm.member)
			plan.Warnings = append(plan.Warnings, "deferred_remove:"+itoa(rm.member.ChannelID))
			continue
		}
		if len(addQueue) > 0 {
			// 有替补：同一批 PUT 里原子换人，池子不出现空窗
			appliedAdds = append(appliedAdds, addQueue[0])
			addQueue = addQueue[1:]
			removedSet[rm.member.ChannelID] = struct{}{}
			budget--
			continue
		}
		// 没有替补：只有在移除后仍 >= minPoolSize 时才允许纯减少
		if len(members)-len(removedSet)-1 < minPoolSize {
			plan.DeferredRemove = append(plan.DeferredRemove, rm.member)
			plan.Warnings = append(plan.Warnings, "removal_blocked_min_pool_size:"+itoa(rm.member.ChannelID))
			continue
		}
		removedSet[rm.member.ChannelID] = struct{}{}
		budget--
	}

	// 池子不满 topN 时尽快补满（新增不会影响既有流量，不受幅度预算限制）
	sizeAfter := len(members) - len(removedSet) + len(appliedAdds)
	for sizeAfter < spec.TopN && len(addQueue) > 0 {
		appliedAdds = append(appliedAdds, addQueue[0])
		addQueue = addQueue[1:]
		sizeAfter++
	}
	if len(addQueue) > 0 {
		plan.Defer = append(plan.Defer, addQueue...)
		for _, c := range addQueue {
			plan.Warnings = append(plan.Warnings, "deferred_add:"+itoa(c.Channel.ChannelID))
		}
	}

	// 记录实际动作
	appliedAddSet := make(map[int64]struct{}, len(appliedAdds))
	for _, c := range appliedAdds {
		appliedAddSet[c.Channel.ChannelID] = struct{}{}
		plan.Add = append(plan.Add, c)
	}
	for _, rm := range removals {
		if _, ok := removedSet[rm.member.ChannelID]; ok {
			plan.Remove = append(plan.Remove, rm.member)
			plan.RemoveReason[rm.member.ChannelID] = rm.reason
		}
	}

	// Final = 目标中本轮能落地的（保留 + 已补位新增）+ 被推迟移除的成员
	final := make([]Candidate, 0, len(target))
	inFinal := make(map[int64]struct{}, len(target))
	for _, c := range target {
		id := c.Channel.ChannelID
		if _, removed := removedSet[id]; removed {
			continue
		}
		if _, isMember := memberByID[id]; isMember {
			final = append(final, c)
			inFinal[id] = struct{}{}
			continue
		}
		if _, added := appliedAddSet[id]; added {
			final = append(final, c)
			inFinal[id] = struct{}{}
		}
	}
	deferredSorted := append([]MemberSnapshot(nil), plan.DeferredRemove...)
	sort.SliceStable(deferredSorted, func(i, j int) bool {
		return deferredSorted[i].Priority > deferredSorted[j].Priority
	})
	for _, m := range deferredSorted {
		if _, ok := inFinal[m.ChannelID]; ok {
			continue
		}
		c, seen := scoreByID[m.ChannelID]
		if !seen {
			c = Candidate{Channel: Channel{ChannelID: m.ChannelID, ChannelName: m.ChannelName}}
		}
		final = append(final, c)
		inFinal[m.ChannelID] = struct{}{}
	}
	for _, c := range final {
		if _, isMember := memberByID[c.Channel.ChannelID]; isMember {
			plan.Keep = append(plan.Keep, c)
		}
	}
	plan.Final = final
	if len(final) > 0 {
		// caps 必须覆盖真正写入的集合（而不是理想目标集）
		plan.Caps = CapsFor(final)
	}
	for i, c := range final {
		plan.Priority[c.Channel.ChannelID] = Priorities(len(final))[i]
	}
	plan.PoolSizeAfter = len(final)

	// 落选展示
	for _, c := range ranked {
		if c.Rejected != "" {
			plan.Skip = append(plan.Skip, c)
		}
	}
	return plan
}

// changeLimit 返回单轮最多允许的变更条数。
//
// 空池（n==0）首轮允许直接建满 topN 条；否则为 ceil(n*ratio)，至少 1 条。
func changeLimit(n int, ratio float64, topN int) int {
	if n == 0 {
		if topN < 1 {
			return 1
		}
		return topN
	}
	if ratio <= 0 || ratio >= 1 {
		return n
	}
	limit := int(math.Ceil(float64(n) * ratio))
	if limit < 1 {
		limit = 1
	}
	return limit
}

func splitByLimit(add []Candidate, limit int) (kept, deferred []Candidate) {
	if limit >= len(add) {
		return add, nil
	}
	if limit < 0 {
		limit = 0
	}
	return add[:limit], add[limit:]
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
