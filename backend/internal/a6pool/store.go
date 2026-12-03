package a6pool

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lib/pq"
)

// Store 是 a6pool 的 PostgreSQL 持久层（直接使用 database/sql，不依赖 Ent）。
//
// 所有表都以 a6_ 前缀命名，与业务表隔离；migration 见
// backend/migrations/253_a6pool.sql。
type Store struct {
	db *sql.DB
}

// NewStore 包装一个已有的 *sql.DB（与 sub2api 共库）。
func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

// Account 是 a6api 账户（凭据加密存储）。
type Account struct {
	ID          int64
	Name        string
	BaseURL     string
	UserID      int64
	Enabled     bool
	LastCheckAt *time.Time
	LastCheckOK *bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Rule 是一条池规则（与 a6_pool_rule 对应）。
type Rule struct {
	ID        int64
	AccountID int64
	TokenID   int64
	ModelName string
	Enabled   bool

	IntervalMinutes int

	Spec

	MaxChangeRatio   float64
	DailyChangeLimit int
	MinPoolSize      int

	LastRunAt      *time.Time
	NextRunAt      *time.Time
	LastRunStatus  string
	LastRunMessage string
	// MemberCount 是本地记录的池内在用渠道数（列表展示用，不落规则表）。
	MemberCount int

	CreatedAt time.Time
	UpdatedAt time.Time
}

// Account 读取账户（含解密后的凭据由调用方通过 Decrypt 处理）。
func (s *Store) GetAccount(ctx context.Context, id int64) (*Account, []byte, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, base_url, access_token, user_id, enabled, last_check_at, last_check_ok, created_at, updated_at
		FROM a6_account WHERE id = $1`, id)
	var a Account
	var sealed []byte
	if err := row.Scan(&a.ID, &a.Name, &a.BaseURL, &sealed, &a.UserID, &a.Enabled,
		&a.LastCheckAt, &a.LastCheckOK, &a.CreatedAt, &a.UpdatedAt); err != nil {
		return nil, nil, err
	}
	return &a, sealed, nil
}

// ListAccounts 列出全部账户（不含凭据）。
func (s *Store) ListAccounts(ctx context.Context) ([]Account, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, base_url, user_id, enabled, last_check_at, last_check_ok, created_at, updated_at
		FROM a6_account ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Account
	for rows.Next() {
		var a Account
		if err := rows.Scan(&a.ID, &a.Name, &a.BaseURL, &a.UserID, &a.Enabled,
			&a.LastCheckAt, &a.LastCheckOK, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// UpsertAccount 新建或按 name 更新账户；sealed 为加密后的凭据（为空则保留原值）。
func (s *Store) UpsertAccount(ctx context.Context, name, baseURL string, userID int64, sealed []byte, enabled bool) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO a6_account (name, base_url, access_token, user_id, enabled)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (name) DO UPDATE SET
			base_url = EXCLUDED.base_url,
			access_token = CASE WHEN $3::bytea IS NULL OR length($3::bytea) = 0
				THEN a6_account.access_token ELSE EXCLUDED.access_token END,
			user_id = EXCLUDED.user_id,
			enabled = EXCLUDED.enabled,
			updated_at = NOW()
		RETURNING id`, name, baseURL, sealed, userID, enabled).Scan(&id)
	return id, err
}

// MarkAccountCheck 记录一次连通性检查结果。
func (s *Store) MarkAccountCheck(ctx context.Context, id int64, ok bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE a6_account SET last_check_at = NOW(), last_check_ok = $2 WHERE id = $1`, id, ok)
	return err
}

// UpsertToken 缓存一枚令牌。raw 为空时写 NULL，避免 jsonb 解析空串报错。
func (s *Store) UpsertToken(ctx context.Context, accountID int64, t Token, raw json.RawMessage) error {
	var rawValue any
	if len(bytes.TrimSpace(raw)) > 0 {
		rawValue = string(raw)
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO a6_token (id, account_id, name, status, unlimited_quota, remain_quota, expired_time, routing_preference, synced_at, raw)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,NOW(),$9)
		ON CONFLICT (id) DO UPDATE SET
			account_id = EXCLUDED.account_id,
			name = EXCLUDED.name,
			status = EXCLUDED.status,
			unlimited_quota = EXCLUDED.unlimited_quota,
			remain_quota = EXCLUDED.remain_quota,
			expired_time = EXCLUDED.expired_time,
			routing_preference = EXCLUDED.routing_preference,
			synced_at = NOW(),
			raw = EXCLUDED.raw`,
		t.ID, accountID, t.Name, t.Status, t.UnlimitedQuota, t.RemainQuota, t.ExpiredTime, t.RoutingPreference, rawValue)
	return err
}

// ListTokens 列出缓存的令牌。
func (s *Store) ListTokens(ctx context.Context, accountID int64) ([]Token, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, status, unlimited_quota, remain_quota, expired_time, routing_preference
		FROM a6_token WHERE account_id = $1 ORDER BY id DESC`, accountID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Token
	for rows.Next() {
		var t Token
		if err := rows.Scan(&t.ID, &t.Name, &t.Status, &t.UnlimitedQuota, &t.RemainQuota, &t.ExpiredTime, &t.RoutingPreference); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

const ruleColumns = `
	id, account_id, token_id, model_name, enabled, interval_minutes,
	max_ratio_cny, min_ratio_cny, max_ratio_usd, min_success_rate_bp, max_success_rate_bp,
	max_ttft_ms, min_ttft_ms, min_cache_hit_rate_bps, max_cache_hit_rate_bps,
	max_concurrency_ratio, min_sample_count,
	required_tags, excluded_tags, require_svg_test,
	w_ratio, w_success, w_latency, w_cache,
	top_n, score_enter, score_exit, max_ratio_drift_pct,
	max_change_ratio, daily_change_limit, min_pool_size,
	last_run_at, next_run_at, last_run_status, last_run_message,
	created_at, updated_at`

func scanRule(sc interface {
	Scan(dest ...any) error
}) (*Rule, error) {
	var r Rule
	var cacheBps, maxCacheBps sql.NullInt64
	var maxRatioCNY, minRatioCNY, maxRatioUSD sql.NullFloat64
	var maxChange, maxConc sql.NullFloat64
	var successBp, maxSuccessBp, ttft, minTTFT, topN, minPool sql.NullInt64
	var wRatio, wSuccess, wLatency, wCache, enter, exit sql.NullFloat64
	var drift, dailyLimit sql.NullInt64
	var minSamples sql.NullInt64
	var lastStatus, lastMessage sql.NullString
	var required, excluded pq.StringArray
	var requireSVG sql.NullBool
	if err := sc.Scan(
		&r.ID, &r.AccountID, &r.TokenID, &r.ModelName, &r.Enabled, &r.IntervalMinutes,
		&maxRatioCNY, &minRatioCNY, &maxRatioUSD, &successBp, &maxSuccessBp,
		&ttft, &minTTFT, &cacheBps, &maxCacheBps,
		&maxConc, &minSamples,
		&required, &excluded, &requireSVG,
		&wRatio, &wSuccess, &wLatency, &wCache,
		&topN, &enter, &exit, &drift,
		&maxChange, &dailyLimit, &minPool,
		&r.LastRunAt, &r.NextRunAt, &lastStatus, &lastMessage,
		&r.CreatedAt, &r.UpdatedAt,
	); err != nil {
		return nil, err
	}
	r.LastRunStatus = lastStatus.String
	r.LastRunMessage = lastMessage.String
	r.Spec = Spec{
		MaxRatioCNY:         maxRatioCNY.Float64,
		MinRatioCNY:         minRatioCNY.Float64,
		MaxRatioUSD:         maxRatioUSD.Float64,
		MinSuccessRateBp:    int(successBp.Int64),
		MaxSuccessRateBp:    int(maxSuccessBp.Int64),
		MaxTTFTMs:           int(ttft.Int64),
		MinTTFTMs:           int(minTTFT.Int64),
		MaxConcurrencyRatio: maxConc.Float64,
		MinSampleCount:      int(minSamples.Int64),
		RequiredTags:        []string(required),
		ExcludedTags:        []string(excluded),
		RequireSVGTest:      requireSVG.Bool,
		WRatio:              wRatio.Float64,
		WSuccess:            wSuccess.Float64,
		WLatency:            wLatency.Float64,
		WCache:              wCache.Float64,
		TopN:                int(topN.Int64),
		ScoreEnter:          enter.Float64,
		ScoreExit:           exit.Float64,
		MaxRatioDriftPct:    int(drift.Int64),
	}
	if cacheBps.Valid {
		v := int(cacheBps.Int64)
		r.MinCacheHitRateBps = &v
	}
	if maxCacheBps.Valid {
		v := int(maxCacheBps.Int64)
		r.MaxCacheHitRateBps = &v
	}
	r.MaxChangeRatio = maxChange.Float64
	r.DailyChangeLimit = int(dailyLimit.Int64)
	r.MinPoolSize = int(minPool.Int64)
	return &r, nil
}

// GetRule 读取一条规则。
func (s *Store) GetRule(ctx context.Context, id int64) (*Rule, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+ruleColumns+` FROM a6_pool_rule WHERE id = $1`, id)
	r, err := scanRule(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRuleNotFound
	}
	return r, err
}

// ListRules 列出规则（accountID=0 表示全部）。
func (s *Store) ListRules(ctx context.Context, accountID int64) ([]Rule, error) {
	q := `SELECT ` + ruleColumns + ` FROM a6_pool_rule`
	args := []any{}
	if accountID > 0 {
		q += ` WHERE account_id = $1`
		args = append(args, accountID)
	}
	q += ` ORDER BY id`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Rule
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// 补上每条规则的池内渠道数（本地 active 成员），避免前端再逐个查远端
	counts, err := s.memberCounts(ctx)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].MemberCount = counts[out[i].ID]
	}
	return out, nil
}

// memberCounts 返回 rule_id -> active 成员数。
func (s *Store) memberCounts(ctx context.Context) (map[int64]int, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT rule_id, COUNT(*) FROM a6_pool_member WHERE state = 'active' GROUP BY rule_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make(map[int64]int)
	for rows.Next() {
		var ruleID int64
		var n int
		if err := rows.Scan(&ruleID, &n); err != nil {
			return nil, err
		}
		out[ruleID] = n
	}
	return out, rows.Err()
}

// ListDueRules 返回到期待执行的规则。
func (s *Store) ListDueRules(ctx context.Context, limit int) ([]Rule, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+ruleColumns+`
		FROM a6_pool_rule
		WHERE enabled AND (next_run_at IS NULL OR next_run_at <= NOW())
		ORDER BY next_run_at NULLS FIRST
		LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Rule
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// InsertRule 新建规则，返回带 ID 的规则。
func (s *Store) InsertRule(ctx context.Context, r *Rule) (*Rule, error) {
	row := s.db.QueryRowContext(ctx, `
		INSERT INTO a6_pool_rule (
			account_id, token_id, model_name, enabled, interval_minutes,
			max_ratio_cny, min_ratio_cny, max_ratio_usd, min_success_rate_bp, max_success_rate_bp,
			max_ttft_ms, min_ttft_ms, min_cache_hit_rate_bps, max_cache_hit_rate_bps,
			max_concurrency_ratio, min_sample_count,
			required_tags, excluded_tags, require_svg_test,
			w_ratio, w_success, w_latency, w_cache,
			top_n, score_enter, score_exit, max_ratio_drift_pct,
			max_change_ratio, daily_change_limit, min_pool_size)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30)
		RETURNING id`,
		r.AccountID, r.TokenID, r.ModelName, r.Enabled, r.IntervalMinutes,
		nullableFloat(r.MaxRatioCNY), nullableFloat(r.MinRatioCNY), nullableFloat(r.MaxRatioUSD),
		r.MinSuccessRateBp, nullableInt(r.MaxSuccessRateBp), r.MaxTTFTMs, nullableInt(r.MinTTFTMs),
		r.MinCacheHitRateBps, r.MaxCacheHitRateBps, nullableFloat(r.MaxConcurrencyRatio), r.MinSampleCount,
		pq.StringArray(r.RequiredTags), pq.StringArray(r.ExcludedTags), r.RequireSVGTest,
		r.WRatio, r.WSuccess, r.WLatency, r.WCache,
		r.TopN, r.ScoreEnter, r.ScoreExit, r.MaxRatioDriftPct,
		r.MaxChangeRatio, r.DailyChangeLimit, r.MinPoolSize)
	var id int64
	if err := row.Scan(&id); err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return nil, ErrRuleExists
		}
		return nil, err
	}
	return s.GetRule(ctx, id)
}

// DeleteRule 删除规则（成员/快照/日志级联删除）。
func (s *Store) DeleteRule(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM a6_pool_rule WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrRuleNotFound
	}
	return nil
}

// SaveRule 更新规则的参数。
func (s *Store) SaveRule(ctx context.Context, r *Rule) error {
	// 先读出旧的目标（账户/令牌/模型），用于判断"换池"后要不要重置本地状态
	var oldAccount, oldToken int64
	var oldModel string
	if err := s.db.QueryRowContext(ctx, `SELECT account_id, token_id, model_name FROM a6_pool_rule WHERE id = $1`, r.ID).
		Scan(&oldAccount, &oldToken, &oldModel); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrRuleNotFound
		}
		return err
	}
	targetChanged := oldAccount != r.AccountID || oldToken != r.TokenID || strings.TrimSpace(oldModel) != r.ModelName

	_, err := s.db.ExecContext(ctx, `
		UPDATE a6_pool_rule SET
			account_id = $2, token_id = $3, model_name = $4,
			enabled = $5, interval_minutes = $6,
			max_ratio_cny = $7, min_ratio_cny = $8, max_ratio_usd = $9,
			min_success_rate_bp = $10, max_success_rate_bp = $11,
			max_ttft_ms = $12, min_ttft_ms = $13,
			min_cache_hit_rate_bps = $14, max_cache_hit_rate_bps = $15,
			max_concurrency_ratio = $16, min_sample_count = $17,
			required_tags = $18, excluded_tags = $19, require_svg_test = $20,
			w_ratio = $21, w_success = $22, w_latency = $23, w_cache = $24,
			top_n = $25, score_enter = $26, score_exit = $27, max_ratio_drift_pct = $28,
			max_change_ratio = $29, daily_change_limit = $30, min_pool_size = $31,
			updated_at = NOW()
		WHERE id = $1`,
		r.ID, r.AccountID, r.TokenID, r.ModelName,
		r.Enabled, r.IntervalMinutes,
		nullableFloat(r.MaxRatioCNY), nullableFloat(r.MinRatioCNY), nullableFloat(r.MaxRatioUSD),
		r.MinSuccessRateBp, nullableInt(r.MaxSuccessRateBp), r.MaxTTFTMs, nullableInt(r.MinTTFTMs),
		r.MinCacheHitRateBps, r.MaxCacheHitRateBps, nullableFloat(r.MaxConcurrencyRatio), r.MinSampleCount,
		pq.StringArray(r.RequiredTags), pq.StringArray(r.ExcludedTags), r.RequireSVGTest,
		r.WRatio, r.WSuccess, r.WLatency, r.WCache,
		r.TopN, r.ScoreEnter, r.ScoreExit, r.MaxRatioDriftPct,
		r.MaxChangeRatio, r.DailyChangeLimit, r.MinPoolSize)
	if err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return ErrRuleExists
		}
		return err
	}

	if targetChanged {
		// 换了令牌或模型 = 换了一个池：清掉本地成员快照，并立即重跑一次
		if _, err := s.db.ExecContext(ctx, `DELETE FROM a6_pool_member WHERE rule_id = $1`, r.ID); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `
			UPDATE a6_pool_rule
			SET next_run_at = NOW(), last_run_status = NULL, last_run_message = NULL
			WHERE id = $1`, r.ID); err != nil {
			return err
		}
	}
	return nil
}

func nullableInt(v int) any {
	if v == 0 {
		return nil
	}
	return v
}

func nullableFloat(v float64) any {
	if v == 0 {
		return nil
	}
	return v
}

// MarkRun 记录一次执行结果并安排下次执行时间。
func (s *Store) MarkRun(ctx context.Context, ruleID int64, status, message string, next time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE a6_pool_rule
		SET last_run_at = NOW(), last_run_status = $2, last_run_message = $3, next_run_at = $4
		WHERE id = $1`, ruleID, status, message, next)
	return err
}

// Members 读取本地池成员（默认只取 active）。
func (s *Store) Members(ctx context.Context, ruleID int64) ([]MemberSnapshot, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT channel_id, COALESCE(channel_name,''), COALESCE(priority,0),
		       joined_at, COALESCE(snap_ratio_cny,0), COALESCE(snap_score,0),
		       COALESCE(snap_success_rate_bp,0), COALESCE(snap_ttft_ms,0), COALESCE(snap_cache_hit_rate_bps,0),
		       COALESCE(pending_remove_rounds,0)
		FROM a6_pool_member
		WHERE rule_id = $1 AND state = 'active'
		ORDER BY channel_id`, ruleID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []MemberSnapshot
	for rows.Next() {
		var m MemberSnapshot
		if err := rows.Scan(&m.ChannelID, &m.ChannelName, &m.Priority, &m.JoinedAt,
			&m.SnapRatio, &m.SnapScore, &m.SnapSuccess, &m.SnapTTFT, &m.SnapCacheBps,
			&m.PendingRemove); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// UpsertMemberActive 把渠道标记为在池（新增或复活），并刷新快照。
func (s *Store) UpsertMemberActive(ctx context.Context, ruleID, subscriptionID int64, c Candidate, priority int) error {
	ch := c.Channel
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO a6_pool_member (
			rule_id, subscription_id, channel_id, listing_id, channel_name, state, priority,
			joined_at, removed_at, remove_reason,
			snap_ratio_cny, snap_ratio_usd, snap_success_rate_bp, snap_ttft_ms, snap_cache_hit_rate_bps, snap_score,
			last_seen_at, last_ratio_cny, last_score)
		VALUES ($1,$2,$3,$4,$5,'active',$6,NOW(),NULL,NULL,$7,$8,$9,$10,$11,$12,NOW(),$7,$12)
		ON CONFLICT (rule_id, channel_id) DO UPDATE SET
			subscription_id = EXCLUDED.subscription_id,
			listing_id = EXCLUDED.listing_id,
			channel_name = EXCLUDED.channel_name,
			state = 'active',
			priority = EXCLUDED.priority,
			removed_at = NULL,
			remove_reason = NULL,
			snap_ratio_cny = EXCLUDED.snap_ratio_cny,
			snap_ratio_usd = EXCLUDED.snap_ratio_usd,
			snap_success_rate_bp = EXCLUDED.snap_success_rate_bp,
			snap_ttft_ms = EXCLUDED.snap_ttft_ms,
			snap_cache_hit_rate_bps = EXCLUDED.snap_cache_hit_rate_bps,
			snap_score = EXCLUDED.snap_score,
			last_seen_at = NOW(),
			last_ratio_cny = EXCLUDED.last_ratio_cny,
			last_score = EXCLUDED.last_score`,
		ruleID, subscriptionID, ch.ChannelID, nullableInt64(ch.ListingID), ch.ChannelName, priority,
		nullableFloat(c.Ratio), nullableFloat(ch.RealtimeRatioUSD),
		ch.RecentSuccessRate, ch.P50TTFTMs, ch.CacheHitRate24h, c.Score)
	return err
}

// TouchMember 只刷新"最近观测"，不改状态（用于 keep）。
func (s *Store) TouchMember(ctx context.Context, ruleID, channelID int64, c Candidate, priority int) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE a6_pool_member
		SET priority = $3, last_seen_at = NOW(), last_ratio_cny = $4, last_score = $5
		WHERE rule_id = $1 AND channel_id = $2`, ruleID, channelID, priority, nullableFloat(c.Ratio), c.Score)
	return err
}

// SyncMembers 让本地成员表与远端池完全对齐：
// 不在 final 里的 active 记录标记为 removed；final 里的新/复活渠道写快照，
// 继续保留的只刷新"最近观测"（不覆盖入池快照，否则倍率漂移检测会失效）。
func (s *Store) SyncMembers(ctx context.Context, ruleID, subscriptionID int64, final []Candidate, priorities map[int64]int, confirmRemove []int64) error {
	active := make(map[int64]struct{}, len(final))
	rows, err := s.db.QueryContext(ctx, `SELECT channel_id FROM a6_pool_member WHERE rule_id = $1 AND state = 'active'`, ruleID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		active[id] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	ids := make([]int64, 0, len(final))
	for _, c := range final {
		ids = append(ids, c.Channel.ChannelID)
	}
	if len(ids) == 0 {
		if _, err := s.db.ExecContext(ctx, `
			UPDATE a6_pool_member SET state = 'removed', removed_at = NOW(), remove_reason = 'not_in_target'
			WHERE rule_id = $1 AND state = 'active'`, ruleID); err != nil {
			return err
		}
	} else if _, err := s.db.ExecContext(ctx, `
		UPDATE a6_pool_member SET state = 'removed', removed_at = NOW(), remove_reason = 'not_in_target'
		WHERE rule_id = $1 AND state = 'active' AND NOT (channel_id = ANY($2))`,
		ruleID, pq.Array(ids)); err != nil {
		return err
	}

	for _, c := range final {
		priority := priorities[c.Channel.ChannelID]
		if _, ok := active[c.Channel.ChannelID]; ok {
			if err := s.TouchMember(ctx, ruleID, c.Channel.ChannelID, c, priority); err != nil {
				return err
			}
			continue
		}
		if err := s.UpsertMemberActive(ctx, ruleID, subscriptionID, c, priority); err != nil {
			return err
		}
	}
	return s.BumpPendingRemove(ctx, ruleID, confirmRemove)
}

// AdoptMembers 把远端池里已有、本地却没有记录的渠道登记为 active。
//
// 迁移到新库或新规则接手已有池时本地成员表是空的。不登记的话
// pending_remove_rounds 无处累加，非紧急移除会永远停在 1/2 轮确认，
// 池子只能加不能减。joined_at 记为本轮，让新登记渠道先过防抖保护期。
func (s *Store) AdoptMembers(ctx context.Context, ruleID, subscriptionID int64, members []MemberSnapshot) error {
	if len(members) == 0 {
		return nil
	}
	for _, m := range members {
		if _, err := s.db.ExecContext(ctx, `
			INSERT INTO a6_pool_member
				(rule_id, subscription_id, channel_id, channel_name, state, priority, joined_at)
			VALUES ($1, $2, $3, NULLIF($4, ''), 'active', $5, NOW())
			ON CONFLICT (rule_id, channel_id) DO NOTHING`,
			ruleID, subscriptionID, m.ChannelID, m.ChannelName, m.Priority); err != nil {
			return err
		}
	}
	return nil
}

// BumpPendingRemove 推进防抖计数：本轮被判"应移出"的 +1，其余清零。
func (s *Store) BumpPendingRemove(ctx context.Context, ruleID int64, confirmRemove []int64) error {
	ids := confirmRemove
	if ids == nil {
		ids = []int64{}
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE a6_pool_member
		SET pending_remove_rounds = CASE WHEN channel_id = ANY($2) THEN pending_remove_rounds + 1 ELSE 0 END
		WHERE rule_id = $1 AND state = 'active'`, ruleID, pq.Array(ids))
	return err
}

// CountChangesSince 统计最近一段时间内的增删次数（日变更上限用）。
func (s *Store) CountChangesSince(ctx context.Context, ruleID int64, window time.Duration) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM a6_decision_log
		WHERE rule_id = $1 AND action IN ('add','remove')
		  AND created_at >= NOW() - make_interval(secs => $2)`,
		ruleID, window.Seconds()).Scan(&n)
	return n, err
}

// MarkMemberRemoved 把渠道标记为已移除。
func (s *Store) MarkMemberRemoved(ctx context.Context, ruleID, channelID int64, reason string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE a6_pool_member SET state = 'removed', removed_at = NOW(), remove_reason = $3
		WHERE rule_id = $1 AND channel_id = $2`, ruleID, channelID, reason)
	return err
}

func nullableInt64(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}

// SaveSnapshot 写入一份池配置快照，并只保留最近 keep 份。
func (s *Store) SaveSnapshot(ctx context.Context, ruleID, subscriptionID, version int64, body any, channels any, reason string, keep int) error {
	bodyJSON, err := json.Marshal(body)
	if err != nil {
		return err
	}
	chJSON, err := json.Marshal(channels)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO a6_pool_snapshot (rule_id, subscription_id, config_version, body, channels, reason)
		VALUES ($1,$2,$3,$4,$5,$6)`, ruleID, subscriptionID, version, bodyJSON, chJSON, reason); err != nil {
		return err
	}
	if keep <= 0 {
		keep = 10
	}
	_, err = s.db.ExecContext(ctx, `
		DELETE FROM a6_pool_snapshot
		WHERE rule_id = $1 AND id NOT IN (
			SELECT id FROM a6_pool_snapshot WHERE rule_id = $1 ORDER BY created_at DESC, id DESC LIMIT $2
		)`, ruleID, keep)
	return err
}

// Snapshot 是一条池配置快照。
type Snapshot struct {
	ID             int64
	SubscriptionID int64
	ConfigVersion  int64
	Body           json.RawMessage
	Channels       json.RawMessage
	Reason         string
	CreatedAt      time.Time
}

// Snapshots 列出最近快照。
func (s *Store) Snapshots(ctx context.Context, ruleID int64, limit int) ([]Snapshot, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, subscription_id, config_version, body, channels, COALESCE(reason,''), created_at
		FROM a6_pool_snapshot WHERE rule_id = $1
		ORDER BY created_at DESC, id DESC LIMIT $2`, ruleID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Snapshot
	for rows.Next() {
		var sn Snapshot
		if err := rows.Scan(&sn.ID, &sn.SubscriptionID, &sn.ConfigVersion, &sn.Body, &sn.Channels, &sn.Reason, &sn.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, sn)
	}
	return out, rows.Err()
}

// GetSnapshot 读取单份快照。
func (s *Store) GetSnapshot(ctx context.Context, ruleID, snapshotID int64) (*Snapshot, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, subscription_id, config_version, body, channels, COALESCE(reason,''), created_at
		FROM a6_pool_snapshot WHERE rule_id = $1 AND id = $2`, ruleID, snapshotID)
	var sn Snapshot
	if err := row.Scan(&sn.ID, &sn.SubscriptionID, &sn.ConfigVersion, &sn.Body, &sn.Channels, &sn.Reason, &sn.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrSnapshotNotFound
		}
		return nil, err
	}
	return &sn, nil
}

// Decision 是一条决策日志。
type Decision struct {
	RunID          string
	RuleID         int64
	AccountID      int64
	SubscriptionID int64
	ChannelID      int64
	Action         Action
	Reason         string
	Score          float64
	Metrics        any
	VersionBefore  int64
	VersionAfter   int64
	HTTPStatus     int
	ErrorCode      string
	RequestID      string
	DurationMS     int
}

// LogDecision 写入决策日志（不阻塞主流程：失败只返回错误，由调用方决定是否忽略）。
func (s *Store) LogDecision(ctx context.Context, d Decision) error {
	metricsJSON, err := json.Marshal(d.Metrics)
	if err != nil {
		metricsJSON = []byte("null")
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO a6_decision_log (
			run_id, rule_id, account_id, subscription_id, channel_id, action, reason, score, metrics,
			config_version_before, config_version_after, http_status, error_code, request_id, duration_ms)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		d.RunID, nullableInt64(d.RuleID), nullableInt64(d.AccountID), nullableInt64(d.SubscriptionID),
		nullableInt64(d.ChannelID), string(d.Action), d.Reason, nullableFloat(d.Score), metricsJSON,
		nullableInt64(d.VersionBefore), nullableInt64(d.VersionAfter), d.HTTPStatus,
		nullString(d.ErrorCode), nullString(d.RequestID), d.DurationMS)
	return err
}

// ListDecisions 分页查询决策日志。
func (s *Store) ListDecisions(ctx context.Context, ruleID int64, action string, limit, offset int) ([]map[string]any, int, error) {
	where := "WHERE 1=1"
	args := []any{}
	if ruleID > 0 {
		args = append(args, ruleID)
		where += fmt.Sprintf(" AND rule_id = $%d", len(args))
	}
	if action != "" {
		args = append(args, action)
		where += fmt.Sprintf(" AND action = $%d", len(args))
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM a6_decision_log `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if limit <= 0 {
		limit = 50
	}
	args = append(args, limit, offset)
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(`
		SELECT id, COALESCE(rule_id,0), COALESCE(channel_id,0), action, COALESCE(reason,''), score,
		       COALESCE(metrics, 'null'::jsonb),
		       COALESCE(config_version_before,0), COALESCE(config_version_after,0),
		       COALESCE(http_status,0), COALESCE(error_code,''), COALESCE(request_id,''), created_at
		FROM a6_decision_log %s ORDER BY created_at DESC, id DESC
		LIMIT $%d OFFSET $%d`, where, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	var out []map[string]any
	for rows.Next() {
		var id, rule, channel, vBefore, vAfter, httpStatus int64
		var act, reason, errCode, reqID string
		var createdAt time.Time
		var score sql.NullFloat64
		var metrics []byte
		if err := rows.Scan(&id, &rule, &channel, &act, &reason, &score, &metrics,
			&vBefore, &vAfter, &httpStatus, &errCode, &reqID, &createdAt); err != nil {
			return nil, 0, err
		}
		var m any
		_ = json.Unmarshal(metrics, &m)
		out = append(out, map[string]any{
			"id": id, "rule_id": rule, "channel_id": channel, "action": act, "reason": reason,
			"score": score.Float64, "metrics": m,
			"config_version_before": vBefore, "config_version_after": vAfter,
			"http_status": httpStatus, "error_code": errCode, "request_id": reqID,
			"created_at": createdAt.Format(time.RFC3339),
		})
	}
	return out, total, rows.Err()
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// ErrRuleNotFound 表示规则不存在。
var ErrRuleNotFound = errors.New("a6pool: rule not found")

// ErrRuleExists 表示同一 (账户, 令牌, 模型) 的规则已存在。
var ErrRuleExists = errors.New("a6pool: rule already exists")

// ErrSnapshotNotFound 表示快照不存在。
var ErrSnapshotNotFound = errors.New("a6pool: snapshot not found")
