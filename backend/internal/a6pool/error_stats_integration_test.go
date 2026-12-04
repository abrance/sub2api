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

func TestChannelStatsPostgresDeduplication(t *testing.T) {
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
	for _, name := range []string{"253_a6pool.sql", "259_a6_channel_error_stats.sql", "260_a6_upstream_log_request_key.sql"} {
		data, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.ExecContext(ctx, string(data)); err != nil {
			t.Fatal(err)
		}
	}
	_, err = db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS accounts(id bigint PRIMARY KEY,credentials jsonb);
 CREATE TABLE IF NOT EXISTS usage_logs(account_id bigint,upstream_request_id text);
 CREATE TABLE IF NOT EXISTS ops_error_logs(created_at timestamptz,upstream_error_message text,upstream_errors jsonb);
 INSERT INTO accounts VALUES(1,'{"base_url":"https://a6.test/"}'),(2,'{"base_url":"https://other.test"}');
 INSERT INTO usage_logs VALUES(1,'ok'),(2,'limited');
 INSERT INTO ops_error_logs(created_at,upstream_errors) VALUES(NOW(),'[{"account_id":1,"upstream_request_id":"bad"},{"account_id":1,"upstream_request_id":"bad"}]'),(NOW(),'null');`)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(db)
	id, err := store.UpsertAccount(ctx, "stats-test", "https://a6.test", 1, []byte("sealed"), true)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	rows := []upstreamAttemptRow{
		{accountID: id, logID: 1, requestID: "ok", channelID: 11, channelName: "old", modelName: "model-x", requestCount: true, attemptSuccess: true, requestSuccess: true, createdAt: now},
		{accountID: id, logID: 2, requestID: "bad", channelID: 11, channelName: "new", modelName: "model-x", requestCount: true, requestFailed: true, qualityError: true, statusCode: 502, createdAt: now},
		{accountID: id, logID: 2, attemptIndex: 1, requestID: "bad", channelID: 11, channelName: "new", modelName: "model-x", requestCount: true, requestFailed: true, rateLimitError: true, statusCode: 429, createdAt: now},
		{accountID: id, logID: 3, requestID: "limited", channelID: 11, modelName: "model-x", requestCount: true, requestFailed: true, rateLimitError: true, statusCode: 429, createdAt: now},
	}
	if _, err = store.UpsertUpstreamLogAttempts(ctx, rows); err != nil {
		t.Fatal(err)
	}
	// A6 提交流之后商家断流：A6 侧记成功，只有 sub2api 自己的错误日志能看到。
	if _, err = db.ExecContext(ctx, `INSERT INTO ops_error_logs(created_at,upstream_error_message,upstream_errors) VALUES
		(NOW(),'Recovered upstream error 502: stream aborted. request_id: bad',
		 '[{"kind":"http_error","code":"smart_route_stream_commit_failure"}]'),
		(NOW(),'Recovered upstream error 502: stream aborted. request_id: unknown-req',
		 '[{"kind":"http_error","code":"smart_route_stream_commit_failure"}]')`); err != nil {
		t.Fatal(err)
	}
	stats, total, err := store.ChannelErrorStats(ctx, ChannelStatsFilter{AccountID: id, Window: time.Hour, Model: "model-x"}, 20, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(stats) != 1 {
		t.Fatalf("total=%d rows=%d", total, len(stats))
	}
	got := stats[0]
	if got.StreamAborts != 1 {
		t.Fatalf("stream aborts = %d, want 1 (unknown request id must not be attributed)", got.StreamAborts)
	}
	if got.Requests != 3 || got.Successes != 1 || got.FailedRequests != 2 || got.FailedAttempts != 3 || got.QualityErrors != 1 || got.RateLimitErrors != 2 || got.LinkedRequests != 2 || got.ClientSuccesses != 1 || got.ClientFailures != 1 || got.QualityErrorRate != 33.33 || got.ErrorRateWith429 != 66.67 || got.ErrorConcentration != 100 {
		t.Fatalf("incorrect aggregation: %+v", got)
	}
	for _, model := range []string{"missing-model", " model-x "} {
		items, total, err := store.ChannelErrorStats(ctx, ChannelStatsFilter{AccountID: id, Window: time.Hour, Model: model}, 1, 1)
		if err != nil || len(items) != 0 || (model == "missing-model" && total != 0) || (model != "missing-model" && total != 1) {
			t.Fatalf("filter/page model=%q total=%d items=%d err=%v", model, total, len(items), err)
		}
	}
	old := upstreamAttemptRow{accountID: id, logID: 99, requestID: "expired", channelID: 99, modelName: "model-x", requestCount: true, createdAt: now.Add(-25 * time.Hour)}
	if _, err := store.UpsertUpstreamLogAttempts(ctx, []upstreamAttemptRow{old}); err != nil {
		t.Fatal(err)
	}
	items, total, err := store.ChannelErrorStats(ctx, ChannelStatsFilter{AccountID: id, Window: 24 * time.Hour, Model: "model-x"}, 20, 0)
	if err != nil || total != 1 || len(items) != 1 {
		t.Fatalf("time boundary total=%d rows=%d err=%v", total, len(items), err)
	}
	items, total, err = store.ChannelErrorStats(ctx, ChannelStatsFilter{AccountID: id + 100, Window: time.Hour, Model: "model-x"}, 20, 0)
	if err != nil || total != 0 || len(items) != 0 {
		t.Fatalf("account filter total=%d rows=%d err=%v", total, len(items), err)
	}
	// Recovered requests retain their failed channel attempt but are client successes.
	if _, err := db.ExecContext(ctx, `INSERT INTO usage_logs VALUES(1,'bad')`); err != nil {
		t.Fatal(err)
	}
	stats, _, err = store.ChannelErrorStats(ctx, ChannelStatsFilter{AccountID: id, Window: time.Hour, Model: "model-x"}, 20, 0)
	if err != nil || stats[0].ClientSuccesses != 2 || stats[0].ClientFailures != 0 || stats[0].FailedAttempts != 3 {
		t.Fatalf("recovered outcome=%+v err=%v", stats, err)
	}
	if _, err := store.UpsertAccount(ctx, "ambiguous-account", "https://a6.test/", 2, []byte("sealed"), true); err != nil {
		t.Fatal(err)
	}
	stats, _, err = store.ChannelErrorStats(ctx, ChannelStatsFilter{AccountID: id, Window: time.Hour, Model: "model-x"}, 20, 0)
	if err != nil || stats[0].LinkedRequests != 0 {
		t.Fatalf("ambiguous attribution=%+v err=%v", stats, err)
	}

	// 第二行：请求数少、无错误，用来验证筛选与排序。
	if _, err := store.UpsertUpstreamLogAttempts(ctx, []upstreamAttemptRow{{
		accountID: id, logID: 4, requestID: "quiet", channelID: 22, channelName: "quiet", modelName: "model-x",
		requestCount: true, attemptSuccess: true, requestSuccess: true, createdAt: now,
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpsertBlacklist(ctx, BlacklistInput{AccountID: id, ChannelID: 11, ModelName: "model-x", Reason: "test"}); err != nil {
		t.Fatal(err)
	}

	all, total, err := store.ChannelErrorStats(ctx, ChannelStatsFilter{AccountID: id, Window: time.Hour, Model: "model-x", Sort: "requests", Desc: false}, 20, 0)
	if err != nil || total != 2 || len(all) != 2 {
		t.Fatalf("sorted total=%d rows=%d err=%v", total, len(all), err)
	}
	if all[0].ChannelID != 22 || all[1].ChannelID != 11 {
		t.Fatalf("requests asc order = %d,%d, want 22,11", all[0].ChannelID, all[1].ChannelID)
	}
	if !all[1].Blacklisted || all[0].Blacklisted {
		t.Fatalf("blacklisted flags wrong: %+v %+v", all[0].Blacklisted, all[1].Blacklisted)
	}

	busy, total, err := store.ChannelErrorStats(ctx, ChannelStatsFilter{AccountID: id, Window: time.Hour, Model: "model-x", MinRequests: 3}, 20, 0)
	if err != nil || total != 1 || len(busy) != 1 || busy[0].ChannelID != 11 {
		t.Fatalf("min_requests filter total=%d rows=%d err=%v", total, len(busy), err)
	}
	only, total, err := store.ChannelErrorStats(ctx, ChannelStatsFilter{AccountID: id, Window: time.Hour, Model: "model-x", Blacklist: "only"}, 20, 0)
	if err != nil || total != 1 || len(only) != 1 || only[0].ChannelID != 11 {
		t.Fatalf("blacklist=only total=%d rows=%d err=%v", total, len(only), err)
	}
	excluded, total, err := store.ChannelErrorStats(ctx, ChannelStatsFilter{AccountID: id, Window: time.Hour, Model: "model-x", Blacklist: "exclude"}, 20, 0)
	if err != nil || total != 1 || len(excluded) != 1 || excluded[0].ChannelID != 22 {
		t.Fatalf("blacklist=exclude total=%d rows=%d err=%v", total, len(excluded), err)
	}
	if only[0].StreamAbortRate <= 0 {
		t.Fatalf("stream abort rate = %v, want > 0", only[0].StreamAbortRate)
	}
}
