package a6pool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"
)

// Service 是 a6pool 的业务入口：账户管理、规则 CRUD、试算、执行与回滚。
//
// 与 reconcile.Runner 的分工：Runner 只管"一条规则怎么算、怎么写"，
// Service 负责凭据解密、客户端构造、互斥、调度与结果归一。
type Service struct {
	store      *Store
	cipher     *Cipher
	clientOpts ClientOptions

	mu    sync.Mutex // 保护 locks / pelican 缓存
	locks map[int64]*sync.Mutex

	pelican map[string]pelicanCache
}

// pelicanCache 是"最近一次鹈鹕检测图"的进程内缓存（只读接口，5 分钟足够）。
type pelicanCache struct {
	at   time.Time
	data *PelicanLatest
}

// NewService 构造 Service。cipher 可为 nil（此时凭据读写会报错）。
func NewService(store *Store, cipher *Cipher, opts ClientOptions) *Service {
	return &Service{
		store: store, cipher: cipher, clientOpts: opts,
		locks:   make(map[int64]*sync.Mutex),
		pelican: make(map[string]pelicanCache),
	}
}

// Store 暴露持久层，供 handler 直接读取列表等简单数据。
func (s *Service) Store() *Store { return s.store }

// Cipher 暴露加解密器（用于 handler 生成凭据密文）。
func (s *Service) Cipher() *Cipher { return s.cipher }

// ClientFor 用账户凭据构造客户端。
func (s *Service) ClientFor(ctx context.Context, accountID int64) (*Client, error) {
	account, sealed, err := s.store.GetAccount(ctx, accountID)
	if err != nil {
		return nil, err
	}
	if !account.Enabled {
		return nil, fmt.Errorf("account %d is disabled", accountID)
	}
	if s.cipher == nil {
		return nil, ErrMissingEncKey
	}
	token, err := s.cipher.Decrypt(sealed)
	if err != nil {
		return nil, fmt.Errorf("decrypt access token: %w", err)
	}
	return NewClient(Credentials{
		BaseURL:     account.BaseURL,
		AccessToken: token,
		UserID:      account.UserID,
	}, s.clientOpts), nil
}

// PelicanLatest 返回某渠道某模型最近一次鹈鹕 SVG 检测结果（带 5 分钟缓存）。
//
// 纯只读：不会发起新的检测（发起检测才会计费）。
func (s *Service) PelicanLatest(ctx context.Context, accountID, channelID int64, model string) (*PelicanLatest, error) {
	key := fmt.Sprintf("%d|%d|%s", accountID, channelID, model)
	s.mu.Lock()
	if v, ok := s.pelican[key]; ok && time.Since(v.at) < 5*time.Minute {
		s.mu.Unlock()
		return v.data, nil
	}
	s.mu.Unlock()

	client, err := s.ClientFor(ctx, accountID)
	if err != nil {
		return nil, err
	}
	data, err := client.PelicanLatest(ctx, channelID, model)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	if len(s.pelican) > 500 { // 简单防膨胀
		s.pelican = make(map[string]pelicanCache)
	}
	s.pelican[key] = pelicanCache{at: time.Now(), data: data}
	s.mu.Unlock()
	return data, nil
}

// TestAccount 连通性测试，并记录结果。
func (s *Service) TestAccount(ctx context.Context, accountID int64) (map[string]any, error) {
	client, err := s.ClientFor(ctx, accountID)
	if err != nil {
		return nil, err
	}
	info, err := client.WhoAmI(ctx)
	if markErr := s.store.MarkAccountCheck(ctx, accountID, err == nil); markErr != nil {
		// 记录失败不影响返回值
		_ = markErr
	}
	return info, err
}

// SyncTokens 从 a6api 拉取令牌并写入本地缓存。
func (s *Service) SyncTokens(ctx context.Context, accountID int64) ([]Token, error) {
	client, err := s.ClientFor(ctx, accountID)
	if err != nil {
		return nil, err
	}
	items, _, err := client.ListTokens(ctx, 1, 100)
	if err != nil {
		return nil, err
	}
	for _, t := range items {
		if err := s.store.UpsertToken(ctx, accountID, t, nil); err != nil {
			return nil, err
		}
	}
	return items, nil
}

// ruleLock 返回某规则的互斥锁（单实例内部串行，配合 PG advisory lock 可跨实例）。
func (s *Service) ruleLock(ruleID int64) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.locks[ruleID]
	if !ok {
		l = &sync.Mutex{}
		s.locks[ruleID] = l
	}
	return l
}

// RunRule 执行一条规则。dryRun=true 时只计算不写。
func (s *Service) RunRule(ctx context.Context, ruleID int64, dryRun bool) (*Result, error) {
	rule, err := s.store.GetRule(ctx, ruleID)
	if err != nil {
		return nil, err
	}

	lock := s.ruleLock(ruleID)
	if !lock.TryLock() {
		return nil, errors.New("a6pool: rule is already running")
	}
	defer lock.Unlock()

	client, err := s.ClientFor(ctx, rule.AccountID)
	if err != nil {
		return nil, err
	}
	runner := NewRunner(s.store, client, RunnerOptions{DryRun: dryRun, Concurrency: true})
	res, runErr := runner.Run(ctx, rule)

	// 记录执行状态与下次执行时间（dry-run 不改调度）
	if !dryRun {
		status := "ok"
		if res != nil && res.Status != "" {
			status = res.Status
		}
		msg := ""
		if res != nil {
			msg = res.Message
		}
		if runErr != nil {
			status = "error"
			msg = runErr.Error()
		}
		next := time.Now().Add(time.Duration(rule.IntervalMinutes) * time.Minute)
		if err := s.store.MarkRun(ctx, ruleID, status, msg, next); err != nil {
			return res, err
		}
	}
	return res, runErr
}

// RunDueRules 处理所有到期规则（供定时任务调用）。
func (s *Service) RunDueRules(ctx context.Context, limit int) (int, error) {
	rules, err := s.store.ListDueRules(ctx, limit)
	if err != nil {
		return 0, err
	}
	done := 0
	for i := range rules {
		if ctx.Err() != nil {
			return done, ctx.Err()
		}
		if _, err := s.RunRule(ctx, rules[i].ID, false); err != nil {
			// 单条失败不阻断其它规则，状态已由 RunRule 记录
			continue
		}
		done++
	}
	return done, nil
}

// Rollback 把池恢复到某个快照的配置。
func (s *Service) Rollback(ctx context.Context, ruleID, snapshotID int64) (*Result, error) {
	rule, err := s.store.GetRule(ctx, ruleID)
	if err != nil {
		return nil, err
	}
	sn, err := s.store.GetSnapshot(ctx, ruleID, snapshotID)
	if err != nil {
		return nil, err
	}
	client, err := s.ClientFor(ctx, rule.AccountID)
	if err != nil {
		return nil, err
	}
	// 用快照 body 覆盖，但 expected_config_version 必须用当前版本
	pool, err := client.GetPool(ctx, sn.SubscriptionID)
	if err != nil {
		return nil, err
	}
	var body ReplacePoolConfigBody
	if err := json.Unmarshal(sn.Body, &body); err != nil {
		return nil, fmt.Errorf("decode snapshot: %w", err)
	}
	body.ExpectedConfigVersion = pool.ConfigVersion

	lock := s.ruleLock(ruleID)
	lock.Lock()
	defer lock.Unlock()

	updated, requestID, err := client.ReplacePoolConfig(ctx, sn.SubscriptionID, body)
	if err != nil {
		return nil, err
	}
	_ = s.store.SaveSnapshot(ctx, ruleID, sn.SubscriptionID, updated.ConfigVersion, body, updated.ActiveChannels(), "rollback", SnapshotKeep)

	// 本地成员跟着回滚后的远端池对齐（否则下一轮 diff 会拿旧成员做基准）
	active := updated.ActiveChannels()
	final := make([]Candidate, 0, len(active))
	priorities := make(map[int64]int, len(active))
	for _, ch := range active {
		final = append(final, Candidate{Channel: Channel{ChannelID: ch.ChannelID, ChannelName: ch.ChannelName}})
		if ch.UserPriority != nil {
			priorities[ch.ChannelID] = *ch.UserPriority
		}
	}
	_ = s.store.SyncMembers(ctx, ruleID, sn.SubscriptionID, final, priorities, nil)
	_ = s.store.LogDecision(ctx, Decision{
		RunID: newRunID(), RuleID: ruleID, AccountID: rule.AccountID, SubscriptionID: sn.SubscriptionID,
		Action: ActionRollback, Reason: fmt.Sprintf("snapshot=%d", snapshotID),
		VersionBefore: pool.ConfigVersion, VersionAfter: updated.ConfigVersion,
		RequestID: requestID,
	})
	return &Result{
		RuleID: ruleID, TokenID: rule.TokenID, Model: rule.ModelName,
		PoolID: sn.SubscriptionID, Version: pool.ConfigVersion, NewVersion: updated.ConfigVersion,
		Status: "ok", Message: "rolled back",
	}, nil
}

// FillPoolChannelMetrics 用广场搜索结果为路由池里的渠道补齐展示指标
// （倍率、成功率、首字延迟、缓存命中率）。纯展示用途，失败时保持原样不报错。
//
// 同一 (token, model) 只搜一次；自动池与手动池共用同一份映射。
func (s *Service) FillPoolChannelMetrics(ctx context.Context, client *Client, tokenID int64, pools []Pool) {
	if client == nil || len(pools) == 0 {
		return
	}
	models := make([]string, 0, len(pools))
	seen := make(map[string]struct{}, len(pools))
	for i := range pools {
		model := pools[i].ModelName
		if model == "" {
			continue
		}
		if _, ok := seen[model]; ok {
			continue
		}
		seen[model] = struct{}{}
		models = append(models, model)
	}
	if len(models) == 0 {
		return
	}

	byModel := make(map[string]map[int64]Channel, len(models))
	for _, model := range models {
		channels, err := client.SearchAll(ctx, SearchParams{Model: model, TokenID: tokenID})
		if err != nil {
			continue
		}
		index := make(map[int64]Channel, len(channels))
		for _, ch := range channels {
			if ch.ChannelID > 0 {
				index[ch.ChannelID] = ch
			}
		}
		byModel[model] = index
	}

	for i := range pools {
		index := byModel[pools[i].ModelName]
		if len(index) == 0 {
			continue
		}
		for j := range pools[i].Channels {
			ch := &pools[i].Channels[j]
			if m, ok := index[ch.ChannelID]; ok {
				ch.Ratio = math.Round(effectiveRatio(m)*1e6) / 1e6
				ch.SuccessRateBp = m.RecentSuccessRate
				ch.TTFTMs = m.P50TTFTMs
				ch.CacheHitRateBps = m.CacheHitRate24h
				ch.CacheHitState = m.CacheHitState
				ch.SampleCount = m.SampleCount
			}
		}
		for j := range pools[i].AutoChannels {
			ch := &pools[i].AutoChannels[j]
			if m, ok := index[ch.ChannelID]; ok {
				ch.Ratio = math.Round(effectiveRatio(m)*1e6) / 1e6
				ch.SuccessRateBp = m.RecentSuccessRate
				ch.TTFTMs = m.P50TTFTMs
				ch.CacheHitRateBps = m.CacheHitRate24h
				ch.CacheHitState = m.CacheHitState
				ch.SampleCount = m.SampleCount
			}
		}
	}
}

// Preview 只计算不入库，用于 UI 试算。
func (s *Service) Preview(ctx context.Context, ruleID int64) (*Result, error) {
	return s.RunRule(ctx, ruleID, true)
}

// DraftRequest 是"用当前表单条件试搜"的入参（不需要规则已保存）。
type DraftRequest struct {
	AccountID int64
	TokenID   int64
	ModelName string
	Spec      Spec
}

// DraftPreviewItem 是试搜结果里的一行。
type DraftPreviewItem struct {
	ChannelID   int64    `json:"channel_id"`
	ListingID   int64    `json:"listing_id"`
	ChannelName string   `json:"channel_name"`
	ModelName   string   `json:"model_name"`
	Ratio       float64  `json:"ratio"`
	SuccessRate int      `json:"success_rate_bp"`
	TTFTMs      int      `json:"ttft_ms"`
	CacheBps    int      `json:"cache_hit_rate_bps"`
	CacheState  string   `json:"cache_hit_state"`
	SampleCount int      `json:"sample_count"`
	Labels      []string `json:"labels"`
	Score       float64  `json:"score"`
	// Candidate 表示按当前 top_n / score_enter 预计会入池。
	Candidate bool   `json:"candidate"`
	Rejected  string `json:"rejected,omitempty"`
}

// DraftPreview 是试搜结果汇总。
type DraftPreview struct {
	Model      string             `json:"model_name"`
	Total      int                `json:"total"`
	Eligible   int                `json:"eligible"`
	TopN       int                `json:"top_n"`
	Candidates int                `json:"candidates"`
	Items      []DraftPreviewItem `json:"items"`
	Rejected   map[string]int     `json:"rejected"`
	SnapshotAt time.Time          `json:"snapshot_at"`
}

// PreviewDraft 用当前条件拉一遍广场渠道并评分，返回"现在能入池多少条"。
//
// 纯只读：不发任何写请求，也不依赖规则是否已保存。
func (s *Service) PreviewDraft(ctx context.Context, req DraftRequest) (*DraftPreview, error) {
	client, err := s.ClientFor(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	channels, err := client.SearchAll(ctx, SearchParams{Model: req.ModelName, TokenID: req.TokenID})
	if err != nil {
		return nil, err
	}

	spec := req.Spec
	if spec.TopN <= 0 {
		spec.TopN = 3
	}
	// 人工黑名单与正式执行同口径：试算也要剔除，否则 UI 会显示「能入池」但实际不会。
	blocked, err := s.store.EnabledBlacklistChannelIDs(ctx, req.AccountID, req.ModelName)
	if err != nil {
		return nil, err
	}
	cands := make([]Candidate, 0, len(channels))
	for _, ch := range channels {
		c := Evaluate(ch, spec, nil)
		if _, ok := blocked[ch.ChannelID]; ok {
			c.Rejected = "blacklisted"
		}
		cands = append(cands, c)
	}

	// 并发维度：和正式执行一样，对通过硬阈值的候选补一次并发数据后复评
	if spec.MaxConcurrencyRatio > 0 {
		ids := make([]int64, 0, len(cands))
		for _, c := range cands {
			if c.Rejected == "" && c.Channel.ListingID > 0 {
				ids = append(ids, c.Channel.ListingID)
			}
		}
		if len(ids) > 0 {
			if items, err := client.QueryConcurrency(ctx, ids); err == nil {
				byChannel := make(map[int64]Concurrency, len(items))
				for _, it := range items {
					byChannel[it.ChannelID] = it
				}
				lookup := func(channelID int64) (int, int, bool) {
					it, ok := byChannel[channelID]
					if !ok {
						return 0, 0, false
					}
					return it.Active, it.Limit.Value, true
				}
				for i := range cands {
					cands[i] = Evaluate(cands[i].Channel, spec, lookup)
				}
			}
		}
	}

	ranked := Rank(cands)
	expected := Select(ranked, spec)
	inExpected := make(map[int64]struct{}, len(expected))
	for _, c := range expected {
		inExpected[c.Channel.ChannelID] = struct{}{}
	}

	preview := &DraftPreview{
		Model:      req.ModelName,
		Total:      len(ranked),
		TopN:       spec.TopN,
		Candidates: len(expected),
		Items:      make([]DraftPreviewItem, 0, len(ranked)),
		Rejected:   map[string]int{},
		SnapshotAt: client.LastSnapshotAt(),
	}
	for _, c := range ranked {
		if c.Rejected != "" {
			preview.Rejected[c.Rejected]++
			continue
		}
		preview.Eligible++
		ch := c.Channel
		preview.Items = append(preview.Items, DraftPreviewItem{
			ChannelID:   ch.ChannelID,
			ListingID:   ch.ListingID,
			ChannelName: ch.ChannelName,
			ModelName:   ch.ModelName,
			Ratio:       math.Round(c.Ratio*1e6) / 1e6,
			SuccessRate: ch.RecentSuccessRate,
			TTFTMs:      ch.P50TTFTMs,
			CacheBps:    ch.CacheHitRate24h,
			CacheState:  ch.CacheHitState,
			SampleCount: ch.SampleCount,
			Labels:      ch.SmartRoutingLabels,
			Score:       math.Round(c.Score*10000) / 10000,
		})
		_, ok := inExpected[ch.ChannelID]
		preview.Items[len(preview.Items)-1].Candidate = ok
	}
	return preview, nil
}
