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

// A6 日志的 id 是结果集序号：窗口滑动后同一个请求会拿到不同的 id。
// 幂等键必须用 request_id，否则新日志会被当成重复行丢弃。
func TestUpstreamLogAttemptDedupesByRequestID(t *testing.T) {
	ctx := context.Background()
	dsn := os.Getenv("A6_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("A6_TEST_DATABASE_URL is not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, name := range []string{"253_a6pool.sql", "254_a6pool_pending_remove.sql", "259_a6_channel_error_stats.sql", "260_a6_upstream_log_request_key.sql"} {
		data, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.ExecContext(ctx, string(data)); err != nil {
			t.Fatal(err)
		}
	}
	store := NewStore(db)
	accountID, err := store.UpsertAccount(ctx, "req-key-test", "https://a6.test", 1, []byte("sealed"), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM a6_account WHERE id = $1`, accountID)
	})
	now := time.Now()
	first := upstreamAttemptRow{accountID: accountID, logID: 1, requestID: "req-a", channelID: 11, modelName: "model-x", requestCount: true, attemptSuccess: true, requestSuccess: true, createdAt: now}
	if n, err := store.UpsertUpstreamLogAttempts(ctx, []upstreamAttemptRow{first}); err != nil || n != 1 {
		t.Fatalf("first insert n=%d err=%v", n, err)
	}

	// 同一请求在下一轮同步里拿到的序号不同：必须仍然算重复，不能新增行。
	shifted := first
	shifted.logID = 7
	if n, err := store.UpsertUpstreamLogAttempts(ctx, []upstreamAttemptRow{shifted}); err != nil || n != 0 {
		t.Fatalf("shifted insert n=%d err=%v", n, err)
	}

	other := first
	other.requestID = "req-b"
	other.logID = 2
	if n, err := store.UpsertUpstreamLogAttempts(ctx, []upstreamAttemptRow{other}); err != nil || n != 1 {
		t.Fatalf("new request insert n=%d err=%v", n, err)
	}

	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM a6_upstream_log_attempt WHERE account_id = $1`, accountID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("rows = %d, want 2", count)
	}
}
