package a6pool

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// SnapshotKeep 是每个规则保留的池配置快照数量（用于回滚）。
const SnapshotKeep = 10

// RunnerOptions 控制 reconcile 的行为。
type RunnerOptions struct {
	// DryRun 为 true 时只计算，不产生任何写请求。
	DryRun bool
	// Now 便于测试注入时间。
	Now func() time.Time
	// Concurrency 是否查询并发接口（默认 true）。
	Concurrency bool
	// StaleAfter 平台指标超过该时长视为陈旧，本轮只读不写。
	StaleAfter time.Duration
}

func (o *RunnerOptions) applyDefaults() {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.StaleAfter <= 0 {
		o.StaleAfter = 3 * time.Minute
	}
}

// Result 是一次 reconcile 的结果，供 API 返回与 UI 预览。
type Result struct {
	RuleID     int64  `json:"rule_id"`
	TokenID    int64  `json:"token_id"`
	Model      string `json:"model_name"`
	PoolID     int64  `json:"pool_id"`
	Version    int64  `json:"config_version_before"`
	NewVersion int64  `json:"config_version_after"`
	Status     string `json:"status"` // ok / dry_run / noop / skipped / error
	Message    string `json:"message"`

	PoolSizeBefore int `json:"pool_size_before"`
	PoolSizeAfter  int `json:"pool_size_after"`

	Add      []PlanItem `json:"add"`
	Remove   []PlanItem `json:"remove"`
	Keep     []PlanItem `json:"keep"`
	Skip     []PlanItem `json:"skip"`
	Target   []PlanItem `json:"target"`   // 理想目标集合（不受单轮幅度限制）
	Deferred []PlanItem `json:"deferred"` // 因单轮幅度/空池保护被推迟的变更
	Caps     Caps       `json:"caps"`
	// Blacklisted 是本轮被人工黑名单剔除的候选数（账户+渠道+模型）。
	Blacklisted int `json:"blacklisted"`
	// BreakerActive 是本轮因熔断被降到最低优先级的渠道数。
	BreakerActive int       `json:"breaker_active"`
	Warnings      []string  `json:"warnings"`
	StartedAt     time.Time `json:"started_at"`
	DurationMS    int       `json:"duration_ms"`
	RequestID     string    `json:"request_id"`
	SnapshotAt    time.Time `json:"snapshot_at"`

	runID string
}

// PlanItem 是返回给前端的一条 diff。
type PlanItem struct {
	ChannelID   int64    `json:"channel_id"`
	ChannelName string   `json:"channel_name"`
	Priority    int      `json:"priority,omitempty"`
	Score       float64  `json:"score"`
	Ratio       float64  `json:"ratio"`
	TTFTMs      int      `json:"ttft_ms"`
	SuccessRate int      `json:"success_rate_bp"`
	CacheHitBps int      `json:"cache_hit_rate_bps"`
	Labels      []string `json:"labels,omitempty"`
	Reason      string   `json:"reason,omitempty"`
}

func planItem(c Candidate, priority int) PlanItem {
	item := PlanItem{
		ChannelID:   c.Channel.ChannelID,
		ChannelName: c.Channel.ChannelName,
		Priority:    priority,
		Score:       round4(c.Score),
		Ratio:       round6(c.Ratio),
		TTFTMs:      c.Channel.P50TTFTMs,
		SuccessRate: c.Channel.RecentSuccessRate,
		CacheHitBps: c.Channel.CacheHitRate24h,
		Labels:      c.Channel.SmartRoutingLabels,
		Reason:      c.Rejected,
	}
	return item
}

func round4(v float64) float64 { return math.Round(v*10000) / 10000 }
func round6(v float64) float64 { return math.Round(v*1000000) / 1000000 }

// Runner 执行一次规则的 reconcile。
type Runner struct {
	store  *Store
	client *Client
	opts   RunnerOptions
}

// NewRunner 构造 Runner。
func NewRunner(store *Store, client *Client, opts RunnerOptions) *Runner {
	opts.applyDefaults()
	return &Runner{store: store, client: client, opts: opts}
}

// Run 执行一条规则。
//
// 流程：校验令牌 → 找池 → 采集渠道 → 评分 → diff → 幅度/空池保护 →
// 快照 → 单次原子写入 → 更新本地成员与决策日志。
func (r *Runner) Run(ctx context.Context, rule *Rule) (*Result, error) {
	start := r.opts.Now()
	res := &Result{
		RuleID: rule.ID, TokenID: rule.TokenID, Model: rule.ModelName,
		StartedAt: start,
		runID:     newRunID(),
	}
	defer func() { res.DurationMS = int(r.opts.Now().Sub(start).Milliseconds()) }()

	// 1. 令牌可用性
	tok, err := r.client.GetToken(ctx, rule.TokenID)
	if err != nil {
		res.Status = "error"
		res.Message = "get token: " + err.Error()
		return res, err
	}
	if !tok.Usable(start) {
		res.Status = "skipped"
		res.Message = fmt.Sprintf("token not usable (status=%d)", tok.Status)
		return res, nil
	}

	// 2. 找池
	pool, err := r.findPool(ctx, rule)
	if err != nil {
		res.Status = "error"
		res.Message = "list pools: " + err.Error()
		return res, err
	}
	var members []MemberSnapshot
	if pool != nil {
		res.PoolID = pool.ID
		res.Version = pool.ConfigVersion
		local, err := r.store.Members(ctx, rule.ID)
		if err != nil {
			res.Status = "error"
			res.Message = "load members: " + err.Error()
			return res, err
		}
		remote := pool.ActiveChannels()
		local, err = r.adoptRemoteMembers(ctx, rule.ID, pool.ID, local, remote)
		if err != nil {
			res.Status = "error"
			res.Message = err.Error()
			return res, err
		}
		// 远端池才是"池里到底有谁"的唯一真相；本地表只提供入池快照
		// （入池倍率/分数/时间）。这样即使本地与远端不一致，也不会累积漂移。
		members = mergeMembers(remote, local)
	}

	// 3. 采集渠道（含不可用，便于发现池内渠道失效）
	channels, err := r.client.SearchAll(ctx, SearchParams{Model: rule.ModelName, TokenID: rule.TokenID})
	if err != nil {
		res.Status = "error"
		res.Message = "search channels: " + err.Error()
		return res, err
	}
	if len(channels) == 0 {
		res.Status = "skipped"
		res.Message = "no channels listed for this model"
		return res, nil
	}
	blocked, err := r.store.EnabledBlacklistChannelIDs(ctx, rule.AccountID, rule.ModelName)
	if err != nil {
		res.Status = "error"
		res.Message = "load blacklist: " + err.Error()
		return res, err
	}
	channels, res.Blacklisted = filterBlacklisted(channels, blocked)
	if res.Blacklisted > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("blacklisted:%d", res.Blacklisted))
	}
	if len(channels) == 0 {
		res.Status = "skipped"
		res.Message = "all candidates are blacklisted"
		return res, nil
	}
	// 熔断：先按最近的流中断更新状态（dry-run 不写），再取仍然生效的渠道。
	if !r.opts.DryRun {
		if err := r.store.SyncStreamAbortBreakers(ctx, rule.AccountID, rule.ModelName, breakerWindow, breakerShortTTL, breakerLongTTL); err != nil {
			res.Warnings = append(res.Warnings, "sync breaker: "+err.Error())
		}
	}
	breakers, err := r.store.ActiveBreakerChannelIDs(ctx, rule.AccountID, rule.ModelName)
	if err != nil {
		res.Status = "error"
		res.Message = "load breaker: " + err.Error()
		return res, err
	}
	// 平台指标陈旧时不写（读了也没意义，等下一轮）
	if snapAt := r.client.LastSnapshotAt(); !snapAt.IsZero() {
		res.SnapshotAt = snapAt
		if age := start.Sub(snapAt); age > r.opts.StaleAfter {
			res.Warnings = append(res.Warnings, fmt.Sprintf("stale_snapshot:%ds", int(age.Seconds())))
			if !r.opts.DryRun {
				res.Status = "skipped"
				res.Message = fmt.Sprintf("marketplace snapshot is %ds old", int(age.Seconds()))
				return res, nil
			}
		}
	}

	// 4. 评分（先不含并发，再对通过硬阈值的批次补并发数据后复评）
	firstPass := make([]Candidate, 0, len(channels))
	for _, ch := range channels {
		firstPass = append(firstPass, Evaluate(ch, rule.Spec, nil))
	}
	var concLookup ConcurrencyLookup
	if r.opts.Concurrency && rule.MaxConcurrencyRatio > 0 {
		concLookup = r.buildConcurrencyLookup(ctx, firstPass)
	}
	ranked := make([]Candidate, 0, len(firstPass))
	for _, c := range firstPass {
		if concLookup == nil {
			ranked = append(ranked, c)
			continue
		}
		ranked = append(ranked, Evaluate(c.Channel, rule.Spec, concLookup))
	}
	ranked = Rank(ranked)

	// 5. diff
	// 刚入池保护期：至少 2 个执行间隔且不少于 10 分钟，避免"刚换进来又被换走"。
	dwell := 2 * time.Duration(rule.IntervalMinutes) * time.Minute
	if dwell < 10*time.Minute {
		dwell = 10 * time.Minute
	}
	plan := BuildPlan(rule.ID, rule.TokenID, rule.ModelName, res.PoolID, res.Version,
		ranked, members, rule.Spec, rule.MaxChangeRatio, rule.MinPoolSize, start, dwell)
	res.PoolSizeBefore = plan.PoolSizeBefore
	res.PoolSizeAfter = plan.PoolSizeAfter
	res.Caps = plan.Caps
	res.Warnings = plan.Warnings
	for _, c := range plan.Add {
		res.Add = append(res.Add, planItem(c, plan.Priority[c.Channel.ChannelID]))
	}
	for _, m := range plan.Remove {
		res.Remove = append(res.Remove, PlanItem{
			ChannelID: m.ChannelID, ChannelName: m.ChannelName, Priority: m.Priority,
			Ratio: round6(m.SnapRatio), Score: round4(m.SnapScore),
			Reason: plan.RemoveReason[m.ChannelID],
		})
	}
	for _, c := range plan.Keep {
		res.Keep = append(res.Keep, planItem(c, plan.Priority[c.Channel.ChannelID]))
	}
	for _, c := range plan.Skip {
		res.Skip = append(res.Skip, planItem(c, 0))
	}
	for _, c := range plan.Selected {
		res.Target = append(res.Target, planItem(c, plan.Priority[c.Channel.ChannelID]))
	}
	for _, c := range plan.Defer {
		res.Deferred = append(res.Deferred, planItem(c, 0))
	}
	for _, m := range plan.DeferredRemove {
		res.Deferred = append(res.Deferred, PlanItem{
			ChannelID: m.ChannelID, ChannelName: m.ChannelName, Priority: m.Priority,
			Ratio: round6(m.SnapRatio), Score: round4(m.SnapScore), Reason: plan.RemoveReason[m.ChannelID],
		})
	}

	if len(plan.Final) == 0 {
		res.Status = "skipped"
		res.Message = "no eligible channel: keeping the current pool untouched"
		res.Warnings = append(res.Warnings, "empty_target_set")
		return res, nil
	}
	// 成员不变，但池子的"管理配置"还没被接管（自动池仍开 / 排序策略不对 / 兜底还开 /
	// 优先级有并列 / 残留 min-max ratio）：强制写一次纳管配置。
	// 熔断命中：把渠道排到队尾（最低优先级），不影响成员集合。
	if moved := applyBreakerPriority(&plan, breakers); moved > 0 {
		res.BreakerActive = moved
		res.Warnings = append(res.Warnings, fmt.Sprintf("breaker:%d", moved))
	}
	if len(plan.Add) == 0 && len(plan.Remove) == 0 && pool != nil && needsEnforcement(pool) {
		if r.opts.DryRun {
			res.Status = "dry_run"
			res.NewVersion = res.Version
			res.Message = "would enforce managed config (disable auto pool)"
			res.Warnings = append(res.Warnings, "pool_config_not_managed")
			return res, nil
		}
		if err := r.replacePool(ctx, rule, pool, plan, res); err != nil {
			res.Status = "error"
			res.Message = err.Error()
			return res, err
		}
		if err := r.store.LogDecision(ctx, Decision{
			RunID: res.RunID(), RuleID: rule.ID, AccountID: rule.AccountID,
			SubscriptionID: pool.ID, Action: ActionEnforce, Reason: enforcementReason(pool),
			VersionBefore: res.Version, VersionAfter: res.NewVersion, RequestID: res.RequestID,
		}); err != nil {
			res.Warnings = append(res.Warnings, "log enforce: "+err.Error())
		}
		res.Status = "ok"
		res.Message = "managed config enforced"
		return res, nil
	}
	if len(plan.Add) == 0 && len(plan.Remove) == 0 {
		res.Status = "noop"
		res.NewVersion = res.Version
		res.Message = "pool already matches the rule"
		// 只有"待确认移除"时也不写远端，但要把确认计数推进一格，
		// 否则连续两轮确认永远走不到第二格。
		if len(plan.ConfirmRemove) > 0 {
			res.Message = "no write; pending removal confirmation"
		}
		// 成员不变但优先级需要改（熔断生效或到期）：写一次池配置。
		if pool != nil && prioritiesDrifted(pool, plan) {
			if r.opts.DryRun {
				res.Status = "dry_run"
				res.Message = "would rewrite channel priorities"
				return res, nil
			}
			if err := r.replacePool(ctx, rule, pool, plan, res); err != nil {
				res.Status = "error"
				res.Message = err.Error()
				return res, err
			}
			if err := r.store.LogDecision(ctx, Decision{
				RunID: res.RunID(), RuleID: rule.ID, AccountID: rule.AccountID,
				SubscriptionID: pool.ID, Action: ActionEnforce, Reason: "priority_drift",
				VersionBefore: res.Version, VersionAfter: res.NewVersion, RequestID: res.RequestID,
			}); err != nil {
				res.Warnings = append(res.Warnings, "log enforce: "+err.Error())
			}
			res.Status = "ok"
			res.Message = "channel priorities rewritten"
			return res, nil
		}
		// 本轮没有写远端：只推进防抖计数，不动本地优先级（远端才是真相）
		if !r.opts.DryRun {
			if err := r.store.BumpPendingRemove(ctx, rule.ID, plan.ConfirmRemove); err != nil {
				res.Warnings = append(res.Warnings, "bump pending: "+err.Error())
			}
		}
		return res, nil
	}
	if r.opts.DryRun {
		res.Status = "dry_run"
		res.NewVersion = res.Version
		return res, nil
	}

	// 5.5 日变更上限：防抖，避免故障期间反复增删
	if rule.DailyChangeLimit > 0 {
		n, err := r.store.CountChangesSince(ctx, rule.ID, 24*time.Hour)
		if err == nil && n+len(plan.Add)+len(plan.Remove) > rule.DailyChangeLimit {
			res.Status = "skipped"
			res.Message = fmt.Sprintf("daily change limit reached (%d/%d)", n, rule.DailyChangeLimit)
			return res, nil
		}
	}

	// 6. 写入
	if pool == nil {
		if err := r.createPool(ctx, rule, plan, res); err != nil {
			res.Status = "error"
			res.Message = err.Error()
			return res, err
		}
	} else if err := r.replacePool(ctx, rule, pool, plan, res); err != nil {
		res.Status = "error"
		res.Message = err.Error()
		return res, err
	}

	// 7. 本地成员
	if err := r.syncMembers(ctx, rule, res.PoolID, plan, res); err != nil {
		res.Warnings = append(res.Warnings, "sync members: "+err.Error())
	}
	res.Status = "ok"
	return res, nil
}

// findPool 找到该 (token, model) 的池；不存在返回 nil。
func (r *Runner) findPool(ctx context.Context, rule *Rule) (*Pool, error) {
	pools, _, err := r.client.ListPools(ctx, rule.TokenID, []string{rule.ModelName}, 1, 100)
	if err != nil {
		return nil, err
	}
	for i := range pools {
		if pools[i].ModelName == rule.ModelName {
			full, err := r.client.GetPool(ctx, pools[i].ID)
			if err != nil {
				return nil, err
			}
			return full, nil
		}
	}
	return nil, nil
}

// buildConcurrencyLookup 对可能入选的渠道批量查并发。
func (r *Runner) buildConcurrencyLookup(ctx context.Context, cands []Candidate) ConcurrencyLookup {
	listingIDs := make([]int64, 0, len(cands))
	for _, c := range cands {
		if c.Rejected == "" && c.Channel.ListingID > 0 {
			listingIDs = append(listingIDs, c.Channel.ListingID)
		}
	}
	if len(listingIDs) == 0 {
		return nil
	}
	items, err := r.client.QueryConcurrency(ctx, listingIDs)
	if err != nil {
		return nil // 并发数据拿不到就不参与判定，不影响主流程
	}
	type agg struct{ active, limit int }
	byChannel := make(map[int64]agg, len(items))
	for _, it := range items {
		byChannel[it.ChannelID] = agg{active: it.Active, limit: it.Limit.Value}
	}
	return func(channelID int64) (int, int, bool) {
		a, ok := byChannel[channelID]
		if !ok {
			return 0, 0, false
		}
		return a.active, a.limit, true
	}
}

func (r *Runner) desiredBody(rule *Rule, plan Plan, version int64) ReplacePoolConfigBody {
	channels := make([]PoolChannelIn, 0, len(plan.Final))
	for _, c := range plan.Final {
		p := plan.Priority[c.Channel.ChannelID]
		priority := p
		channels = append(channels, PoolChannelIn{ChannelID: c.Channel.ChannelID, Priority: &priority})
	}
	autoOff := false
	caps := plan.Caps
	return ReplacePoolConfigBody{
		ExpectedConfigVersion: version,
		Channels:              channels,
		MinCacheHitRateBps:    nil,
		Caps:                  &caps,
		SortStrategy:          "user_priority_desc",
		AutoPoolEnabled:       &autoOff,
		MinRatio:              "",
		MaxRatio:              "",
		FallbackEnabled:       &autoOff,
	}
}

func (r *Runner) createPool(ctx context.Context, rule *Rule, plan Plan, res *Result) error {
	autoOff := false
	channels := make([]PoolChannelIn, 0, len(plan.Final))
	for _, c := range plan.Final {
		p := plan.Priority[c.Channel.ChannelID]
		channels = append(channels, PoolChannelIn{ChannelID: c.Channel.ChannelID, Priority: &p})
	}
	if len(channels) == 0 {
		return errors.New("no channel available to create the pool")
	}
	body := CreatePoolBody{
		TokenID:         rule.TokenID,
		ModelName:       rule.ModelName,
		Channels:        channels,
		SortStrategy:    "user_priority_desc",
		FallbackEnabled: &autoOff,
		AutoPoolEnabled: &autoOff,
	}
	created, requestID, err := r.client.CreatePool(ctx, body)
	if err != nil {
		if IsCode(err, CodeDuplicatePool) {
			// 并发创建：重新读取后走整体替换
			pool, getErr := r.findPool(ctx, rule)
			if getErr != nil || pool == nil {
				return fmt.Errorf("create pool: duplicate but re-read failed: %w", err)
			}
			res.PoolID = pool.ID
			res.Version = pool.ConfigVersion
			return r.replacePool(ctx, rule, pool, plan, res)
		}
		_ = r.store.LogDecision(ctx, Decision{
			RunID: res.RunID(), RuleID: rule.ID, AccountID: rule.AccountID,
			Action: ActionCreatePool, Reason: "create_failed", ErrorCode: errCode(err),
		})
		return fmt.Errorf("create pool: %w", err)
	}
	res.PoolID = created.ID
	res.Version = created.ConfigVersion
	res.NewVersion = created.ConfigVersion
	res.RequestID = requestID
	if err := r.store.LogDecision(ctx, Decision{
		RunID: res.RunID(), RuleID: rule.ID, AccountID: rule.AccountID,
		SubscriptionID: created.ID, Action: ActionCreatePool,
		VersionBefore: created.ConfigVersion, VersionAfter: created.ConfigVersion,
		Reason: fmt.Sprintf("channels=%d", len(channels)), RequestID: requestID,
	}); err != nil {
		res.Warnings = append(res.Warnings, "log create: "+err.Error())
	}
	return nil
}

func (r *Runner) replacePool(ctx context.Context, rule *Rule, pool *Pool, plan Plan, res *Result) error {
	body := r.desiredBody(rule, plan, pool.ConfigVersion)

	// 写前快照：保存"当前"配置，便于回滚
	currentBody := ReplacePoolConfigBody{
		ExpectedConfigVersion: pool.ConfigVersion,
		Channels:              toPoolChannelIn(pool.ActiveChannels()),
		MinCacheHitRateBps:    pool.MinCacheHitRateBps,
		Caps:                  &pool.Caps,
		SortStrategy:          pool.SortStrategy,
		AutoPoolEnabled:       &pool.AutoPoolEnabled,
		MinRatio:              pool.MinRatio,
		MaxRatio:              pool.MaxRatio,
		FallbackEnabled:       &pool.FallbackEnabled,
	}
	if err := r.store.SaveSnapshot(ctx, rule.ID, pool.ID, pool.ConfigVersion, currentBody, pool.ActiveChannels(), "reconcile", SnapshotKeep); err != nil {
		// 快照失败不阻断，但要让用户知道
		res.Warnings = append(res.Warnings, "save snapshot: "+err.Error())
	}

	updated, requestID, err := r.client.ReplacePoolConfig(ctx, pool.ID, body)
	if err != nil {
		if IsCode(err, CodeVersionConflict) {
			// 版本被外部改动：重读后重试一次
			latest, getErr := r.client.GetPool(ctx, pool.ID)
			if getErr != nil {
				return fmt.Errorf("config version conflict and re-read failed: %w", err)
			}
			body.ExpectedConfigVersion = latest.ConfigVersion
			res.Version = latest.ConfigVersion
			updated, requestID, err = r.client.ReplacePoolConfig(ctx, pool.ID, body)
			if err != nil {
				return fmt.Errorf("replace pool config: %w", err)
			}
		} else {
			_ = r.store.LogDecision(ctx, Decision{
				RunID: res.RunID(), RuleID: rule.ID, AccountID: rule.AccountID,
				SubscriptionID: pool.ID, Action: ActionError,
				Reason: "replace_config", ErrorCode: errCode(err),
			})
			return fmt.Errorf("replace pool config: %w", err)
		}
	}
	res.NewVersion = updated.ConfigVersion
	res.RequestID = requestID
	return nil
}

// syncMembers 把本轮实际写入的集合同步到本地成员表并记决策日志。
//
// 关键：本地成员必须与远端池完全一致（Final 为唯一依据），否则下一轮的
// diff 会把"本地以为是 active、远端其实没有"的渠道算成在池渠道。
func (r *Runner) syncMembers(ctx context.Context, rule *Rule, poolID int64, plan Plan, res *Result) error {
	if err := r.store.SyncMembers(ctx, rule.ID, poolID, plan.Final, plan.Priority, plan.ConfirmRemove); err != nil {
		return err
	}
	for _, c := range plan.Add {
		priority := plan.Priority[c.Channel.ChannelID]
		if err := r.store.LogDecision(ctx, Decision{
			RunID: res.RunID(), RuleID: rule.ID, AccountID: rule.AccountID,
			SubscriptionID: poolID, ChannelID: c.Channel.ChannelID,
			Action: ActionAdd, Score: c.Score,
			Reason:        fmt.Sprintf("priority=%d", priority),
			Metrics:       c.Channel,
			VersionBefore: res.Version, VersionAfter: res.NewVersion,
			RequestID: res.RequestID,
		}); err != nil {
			res.Warnings = append(res.Warnings, "log add: "+err.Error())
		}
	}
	for _, m := range plan.Remove {
		reason := plan.RemoveReason[m.ChannelID]
		if reason == "" {
			reason = "rank_out"
		}
		if err := r.store.LogDecision(ctx, Decision{
			RunID: res.RunID(), RuleID: rule.ID, AccountID: rule.AccountID,
			SubscriptionID: poolID, ChannelID: m.ChannelID,
			Action: ActionRemove, Reason: reason, Score: m.SnapScore,
			VersionBefore: res.Version, VersionAfter: res.NewVersion,
			RequestID: res.RequestID,
		}); err != nil {
			res.Warnings = append(res.Warnings, "log remove: "+err.Error())
		}
	}
	return nil
}

// needsEnforcement 判断池子是否还没按我们的规则纳管。
func needsEnforcement(pool *Pool) bool {
	if pool.AutoPoolEnabled {
		return true
	}
	if pool.SortStrategy != "user_priority_desc" {
		return true
	}
	if pool.FallbackEnabled {
		return true
	}
	if strings.TrimSpace(pool.MinRatio) != "" || strings.TrimSpace(pool.MaxRatio) != "" {
		return true
	}
	if pool.MinCacheHitRateBps != nil {
		return true
	}
	return hasDuplicatePriorities(pool)
}

// enforcementReason 生成纳管理由，写进决策日志。
func enforcementReason(pool *Pool) string {
	reasons := make([]string, 0, 4)
	if pool.AutoPoolEnabled {
		reasons = append(reasons, "auto_pool_on")
	}
	if pool.SortStrategy != "user_priority_desc" {
		reasons = append(reasons, "sort="+pool.SortStrategy)
	}
	if pool.FallbackEnabled {
		reasons = append(reasons, "fallback_on")
	}
	if strings.TrimSpace(pool.MinRatio) != "" || strings.TrimSpace(pool.MaxRatio) != "" {
		reasons = append(reasons, "ratio_limits")
	}
	if pool.MinCacheHitRateBps != nil {
		reasons = append(reasons, "cache_limit")
	}
	if hasDuplicatePriorities(pool) {
		reasons = append(reasons, "priority_ties")
	}
	return strings.Join(reasons, ",")
}

// hasDuplicatePriorities 判断远端池里是否存在重复优先级（含未设置）。
func hasDuplicatePriorities(pool *Pool) bool {
	seen := make(map[int]struct{}, len(pool.Channels))
	for _, ch := range pool.ActiveChannels() {
		if ch.UserPriority == nil {
			return true
		}
		if _, ok := seen[*ch.UserPriority]; ok {
			return true
		}
		seen[*ch.UserPriority] = struct{}{}
	}
	return false
}

const (
	// breakerWindow 统计流中断的滑动窗口。
	breakerWindow = 30 * time.Minute
	// breakerShortTTL / breakerLongTTL：首次命中与窗口内重复命中的熔断时长。
	breakerShortTTL = 2 * time.Hour
	breakerLongTTL  = 6 * time.Hour
)

// applyBreakerPriority 把熔断中的渠道稳定地排到 final 队尾，
// 从而在 Priorities() 里拿到最低优先级（不改变池成员集合）。
func applyBreakerPriority(plan *Plan, breakers map[int64]struct{}) int {
	if plan == nil || len(breakers) == 0 || len(plan.Final) == 0 {
		return 0
	}
	normal := make([]Candidate, 0, len(plan.Final))
	hot := make([]Candidate, 0, len(breakers))
	for _, c := range plan.Final {
		if _, ok := breakers[c.Channel.ChannelID]; ok {
			hot = append(hot, c)
			continue
		}
		normal = append(normal, c)
	}
	if len(hot) == 0 {
		return 0
	}
	plan.Final = append(normal, hot...)
	priority := Priorities(len(plan.Final))
	plan.Priority = make(map[int64]int, len(plan.Final))
	for i, c := range plan.Final {
		plan.Priority[c.Channel.ChannelID] = priority[i]
	}
	return len(hot)
}

// prioritiesDrifted 判断期望优先级与远端池是否一致（熔断生效/到期时靠它触发一次写回）。
func prioritiesDrifted(pool *Pool, plan Plan) bool {
	if pool == nil {
		return false
	}
	for _, ch := range pool.ActiveChannels() {
		want, ok := plan.Priority[ch.ChannelID]
		if !ok {
			continue
		}
		got := 0
		if ch.UserPriority != nil {
			got = *ch.UserPriority
		}
		if got != want {
			return true
		}
	}
	return false
}

// adoptRemoteMembers 在新库/新规则接手已有池时，先把远端成员登记成本地 active。
//
// 不登记的话 pending_remove_rounds 无行可累加，非紧急移除会永远停在
// 1/2 轮确认，池子只能加不能减。dry-run 不写库。
func (r *Runner) adoptRemoteMembers(ctx context.Context, ruleID, poolID int64, local []MemberSnapshot, remote []PoolChannel) ([]MemberSnapshot, error) {
	if r.opts.DryRun || len(local) > 0 || len(remote) == 0 {
		return local, nil
	}
	adopt := make([]MemberSnapshot, 0, len(remote))
	for _, c := range remote {
		m := MemberSnapshot{ChannelID: c.ChannelID, ChannelName: c.ChannelName}
		if c.UserPriority != nil {
			m.Priority = *c.UserPriority
		}
		adopt = append(adopt, m)
	}
	if err := r.store.AdoptMembers(ctx, ruleID, poolID, adopt); err != nil {
		return local, errors.New("adopt members: " + err.Error())
	}
	return r.store.Members(ctx, ruleID)
}

// filterBlacklisted 剔除人工黑名单里的渠道（键：账户+渠道 ID+模型）。
// 黑名单是人工长期维护的硬排除，比阈值评分优先。
func filterBlacklisted(channels []Channel, blocked map[int64]struct{}) ([]Channel, int) {
	if len(blocked) == 0 {
		return channels, 0
	}
	out := make([]Channel, 0, len(channels))
	for _, ch := range channels {
		if _, ok := blocked[ch.ChannelID]; ok {
			continue
		}
		out = append(out, ch)
	}
	return out, len(channels) - len(out)
}

// mergeMembers 用远端池的在用渠道作为成员基准，本地快照补充入池信息。
func mergeMembers(remote []PoolChannel, local []MemberSnapshot) []MemberSnapshot {
	snap := make(map[int64]MemberSnapshot, len(local))
	for _, m := range local {
		snap[m.ChannelID] = m
	}
	out := make([]MemberSnapshot, 0, len(remote))
	for _, ch := range remote {
		if m, ok := snap[ch.ChannelID]; ok {
			if m.ChannelName == "" {
				m.ChannelName = ch.ChannelName
			}
			if ch.UserPriority != nil {
				m.Priority = *ch.UserPriority
			}
			out = append(out, m)
			continue
		}
		m := MemberSnapshot{ChannelID: ch.ChannelID, ChannelName: ch.ChannelName}
		if ch.UserPriority != nil {
			m.Priority = *ch.UserPriority
		}
		out = append(out, m)
	}
	return out
}

func toPoolChannelIn(chs []PoolChannel) []PoolChannelIn {
	out := make([]PoolChannelIn, 0, len(chs))
	for _, ch := range chs {
		out = append(out, PoolChannelIn{ChannelID: ch.ChannelID, Priority: ch.UserPriority})
	}
	return out
}

func errCode(err error) string {
	if apiErr, ok := APIErrorFrom(err); ok {
		return apiErr.Code
	}
	return ""
}

// RunID 返回本次执行的标识，用于串联决策日志。
func (r *Result) RunID() string { return r.runID }

func newRunID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("run-%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
