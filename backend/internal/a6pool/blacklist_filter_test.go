package a6pool

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

// 黑名单是人工硬排除：入池评分前必须剔除，否则只是记录、不改选路。
func TestFilterBlacklisted(t *testing.T) {
	channels := []Channel{
		{ChannelID: 11, ChannelName: "c-11"},
		{ChannelID: 22, ChannelName: "c-22"},
		{ChannelID: 33, ChannelName: "c-33"},
	}
	got, removed := filterBlacklisted(channels, map[int64]struct{}{22: {}, 99: {}})
	if removed != 1 || len(got) != 2 {
		t.Fatalf("removed=%d kept=%d, want 1/2", removed, len(got))
	}
	for _, ch := range got {
		if ch.ChannelID == 22 {
			t.Fatal("blacklisted channel leaked into candidates")
		}
	}
	if kept, n := filterBlacklisted(channels, nil); n != 0 || len(kept) != 3 {
		t.Fatalf("empty blacklist removed=%d kept=%d, want 0/3", n, len(kept))
	}
}

func TestEnabledBlacklistChannelIDsQuery(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	mock.ExpectQuery("SELECT channel_id FROM a6_channel_model_blacklist").
		WithArgs(int64(1), "model-x").
		WillReturnRows(sqlmock.NewRows([]string{"channel_id"}).AddRow(3737).AddRow(7517))

	got, err := NewStore(db).EnabledBlacklistChannelIDs(context.Background(), 1, "model-x")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("ids = %v, want 2 entries", got)
	}
	if _, ok := got[3737]; !ok {
		t.Fatalf("ids = %v, want 3737", got)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
