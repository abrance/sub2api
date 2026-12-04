package a6pool

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	upstreamLogPageSize = 100
	upstreamLogWindow   = 24 * time.Hour
	maxUpstreamLogPages = 100
)

// BlacklistRecord is a manually maintained account/channel/model record.
type BlacklistRecord struct {
	ID          int64     `json:"id"`
	AccountID   int64     `json:"account_id"`
	ChannelID   int64     `json:"channel_id"`
	ModelName   string    `json:"model_name"`
	ChannelName string    `json:"channel_name"`
	Reason      string    `json:"reason"`
	Notes       string    `json:"notes"`
	Enabled     bool      `json:"enabled"`
	CreatedBy   int64     `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type BlacklistInput struct {
	AccountID, ChannelID                  int64
	ModelName, ChannelName, Reason, Notes string
	CreatedBy                             int64
}

type ChannelErrorStat struct {
	AccountID       int64  `json:"account_id"`
	AccountName     string `json:"account_name"`
	ChannelID       int64  `json:"channel_id"`
	ChannelName     string `json:"channel_name"`
	ModelName       string `json:"model_name"`
	Requests        int64  `json:"requests"`
	Successes       int64  `json:"successes"`
	FailedRequests  int64  `json:"failed_requests"`
	FailedAttempts  int64  `json:"failed_attempts"`
	QualityErrors   int64  `json:"quality_errors"`
	RateLimitErrors int64  `json:"rate_limit_errors"`
	ServerErrors    int64  `json:"server_errors"`
	// StreamAborts 是 A6 提交流之后商家断流（smart_route_stream_commit_failure）的请求数。
	// A6 把这类请求记成成功，只有 sub2api 自己的错误日志能看到，所以单独一列。
	StreamAborts       int64   `json:"stream_aborts"`
	StreamAbortRate    float64 `json:"stream_abort_rate"`
	QualityErrorRate   float64 `json:"quality_error_rate"`
	ErrorRateWith429   float64 `json:"error_rate_with_429"`
	ErrorConcentration float64 `json:"error_concentration"`
	LinkedRequests     int64   `json:"linked_requests"`
	ClientSuccesses    int64   `json:"client_successes"`
	ClientFailures     int64   `json:"client_failures"`
	LastError          string  `json:"last_error"`
	LastErrorAt        string  `json:"last_error_at"`
	Blacklisted        bool    `json:"blacklisted"`
}

type UpstreamLogSyncStatus struct {
	AccountID       int64      `json:"account_id"`
	LastLogAt       *time.Time `json:"last_log_at"`
	LastSyncAt      *time.Time `json:"last_sync_at"`
	LastSyncStatus  string     `json:"last_sync_status"`
	LastSyncMessage string     `json:"last_sync_message"`
	SyncSinceUnix   int64      `json:"-"`
	SyncPage        int        `json:"-"`
	SyncMaxLogAt    *time.Time `json:"-"`
}

type upstreamAttemptRow struct {
	accountID, logID                                            int64
	requestID                                                   string
	attemptIndex                                                int
	channelID                                                   int64
	channelName, modelName                                      string
	subscriptionID, tokenID                                     int64
	logType                                                     int
	attemptSuccess, requestCount, requestSuccess, requestFailed bool
	qualityError, rateLimitError                                bool
	statusCode                                                  int
	errorCode                                                   string
	createdAt                                                   time.Time
}

// SyncUpstreamLogs imports recent A6 logs. A 1-hour overlap makes offset paging
// resilient to new rows arriving during a sync; the unique key deduplicates it.
func (s *Service) SyncUpstreamLogs(ctx context.Context, accountID int64) (int, error) {
	if accountID <= 0 {
		return 0, fmt.Errorf("account_id must be positive")
	}
	lockConn, acquired, err := s.store.TryLogSyncLock(ctx, accountID)
	if err != nil {
		return 0, err
	}
	if !acquired {
		return 0, nil
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if ctx.Err() != nil {
			_ = s.store.MarkLogSync(cleanupCtx, accountID, "error", "sync interrupted")
		}
		_ = s.store.ReleaseLogSyncLock(cleanupCtx, lockConn, accountID)
	}()
	client, err := s.ClientFor(ctx, accountID)
	if err != nil {
		_ = s.store.MarkLogSync(ctx, accountID, "error", err.Error())
		return 0, err
	}
	status, err := s.store.GetLogSyncStatus(ctx, accountID)
	if err != nil {
		return 0, err
	}
	if err := s.store.MarkLogSync(ctx, accountID, "running", ""); err != nil {
		return 0, err
	}
	lastLogAt := time.Time{}
	if status.LastLogAt != nil {
		lastLogAt = *status.LastLogAt
	}
	since := status.SyncSinceUnix
	page := status.SyncPage
	if since <= 0 || page <= 0 {
		since = time.Now().Add(-upstreamLogWindow).Unix()
		if !lastLogAt.IsZero() && lastLogAt.Add(-time.Hour).Unix() > since {
			since = lastLogAt.Add(-time.Hour).Unix()
		}
		page = 1
	}
	inserted := 0
	maxSeen := lastLogAt
	if status.SyncMaxLogAt != nil && status.SyncMaxLogAt.After(maxSeen) {
		maxSeen = *status.SyncMaxLogAt
	}
	for pagesThisRun := 0; pagesThisRun < maxUpstreamLogPages; pagesThisRun++ {
		items, total, err := client.ListUpstreamLogs(ctx, page, upstreamLogPageSize, since)
		if err != nil {
			_ = s.store.MarkLogSync(ctx, accountID, "error", err.Error())
			return inserted, err
		}
		rows := make([]upstreamAttemptRow, 0, len(items))
		for _, item := range items {
			if item.ID <= 0 || item.CreatedAt <= 0 || strings.TrimSpace(item.ModelName) == "" {
				continue
			}
			createdAt := time.Unix(item.CreatedAt, 0).UTC()
			if createdAt.After(maxSeen) {
				maxSeen = createdAt
			}
			rows = append(rows, buildUpstreamAttemptRows(accountID, item)...)
		}
		n, err := s.store.UpsertUpstreamLogAttempts(ctx, rows)
		if err != nil {
			_ = s.store.MarkLogSync(ctx, accountID, "error", err.Error())
			return inserted, err
		}
		inserted += n
		if len(items) == 0 || page*upstreamLogPageSize >= total {
			if err := s.store.CompleteLogSync(ctx, accountID, maxSeen); err != nil {
				return inserted, err
			}
			if err := s.store.MarkLogSync(ctx, accountID, "ok", ""); err != nil {
				return inserted, err
			}
			return inserted, nil
		}
		page++
		if err := s.store.SaveLogSyncCursor(ctx, accountID, since, page, maxSeen); err != nil {
			return inserted, err
		}
		if err := ctx.Err(); err != nil {
			return inserted, err
		}
	}
	if err := s.store.MarkLogSync(ctx, accountID, "partial", "sync page limit reached; will resume next run"); err != nil {
		return inserted, err
	}
	return inserted, nil
}

func buildUpstreamAttemptRows(accountID int64, item UpstreamLog) []upstreamAttemptRow {
	// 幂等键是 request_id（A6 的 id 只是查询结果集序号，会随窗口滑动变化），
	// 没有请求号的日志无法去重，直接跳过。
	if accountID <= 0 || item.ID <= 0 || item.CreatedAt <= 0 || strings.TrimSpace(item.ModelName) == "" || strings.TrimSpace(item.RequestID) == "" {
		return nil
	}
	createdAt := time.Unix(item.CreatedAt, 0).UTC()
	rows := make([]upstreamAttemptRow, 0)
	for _, attempt := range item.attemptRows() {
		if attempt.ChannelID <= 0 {
			continue
		}
		statusCode, quality := classifyQualityError(item, attempt)
		failed := !attempt.Success && !attempt.ClientCancelled
		rows = append(rows, upstreamAttemptRow{
			accountID: accountID, logID: item.ID, requestID: strings.TrimSpace(item.RequestID),
			attemptIndex: attempt.Index, channelID: attempt.ChannelID, channelName: safeLabel(attempt.ChannelName, 200),
			modelName: safeLabel(item.ModelName, 200), subscriptionID: item.SubscriptionID, tokenID: item.TokenID,
			logType: item.Type, attemptSuccess: attempt.Success, requestCount: true,
			requestSuccess: attempt.Success, requestFailed: failed, qualityError: quality,
			rateLimitError: statusCode == http.StatusTooManyRequests, statusCode: statusCode,
			errorCode: safeLabel(attempt.ErrorCode, 120), createdAt: createdAt,
		})
	}
	return rows
}

func safeLabel(value string, max int) string {
	value = strings.TrimSpace(value)
	if len(value) > max {
		return value[:max]
	}
	return value
}

func classifyQualityError(item UpstreamLog, attempt UpstreamLogAttempt) (int, bool) {
	facts := item.errorFacts()
	status := firstPositive(attempt.StatusCode, facts.UpstreamStatus, facts.StatusCode)
	if attempt.Success || attempt.ClientCancelled || facts.CancelOrigin == "client" || facts.FailureOwner == "client" || facts.FailureCategory == "client_canceled" {
		return status, false
	}
	code := strings.ToLower(strings.TrimSpace(attempt.ErrorCode))
	typ := strings.ToLower(strings.TrimSpace(attempt.ErrorType + " " + facts.ErrorType + " " + facts.FailureCategory))
	if strings.Contains(typ, "capability") || strings.Contains(code, "capability_not_supported") || strings.Contains(typ, "invalid_request") || strings.Contains(typ, "content_policy") {
		return status, false
	}
	if status == http.StatusTooManyRequests {
		return status, false
	}
	if status == http.StatusServiceUnavailable && strings.Contains(typ, "rate") {
		return status, false
	}
	if status >= 500 || status == http.StatusRequestTimeout || status == http.StatusGatewayTimeout {
		return status, true
	}
	if strings.Contains(typ, "timeout") || strings.Contains(typ, "transport") || strings.Contains(typ, "upstream") || strings.Contains(typ, "network") || strings.Contains(code, "do_request_failed") || strings.Contains(code, "connection") || strings.Contains(code, "tls") || strings.Contains(code, "eof") {
		return status, true
	}
	return status, false
}

func (st *Store) GetLogSyncStatus(ctx context.Context, accountID int64) (*UpstreamLogSyncStatus, error) {
	var out UpstreamLogSyncStatus
	var lastLogAt, lastSyncAt, maxLogAt sql.NullTime
	err := st.db.QueryRowContext(ctx, `SELECT account_id,last_log_at,last_sync_at,COALESCE(last_sync_status,''),COALESCE(last_sync_message,''),sync_since_unix,sync_page,sync_max_log_at FROM a6_upstream_log_sync WHERE account_id=$1`, accountID).
		Scan(&out.AccountID, &lastLogAt, &lastSyncAt, &out.LastSyncStatus, &out.LastSyncMessage, &out.SyncSinceUnix, &out.SyncPage, &maxLogAt)
	if errors.Is(err, sql.ErrNoRows) {
		return &UpstreamLogSyncStatus{AccountID: accountID}, nil
	}
	if err != nil {
		return nil, err
	}
	if lastLogAt.Valid {
		out.LastLogAt = &lastLogAt.Time
	}
	if lastSyncAt.Valid {
		out.LastSyncAt = &lastSyncAt.Time
	}
	if maxLogAt.Valid {
		out.SyncMaxLogAt = &maxLogAt.Time
	}
	return &out, nil
}

func (st *Store) TryLogSyncLock(ctx context.Context, accountID int64) (*sql.Conn, bool, error) {
	conn, err := st.db.Conn(ctx)
	if err != nil {
		return nil, false, err
	}
	var acquired bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(hashtextextended('a6-log-sync:' || $1::text, 0))`, accountID).Scan(&acquired); err != nil {
		_ = conn.Close()
		return nil, false, err
	}
	if !acquired {
		_ = conn.Close()
		return nil, false, nil
	}
	return conn, true, nil
}

func (st *Store) ReleaseLogSyncLock(ctx context.Context, conn *sql.Conn, accountID int64) error {
	if conn == nil {
		return nil
	}
	defer func() { _ = conn.Close() }()
	var released bool
	return conn.QueryRowContext(ctx, `SELECT pg_advisory_unlock(hashtextextended('a6-log-sync:' || $1::text, 0))`, accountID).Scan(&released)
}

func (st *Store) SaveLogSyncCursor(ctx context.Context, accountID, sinceUnix int64, page int, maxLogAt time.Time) error {
	var checkpoint any
	if !maxLogAt.IsZero() {
		checkpoint = maxLogAt
	}
	_, err := st.db.ExecContext(ctx, `INSERT INTO a6_upstream_log_sync(account_id,sync_since_unix,sync_page,sync_max_log_at,last_sync_status) VALUES($1,$2,$3,$4,'running')
ON CONFLICT(account_id) DO UPDATE SET sync_since_unix=EXCLUDED.sync_since_unix,sync_page=EXCLUDED.sync_page,sync_max_log_at=EXCLUDED.sync_max_log_at,last_sync_status='running'`, accountID, sinceUnix, page, checkpoint)
	return err
}

func (st *Store) CompleteLogSync(ctx context.Context, accountID int64, lastLogAt time.Time) error {
	var checkpoint any
	if !lastLogAt.IsZero() {
		checkpoint = lastLogAt
	}
	_, err := st.db.ExecContext(ctx, `INSERT INTO a6_upstream_log_sync(account_id,last_log_at,sync_since_unix,sync_page) VALUES($1,$2,0,0)
ON CONFLICT(account_id) DO UPDATE SET last_log_at=CASE WHEN $2::timestamptz IS NULL THEN a6_upstream_log_sync.last_log_at ELSE GREATEST(COALESCE(a6_upstream_log_sync.last_log_at,'epoch'::timestamptz),$2::timestamptz) END,sync_since_unix=0,sync_page=0,sync_max_log_at=NULL`, accountID, checkpoint)
	return err
}

func (st *Store) ListDueLogSyncAccountIDs(ctx context.Context, limit int, interval time.Duration) ([]int64, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT a.id FROM a6_account a LEFT JOIN a6_upstream_log_sync s ON s.account_id=a.id
WHERE a.enabled AND (s.last_sync_at IS NULL OR s.last_sync_at < NOW()-make_interval(secs=>$1))
ORDER BY COALESCE(s.last_sync_at,'epoch'::timestamptz),a.id LIMIT $2`, interval.Seconds(), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (st *Store) MarkLogSync(ctx context.Context, accountID int64, status, message string) error {
	if len(message) > 500 {
		message = message[:500]
	}
	_, err := st.db.ExecContext(ctx, `INSERT INTO a6_upstream_log_sync(account_id,last_sync_at,last_sync_status,last_sync_message) VALUES($1,NOW(),$2,$3)
ON CONFLICT(account_id) DO UPDATE SET last_sync_at=NOW(),last_sync_status=EXCLUDED.last_sync_status,last_sync_message=EXCLUDED.last_sync_message`, accountID, status, message)
	return err
}

func (st *Store) UpsertUpstreamLogAttempts(ctx context.Context, rows []upstreamAttemptRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	inserted := 0
	for _, row := range rows {
		res, err := tx.ExecContext(ctx, `INSERT INTO a6_upstream_log_attempt
(account_id,log_id,request_id,attempt_index,channel_id,channel_name,model_name,subscription_id,token_id,log_type,attempt_success,request_count,request_success,request_failed,quality_error,rate_limit_error,status_code,error_code,created_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)
ON CONFLICT(account_id,request_id,attempt_index) DO NOTHING`, row.accountID, row.logID, row.requestID, row.attemptIndex, row.channelID, row.channelName, row.modelName, row.subscriptionID, row.tokenID, row.logType, row.attemptSuccess, row.requestCount, row.requestSuccess, row.requestFailed, row.qualityError, row.rateLimitError, row.statusCode, row.errorCode, row.createdAt)
		if err != nil {
			return 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		inserted += int(n)
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return inserted, nil
}

func (st *Store) ListLogSyncStatuses(ctx context.Context) ([]UpstreamLogSyncStatus, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT account_id,last_log_at,last_sync_at,COALESCE(last_sync_status,''),COALESCE(last_sync_message,'') FROM a6_upstream_log_sync ORDER BY account_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]UpstreamLogSyncStatus, 0)
	for rows.Next() {
		var item UpstreamLogSyncStatus
		var last, synced sql.NullTime
		if err := rows.Scan(&item.AccountID, &last, &synced, &item.LastSyncStatus, &item.LastSyncMessage); err != nil {
			return nil, err
		}
		if last.Valid {
			item.LastLogAt = &last.Time
		}
		if synced.Valid {
			item.LastSyncAt = &synced.Time
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// SyncStreamAbortBreakers 用最近窗口内的流中断请求更新熔断状态。
//
// 计数口径是「窗口内不同 request_id 数」，每次同步取窗口计数快照（GREATEST 合并），
// 所以同一批失败被重复扫描不会把 hits 累加爆掉；窗口里还在重复命中就会持续续期。
func (st *Store) SyncStreamAbortBreakers(ctx context.Context, accountID int64, model string, window, minTTL, maxTTL time.Duration) error {
	if accountID <= 0 || strings.TrimSpace(model) == "" {
		return nil
	}
	_, err := st.db.ExecContext(ctx, `
		WITH aborts AS (
			SELECT e.channel_id, COUNT(DISTINCT e.request_id) hits
			FROM a6_upstream_log_attempt e
			WHERE e.account_id=$1 AND e.model_name=$2 AND e.request_id<>''
			  AND e.created_at >= NOW()-make_interval(secs=>$3)
			  AND EXISTS (
				SELECT 1 FROM ops_error_logs o
				WHERE o.created_at >= NOW()-make_interval(secs=>$3)-interval '1 hour'
				  AND o.upstream_errors::text LIKE '%smart_route_stream_commit_failure%'
				  AND substring(o.upstream_error_message from 'request_id: ([^ ]+)') = e.request_id
			  )
			GROUP BY e.channel_id
		)
		INSERT INTO a6_channel_breaker(account_id,channel_id,model_name,until,hits,last_reason)
		SELECT $1, channel_id, $2,
		       NOW() + make_interval(secs => CASE WHEN hits >= 2 THEN $5::double precision ELSE $4::double precision END),
		       hits, 'stream_abort'
		FROM aborts
		ON CONFLICT (account_id, channel_id, model_name) DO UPDATE
		SET until = GREATEST(a6_channel_breaker.until, EXCLUDED.until),
		    hits = GREATEST(a6_channel_breaker.hits, EXCLUDED.hits),
		    last_reason = EXCLUDED.last_reason,
		    updated_at = NOW()`,
		accountID, model, window.Seconds(), minTTL.Seconds(), maxTTL.Seconds())
	return err
}

// ActiveBreakerChannelIDs 返回当前仍在熔断期内的渠道。
func (st *Store) ActiveBreakerChannelIDs(ctx context.Context, accountID int64, model string) (map[int64]struct{}, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT channel_id FROM a6_channel_breaker WHERE account_id=$1 AND model_name=$2 AND until > NOW()`, accountID, model)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make(map[int64]struct{})
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = struct{}{}
	}
	return out, rows.Err()
}

// EnabledBlacklistChannelIDs 返回该账户+模型下启用的人工黑名单渠道。
// 入池时必须在评分前剔除，否则黑名单只是记录、不影响选路。
func (st *Store) EnabledBlacklistChannelIDs(ctx context.Context, accountID int64, model string) (map[int64]struct{}, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT channel_id FROM a6_channel_model_blacklist WHERE account_id=$1 AND enabled AND model_name=$2`, accountID, model)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make(map[int64]struct{})
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = struct{}{}
	}
	return out, rows.Err()
}

func (st *Store) ListBlacklist(ctx context.Context, accountID int64, includeDisabled bool) ([]BlacklistRecord, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT id,account_id,channel_id,model_name,channel_name,reason,notes,enabled,created_by,created_at,updated_at FROM a6_channel_model_blacklist WHERE ($1=0 OR account_id=$1) AND ($2 OR enabled) ORDER BY updated_at DESC,id DESC`, accountID, includeDisabled)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]BlacklistRecord, 0)
	for rows.Next() {
		var x BlacklistRecord
		if err := rows.Scan(&x.ID, &x.AccountID, &x.ChannelID, &x.ModelName, &x.ChannelName, &x.Reason, &x.Notes, &x.Enabled, &x.CreatedBy, &x.CreatedAt, &x.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (st *Store) UpsertBlacklist(ctx context.Context, in BlacklistInput) (*BlacklistRecord, error) {
	var x BlacklistRecord
	err := st.db.QueryRowContext(ctx, `INSERT INTO a6_channel_model_blacklist(account_id,channel_id,model_name,channel_name,reason,notes,enabled,created_by) VALUES($1,$2,$3,$4,$5,$6,true,$7)
ON CONFLICT(account_id,channel_id,model_name) DO UPDATE SET channel_name=EXCLUDED.channel_name,reason=EXCLUDED.reason,notes=EXCLUDED.notes,enabled=true,created_by=EXCLUDED.created_by,updated_at=NOW()
RETURNING id,account_id,channel_id,model_name,channel_name,reason,notes,enabled,created_by,created_at,updated_at`, in.AccountID, in.ChannelID, in.ModelName, in.ChannelName, in.Reason, in.Notes, in.CreatedBy).Scan(&x.ID, &x.AccountID, &x.ChannelID, &x.ModelName, &x.ChannelName, &x.Reason, &x.Notes, &x.Enabled, &x.CreatedBy, &x.CreatedAt, &x.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &x, nil
}

func (st *Store) SetBlacklistEnabled(ctx context.Context, id int64, enabled bool) error {
	return st.UpdateBlacklist(ctx, id, &enabled, nil, nil)
}

func (st *Store) UpdateBlacklist(ctx context.Context, id int64, enabled *bool, reason, notes *string) error {
	res, err := st.db.ExecContext(ctx, `UPDATE a6_channel_model_blacklist SET enabled=COALESCE($2,enabled),reason=COALESCE($3,reason),notes=COALESCE($4,notes),updated_at=NOW() WHERE id=$1`, id, enabled, reason, notes)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrBlacklistNotFound
	}
	return nil
}

const channelErrorStatsSQL = `WITH attempts AS (
 SELECT e.account_id,a.name account_name,e.channel_id,e.channel_name,e.model_name,e.request_id,e.request_count,e.request_success,e.request_failed,e.attempt_success,e.quality_error,e.rate_limit_error,e.status_code,e.created_at,e.error_code
 FROM a6_upstream_log_attempt e JOIN a6_account a ON a.id=e.account_id
 WHERE e.created_at>=NOW()-make_interval(secs=>$1) AND ($2=0 OR e.account_id=$2) AND ($3='' OR e.model_name=$3)
), agg AS (
 SELECT account_id,account_name,channel_id,MAX(channel_name) channel_name,model_name,
 COUNT(DISTINCT request_id) FILTER(WHERE request_count AND request_id<>'') requests,
 COUNT(DISTINCT request_id) FILTER(WHERE request_success AND request_id<>'') successes,
 COUNT(DISTINCT request_id) FILTER(WHERE request_failed AND request_id<>'') failed_requests,
 COUNT(DISTINCT request_id) FILTER(WHERE quality_error AND request_id<>'') quality_errors,
 COUNT(*) FILTER(WHERE NOT attempt_success) failed_attempts,
 COUNT(DISTINCT request_id) FILTER(WHERE (quality_error OR rate_limit_error) AND request_id<>'') errors_with_429,
 COUNT(DISTINCT request_id) FILTER(WHERE request_failed AND rate_limit_error AND request_id<>'') rate_limit_errors,
 COUNT(DISTINCT request_id) FILTER(WHERE request_failed AND status_code>=500 AND request_id<>'') server_errors,
 MAX(created_at) FILTER(WHERE quality_error) last_error_at,
 (ARRAY_AGG(error_code ORDER BY created_at DESC) FILTER(WHERE quality_error))[1] last_error_code
 FROM attempts GROUP BY account_id,account_name,channel_id,model_name
), stream_aborts AS (
 SELECT e.account_id,e.channel_id,e.model_name,
        substring(o.upstream_error_message from 'request_id: ([^ ]+)') rid
 FROM ops_error_logs o
 JOIN attempts e ON e.request_id = substring(o.upstream_error_message from 'request_id: ([^ ]+)')
 WHERE o.created_at>=NOW()-make_interval(secs=>$1)-interval '1 hour'
   AND o.upstream_errors::text LIKE '%smart_route_stream_commit_failure%'
), aborted AS (
 SELECT account_id,channel_id,model_name,COUNT(DISTINCT rid) stream_aborts
 FROM stream_aborts WHERE COALESCE(rid,'')<>'' GROUP BY 1,2,3
), request_links AS (
 SELECT DISTINCT e.account_id,e.channel_id,e.model_name,e.request_id,true client_success FROM attempts e JOIN usage_logs u ON u.upstream_request_id=e.request_id
 JOIN accounts sa ON sa.id=u.account_id
 JOIN a6_account aa ON aa.id=e.account_id AND RTRIM(sa.credentials->>'base_url','/')=RTRIM(aa.base_url,'/')
 AND NOT EXISTS (SELECT 1 FROM a6_account other WHERE other.id<>aa.id AND RTRIM(other.base_url,'/')=RTRIM(aa.base_url,'/'))
 WHERE e.request_id<>'' AND e.created_at>=NOW()-make_interval(secs=>$1) AND ($2=0 OR e.account_id=$2) AND ($3='' OR e.model_name=$3)
 UNION
 SELECT DISTINCT e.account_id,e.channel_id,e.model_name,e.request_id,false client_success FROM attempts e
 JOIN ops_error_logs o ON o.created_at>=NOW()-make_interval(secs=>$1)-interval '1 hour' AND EXISTS (
   SELECT 1 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(o.upstream_errors)='array' THEN o.upstream_errors ELSE '[]'::jsonb END) ue
   WHERE ue->>'upstream_request_id'=e.request_id
   AND EXISTS (SELECT 1 FROM accounts sa JOIN a6_account aa ON aa.id=e.account_id
     WHERE sa.id=CASE WHEN ue->>'account_id' ~ '^[0-9]{1,18}$' THEN (ue->>'account_id')::bigint END
     AND RTRIM(sa.credentials->>'base_url','/')=RTRIM(aa.base_url,'/')
     AND NOT EXISTS (SELECT 1 FROM a6_account other WHERE other.id<>aa.id AND RTRIM(other.base_url,'/')=RTRIM(aa.base_url,'/')))
 )
 WHERE e.request_id<>'' AND e.created_at>=NOW()-make_interval(secs=>$1) AND ($2=0 OR e.account_id=$2) AND ($3='' OR e.model_name=$3)
), request_outcomes AS (
 SELECT account_id,channel_id,model_name,request_id,BOOL_OR(client_success) client_success
 FROM request_links GROUP BY 1,2,3,4
), linked AS (
 SELECT account_id,channel_id,model_name,COUNT(*) linked,
 COUNT(*) FILTER(WHERE client_success) client_successes,
 COUNT(*) FILTER(WHERE NOT client_success) client_failures
 FROM request_outcomes GROUP BY 1,2,3
), totals AS (
 SELECT account_id,model_name,SUM(quality_errors) total_quality_errors FROM agg GROUP BY 1,2
)
SELECT g.account_id,g.account_name,g.channel_id,g.channel_name,g.model_name,g.requests,g.successes,g.failed_requests,g.quality_errors,g.failed_attempts,g.rate_limit_errors,g.server_errors,
 CASE WHEN g.requests=0 THEN 0 ELSE ROUND(100.0*g.quality_errors/g.requests,2) END AS quality_error_rate,
 CASE WHEN g.requests=0 THEN 0 ELSE ROUND(100.0*g.errors_with_429/g.requests,2) END AS error_rate_with_429,
 CASE WHEN t.total_quality_errors=0 THEN 0 ELSE ROUND(100.0*g.quality_errors/t.total_quality_errors,2) END AS error_concentration,
 COALESCE(l.linked,0) AS linked_requests,COALESCE(l.client_successes,0) AS client_successes,COALESCE(l.client_failures,0) AS client_failures,
 COALESCE(g.last_error_code,'') AS last_error,COALESCE(g.last_error_at::text,'') AS last_error_at,
 COALESCE(ab.stream_aborts,0) AS stream_aborts,
 CASE WHEN g.requests=0 THEN 0 ELSE ROUND(100.0*COALESCE(ab.stream_aborts,0)/g.requests,2) END AS stream_abort_rate,
 EXISTS(SELECT 1 FROM a6_channel_model_blacklist b WHERE b.account_id=g.account_id AND b.channel_id=g.channel_id AND b.model_name=g.model_name AND b.enabled) AS blacklisted
FROM agg g JOIN totals t USING(account_id,model_name) LEFT JOIN linked l USING(account_id,channel_id,model_name)
LEFT JOIN aborted ab USING(account_id,channel_id,model_name)`

// ChannelStatsFilter 是「上游错误统计」的筛选/排序条件。
type ChannelStatsFilter struct {
	AccountID   int64
	Window      time.Duration
	Model       string
	MinRequests int    // 过滤请求数过少的行（噪声）
	Blacklist   string // all / only / exclude
	Sort        string // 见 channelStatsSortColumns，空=quality_errors
	Desc        bool
}

// channelStatsSortColumns 是排序白名单：列名由前端传入，必须映射到固定列，不能拼 SQL。
var channelStatsSortColumns = map[string]string{
	"requests":            "requests",
	"quality_errors":      "quality_errors",
	"quality_error_rate":  "quality_error_rate",
	"error_rate_with_429": "error_rate_with_429",
	"stream_aborts":       "stream_aborts",
	"stream_abort_rate":   "stream_abort_rate",
}

// IsValidChannelStatsSort 校验排序字段是否在白名单内。
func IsValidChannelStatsSort(sort string) bool {
	_, ok := channelStatsSortColumns[sort]
	return ok
}

func (st *Store) ChannelErrorStats(ctx context.Context, f ChannelStatsFilter, limit, offset int) ([]ChannelErrorStat, int, error) {
	window := f.Window
	if window <= 0 || window > 24*time.Hour {
		window = 24 * time.Hour
	}
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	args := []any{window.Seconds(), f.AccountID, strings.TrimSpace(f.Model)}
	where := make([]string, 0, 3)
	if f.MinRequests > 0 {
		args = append(args, f.MinRequests)
		where = append(where, fmt.Sprintf("q.requests >= $%d", len(args)))
	}
	switch f.Blacklist {
	case "only":
		where = append(where, "q.blacklisted")
	case "exclude":
		where = append(where, "NOT q.blacklisted")
	}
	whereSQL := ""
	if len(where) > 0 {
		whereSQL = " WHERE " + strings.Join(where, " AND ")
	}
	var total int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (`+channelErrorStatsSQL+`) q`+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	sortCol := channelStatsSortColumns[f.Sort]
	if sortCol == "" {
		sortCol = "quality_errors"
	}
	dir := "DESC"
	if !f.Desc {
		dir = "ASC"
	}
	query := `SELECT * FROM (` + channelErrorStatsSQL + `) q` + whereSQL +
		` ORDER BY q.` + sortCol + ` ` + dir + `, q.requests DESC, q.model_name, q.channel_id, q.account_id` +
		fmt.Sprintf(` LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
	rows, err := st.db.QueryContext(ctx, query, append(append([]any{}, args...), limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]ChannelErrorStat, 0)
	for rows.Next() {
		var x ChannelErrorStat
		if err := rows.Scan(&x.AccountID, &x.AccountName, &x.ChannelID, &x.ChannelName, &x.ModelName, &x.Requests, &x.Successes, &x.FailedRequests, &x.QualityErrors, &x.FailedAttempts, &x.RateLimitErrors, &x.ServerErrors, &x.QualityErrorRate, &x.ErrorRateWith429, &x.ErrorConcentration, &x.LinkedRequests, &x.ClientSuccesses, &x.ClientFailures, &x.LastError, &x.LastErrorAt, &x.StreamAborts, &x.StreamAbortRate, &x.Blacklisted); err != nil {
			return nil, 0, err
		}
		out = append(out, x)
	}
	return out, total, rows.Err()
}

var ErrBlacklistNotFound = errors.New("a6pool: blacklist record not found")

func (s *Service) ListBlacklist(ctx context.Context, accountID int64, includeDisabled bool) ([]BlacklistRecord, error) {
	return s.store.ListBlacklist(ctx, accountID, includeDisabled)
}
func (s *Service) AddBlacklist(ctx context.Context, in BlacklistInput) (*BlacklistRecord, error) {
	in.ModelName = strings.TrimSpace(in.ModelName)
	in.ChannelName = safeLabel(in.ChannelName, 200)
	in.Reason = safeLabel(in.Reason, 500)
	in.Notes = safeLabel(in.Notes, 2000)
	if in.AccountID <= 0 || in.ChannelID <= 0 || in.ModelName == "" {
		return nil, fmt.Errorf("account_id, channel_id and model_name are required")
	}
	return s.store.UpsertBlacklist(ctx, in)
}
func (s *Service) SetBlacklistEnabled(ctx context.Context, id int64, enabled bool) error {
	return s.store.SetBlacklistEnabled(ctx, id, enabled)
}
func (s *Service) ChannelErrorStats(ctx context.Context, f ChannelStatsFilter, limit, offset int) ([]ChannelErrorStat, int, error) {
	return s.store.ChannelErrorStats(ctx, f, limit, offset)
}
func (s *Service) LogSyncStatuses(ctx context.Context) ([]UpstreamLogSyncStatus, error) {
	return s.store.ListLogSyncStatuses(ctx)
}

func (s *Service) SyncDueUpstreamLogs(ctx context.Context, limit int) (int, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	accountIDs, err := s.store.ListDueLogSyncAccountIDs(ctx, limit, 5*time.Minute)
	if err != nil {
		return 0, err
	}
	done := 0
	for _, accountID := range accountIDs {
		if _, err := s.SyncUpstreamLogs(ctx, accountID); err != nil {
			continue
		}
		done++
	}
	return done, nil
}
