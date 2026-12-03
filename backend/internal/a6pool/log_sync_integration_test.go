//go:build integration

package a6pool

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/migrations"
	_ "github.com/lib/pq"
)

func TestLogSyncPostgresResume(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dsn := os.Getenv("A6_TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("A6_TEST_DATABASE_URL must point to an isolated disposable database")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, name := range []string{"253_a6pool.sql", "259_a6_channel_error_stats.sql", "259_a6_channel_error_stats.sql"} {
		data, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.ExecContext(ctx, string(data)); err != nil {
			t.Fatal(err)
		}
	}
	cipher, err := NewCipher(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := cipher.Encrypt("test-token")
	if err != nil {
		t.Fatal(err)
	}
	failSecond := true
	firstTime := time.Now().Add(-time.Minute).Truncate(time.Second)
	var pages []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("p")
		pages = append(pages, page)
		if page == "2" && failSecond {
			_, _ = w.Write([]byte(`{"success":false,"code":"invalid_query","message":"page failed"}`))
			return
		}
		id := int64(1)
		created := firstTime
		if page == "2" {
			id = 2
			created = firstTime.Add(-time.Minute)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{"total": 101, "items": []UpstreamLog{{ID: id, CreatedAt: created.Unix(), ChannelID: 11, ModelName: "model-x", RequestID: fmt.Sprint(id)}}}})
	}))
	defer server.Close()
	store := NewStore(db)
	id, err := store.UpsertAccount(ctx, "sync-test", server.URL, 1, sealed, true)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, cipher, ClientOptions{HTTPClient: server.Client()})
	count, err := svc.SyncUpstreamLogs(ctx, id)
	if err == nil || count != 1 {
		t.Fatalf("first sync count=%d err=%v", count, err)
	}
	state, err := store.GetLogSyncStatus(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if state.SyncPage != 2 || state.SyncMaxLogAt == nil || !state.SyncMaxLogAt.Equal(firstTime) || state.LastSyncStatus != "error" {
		t.Fatalf("bad failure checkpoint: %+v", state)
	}
	failSecond = false
	count, err = svc.SyncUpstreamLogs(ctx, id)
	if err != nil || count != 1 {
		t.Fatalf("resume count=%d err=%v", count, err)
	}
	state, err = store.GetLogSyncStatus(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if state.SyncPage != 0 || state.LastLogAt == nil || !state.LastLogAt.Equal(firstTime) || state.LastSyncStatus != "ok" {
		t.Fatalf("bad completed checkpoint: %+v", state)
	}
	if strings.Join(pages, ",") != "1,2,2" {
		t.Fatalf("requested pages=%v", pages)
	}
	count, err = svc.SyncUpstreamLogs(ctx, id)
	if err != nil || count != 0 {
		t.Fatalf("repeat count=%d err=%v", count, err)
	}
	conn, acquired, err := store.TryLogSyncLock(ctx, id)
	if err != nil || !acquired {
		t.Fatalf("lock acquired=%v err=%v", acquired, err)
	}
	_, again, err := store.TryLogSyncLock(ctx, id)
	if err != nil || again {
		t.Fatalf("concurrent lock acquired=%v err=%v", again, err)
	}
	if err := store.ReleaseLogSyncLock(ctx, conn, id); err != nil {
		t.Fatal(err)
	}
	conn, acquired, err = store.TryLogSyncLock(ctx, id)
	if err != nil || !acquired {
		t.Fatalf("released lock unavailable: %v", err)
	}
	if err := store.ReleaseLogSyncLock(ctx, conn, id); err != nil {
		t.Fatal(err)
	}
}
