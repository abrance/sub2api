//go:build integration

package a6pool

import (
	"context"
	"database/sql"
	"os"
	"testing"

	"github.com/Wei-Shaw/sub2api/migrations"
)

// 新库/新规则接手已有池时，本地成员表是空的。远端成员必须先被登记成
// active，否则 pending_remove_rounds 无处累加，非紧急移除永远停在 1/2 轮确认。
func TestAdoptMembersFromRemotePool(t *testing.T) {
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
	if _, err = db.ExecContext(ctx, `
		INSERT INTO a6_account (id, name, base_url, access_token, user_id)
			VALUES (9001, 'adopt-test', 'https://a6.test', '\x00', 1)
			ON CONFLICT (id) DO NOTHING;
		DELETE FROM a6_pool_member WHERE rule_id = 9001;
		DELETE FROM a6_pool_rule WHERE id = 9001;
		INSERT INTO a6_pool_rule (id, account_id, token_id, model_name)
			VALUES (9001, 9001, 7, 'm-adopt');`); err != nil {
		t.Fatal(err)
	}

	store := NewStore(db)
	remote := []MemberSnapshot{
		{ChannelID: 11, ChannelName: "c-11", Priority: 100},
		{ChannelID: 12, ChannelName: "c-12"},
	}
	if err := store.AdoptMembers(ctx, 9001, 555, remote); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	local, err := store.Members(ctx, 9001)
	if err != nil {
		t.Fatal(err)
	}
	if len(local) != 2 {
		t.Fatalf("adopted members = %d, want 2", len(local))
	}
	if local[0].PendingRemove != 0 {
		t.Fatalf("pending rounds after adopt = %d, want 0", local[0].PendingRemove)
	}

	// 重复执守不重建行，也不重置已累计的确认轮数。
	if err := store.BumpPendingRemove(ctx, 9001, []int64{11}); err != nil {
		t.Fatal(err)
	}
	if err := store.AdoptMembers(ctx, 9001, 555, remote); err != nil {
		t.Fatalf("re-adopt: %v", err)
	}
	local, err = store.Members(ctx, 9001)
	if err != nil {
		t.Fatal(err)
	}
	if len(local) != 2 {
		t.Fatalf("members after re-adopt = %d, want 2", len(local))
	}
	if local[0].PendingRemove != 1 {
		t.Fatalf("pending rounds after bump = %d, want 1", local[0].PendingRemove)
	}

	// 达到 ConfirmRounds 后该渠道可以进入真正的移除队列（此处只验证计数可达）。
	for i := 0; i < ConfirmRounds; i++ {
		if err := store.BumpPendingRemove(ctx, 9001, []int64{11}); err != nil {
			t.Fatal(err)
		}
	}
	local, err = store.Members(ctx, 9001)
	if err != nil {
		t.Fatal(err)
	}
	if local[0].PendingRemove < ConfirmRounds {
		t.Fatalf("pending rounds = %d, want >= %d", local[0].PendingRemove, ConfirmRounds)
	}

	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM a6_pool_rule WHERE id = 9001; DELETE FROM a6_account WHERE id = 9001;`)
	})
}
