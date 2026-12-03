package a6pool

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

// Run 必须在评分前剔除黑名单候选；全部候选被剔除时应跳过而不是继续选路。
func TestRunSkipsWhenEveryCandidateIsBlacklisted(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/token/7":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{
				"id": 7, "status": 1, "unlimited_quota": true,
			}})
		case "/api/subscriptions":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{"total": 0, "items": []any{}}})
		case "/api/marketplace/channels/search":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{
				"total": 2, "page": 1, "items": []map[string]any{
					{"channel_id": 3737, "channel_name": "c-3737", "model_name": "model-x", "available": true},
					{"channel_id": 7517, "channel_name": "c-7517", "model_name": "model-x", "available": true},
				},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	mock.ExpectQuery("SELECT channel_id FROM a6_channel_model_blacklist").
		WithArgs(int64(1), "model-x").
		WillReturnRows(sqlmock.NewRows([]string{"channel_id"}).AddRow(3737).AddRow(7517))

	client := NewClient(Credentials{BaseURL: server.URL, AccessToken: "t", UserID: 1}, ClientOptions{HTTPClient: server.Client()})
	runner := NewRunner(NewStore(db), client, RunnerOptions{})
	rule := &Rule{ID: 9, AccountID: 1, TokenID: 7, ModelName: "model-x", Spec: Spec{TopN: 3}}

	res, err := runner.Run(context.Background(), rule)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Status != "skipped" || res.Message != "all candidates are blacklisted" {
		t.Fatalf("status=%q message=%q", res.Status, res.Message)
	}
	if res.Blacklisted != 2 || len(res.Add) != 0 || len(res.Remove) != 0 {
		t.Fatalf("blacklisted=%d add=%d remove=%d", res.Blacklisted, len(res.Add), len(res.Remove))
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
