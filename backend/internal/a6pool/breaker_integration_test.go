//go:build integration

package a6pool

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/migrations"
)

func TestStreamAbortBreakerLifecycle(t *testing.T) {
	ctx := context.Background()
	dsn := os.Getenv("A6_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("A6_TEST_DATABASE_URL is not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"253_a6pool.sql", "254_a6pool_pending_remove.sql", "259_a6_channel_error_stats.sql", "260_a6_upstream_log_request_key.sql", "261_a6_channel_breaker.sql"} {
		data, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.ExecContext(ctx, string(data)); err != nil {
			t.Fatal(err)
		}
	}
	store := NewStore(db)
	// 用固定 id，避免序列被占用后影响同库其它测试（它们假设账户从 1 开始）。
	const accountID int64 = 990001
	if _, err := db.ExecContext(ctx, `INSERT INTO a6_account(id,name,base_url,access_token,user_id)
		VALUES($1,'breaker-test','https://a6.test','\x00',1) ON CONFLICT (id) DO NOTHING`, accountID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ops_error_logs(created_at timestamptz,upstream_error_message text,upstream_errors jsonb)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM a6_upstream_log_attempt WHERE account_id=$1`, accountID)
		_, _ = db.Exec(`DELETE FROM a6_channel_breaker WHERE account_id=$1`, accountID)
		_, _ = db.Exec(`DELETE FROM a6_account WHERE id=$1`, accountID)
		_, _ = db.Exec(`DELETE FROM ops_error_logs`)
		// 注意：关闭连接必须放在 Cleanup 里，defer 会先于 Cleanup 执行，导致清理静默失败。
		_ = db.Close()
	})

	now := time.Now()
	rows := []upstreamAttemptRow{
		{accountID: accountID, logID: 1, requestID: "abort-1", channelID: 3737, modelName: "model-x", requestCount: true, attemptSuccess: true, requestSuccess: true, createdAt: now},
		{accountID: accountID, logID: 2, requestID: "abort-2", channelID: 3737, modelName: "model-x", requestCount: true, attemptSuccess: true, requestSuccess: true, createdAt: now},
		{accountID: accountID, logID: 3, requestID: "fine-1", channelID: 7517, modelName: "model-x", requestCount: true, attemptSuccess: true, requestSuccess: true, createdAt: now},
	}
	if _, err := store.UpsertUpstreamLogAttempts(ctx, rows); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO ops_error_logs(created_at,upstream_error_message,upstream_errors) VALUES
		(NOW(),'Recovered upstream error 502: aborted. request_id: abort-1','[{"code":"smart_route_stream_commit_failure"}]'),
		(NOW(),'Recovered upstream error 502: aborted. request_id: abort-2','[{"code":"smart_route_stream_commit_failure"}]'),
		(NOW(),'Recovered upstream error 502: aborted. request_id: abort-2','[{"code":"smart_route_stream_commit_failure"}]')`); err != nil {
		t.Fatal(err)
	}

	if err := store.SyncStreamAbortBreakers(ctx, accountID, "model-x", 30*time.Minute, 2*time.Hour, 6*time.Hour); err != nil {
		t.Fatal(err)
	}
	active, err := store.ActiveBreakerChannelIDs(ctx, accountID, "model-x")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := active[3737]; !ok {
		t.Fatalf("channel 3737 must be breached, got %v", active)
	}
	if _, ok := active[7517]; ok {
		t.Fatalf("channel 7517 has no abort, must not be breached: %v", active)
	}

	var hits int
	var until time.Time
	if err := db.QueryRowContext(ctx, `SELECT hits, until FROM a6_channel_breaker WHERE account_id=$1 AND channel_id=3737`, accountID).Scan(&hits, &until); err != nil {
		t.Fatal(err)
	}
	if hits != 2 {
		t.Fatalf("hits = %d, want 2 distinct request ids", hits)
	}
	// 窗口内两次命中 → 6 小时档。
	if d := time.Until(until); d < 5*time.Hour {
		t.Fatalf("ttl = %v, want ~6h for repeated hits", d)
	}

	// 重复同步不能把 hits 累加：同一批失败被反复扫描。
	if err := store.SyncStreamAbortBreakers(ctx, accountID, "model-x", 30*time.Minute, 2*time.Hour, 6*time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT hits FROM a6_channel_breaker WHERE account_id=$1 AND channel_id=3737`, accountID).Scan(&hits); err != nil {
		t.Fatal(err)
	}
	if hits != 2 {
		t.Fatalf("hits after resync = %d, want 2", hits)
	}

	// 过期后不再生效。
	if _, err := db.ExecContext(ctx, `UPDATE a6_channel_breaker SET until = NOW() - interval '1 minute' WHERE account_id=$1`, accountID); err != nil {
		t.Fatal(err)
	}
	active, err = store.ActiveBreakerChannelIDs(ctx, accountID, "model-x")
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 0 {
		t.Fatalf("expired breaker still active: %v", active)
	}
}
