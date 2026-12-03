package a6pool

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

// 迁移到新库后本地成员表为空，Run 必须先把远端成员登记成 active，
// 否则 pending_remove_rounds 无行可加，非紧急移除永远停在 1/2 轮确认。
func TestAdoptRemoteMembersBootstrapsEmptyLocalTable(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	runner := NewRunner(NewStore(db), nil, RunnerOptions{})

	mock.ExpectExec("INSERT INTO a6_pool_member").
		WithArgs(int64(7), int64(555), int64(11), "c-11", 100).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec("INSERT INTO a6_pool_member").
		WithArgs(int64(7), int64(555), int64(12), "c-12", 0).
		WillReturnResult(sqlmock.NewResult(2, 1))
	mock.ExpectQuery("SELECT channel_id, COALESCE").WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"channel_id", "channel_name", "priority", "joined_at",
			"snap_ratio_cny", "snap_score", "snap_success_rate_bp", "snap_ttft_ms",
			"snap_cache_hit_rate_bps", "pending_remove_rounds"}).
			AddRow(11, "c-11", 100, time.Now(), 0, 0, 0, 0, 0, 0).
			AddRow(12, "c-12", 0, time.Now(), 0, 0, 0, 0, 0, 0))

	remote := []PoolChannel{
		{ChannelID: 11, ChannelName: "c-11", UserPriority: intPtr(100)},
		{ChannelID: 12, ChannelName: "c-12"},
	}
	got, err := runner.adoptRemoteMembers(context.Background(), 7, 555, nil, remote)
	if err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("adopted members = %d, want 2", len(got))
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// 已有本地成员时不重复登记；dry-run 也不写库。
func TestAdoptRemoteMembersSkipsWhenNotNeeded(t *testing.T) {
	for _, tc := range []struct {
		name   string
		dryRun bool
		local  []MemberSnapshot
	}{
		{name: "local members exist", local: []MemberSnapshot{{ChannelID: 11}}},
		{name: "dry run", dryRun: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			runner := NewRunner(NewStore(db), nil, RunnerOptions{DryRun: tc.dryRun})
			remote := []PoolChannel{{ChannelID: 11, ChannelName: "c-11"}}

			got, err := runner.adoptRemoteMembers(context.Background(), 7, 555, tc.local, remote)
			if err != nil {
				t.Fatalf("adopt: %v", err)
			}
			if len(got) != len(tc.local) {
				t.Fatalf("members = %d, want %d", len(got), len(tc.local))
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
