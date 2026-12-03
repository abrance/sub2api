package admin

import (
	"encoding/json"
	"errors"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/a6pool"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestA6ReadAPIResponses(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, endpoint := range []string{"stats", "sync-status", "blacklist"} {
		for _, fail := range []bool{false, true} {
			t.Run(endpoint+map[bool]string{false: " success", true: " database failure"}[fail], func(t *testing.T) {
				db, mock, err := sqlmock.New()
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = db.Close() }()
				h := NewA6PoolHandler(a6pool.NewService(a6pool.NewStore(db), nil, a6pool.ClientOptions{}))
				var handler gin.HandlerFunc
				var query *sqlmock.ExpectedQuery
				switch endpoint {
				case "stats":
					handler = h.ChannelErrorStats
					query = mock.ExpectQuery("SELECT COUNT").WithArgs(float64(3600), int64(1), "model-x")
					if !fail {
						query.WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
						mock.ExpectQuery("WITH attempts AS").WithArgs(float64(3600), int64(1), "model-x", 20, 0).WillReturnRows(sqlmock.NewRows([]string{"empty"}))
					}
				case "sync-status":
					handler = h.LogSyncStatus
					query = mock.ExpectQuery("SELECT account_id,last_log_at")
					if !fail {
						query.WillReturnRows(sqlmock.NewRows([]string{"account_id", "last_log_at", "last_sync_at", "status", "message"}).AddRow(1, nil, nil, "ok", ""))
					}
				case "blacklist":
					handler = h.ListBlacklist
					query = mock.ExpectQuery("SELECT id,account_id,channel_id").WithArgs(int64(1), false)
					if !fail {
						query.WillReturnRows(sqlmock.NewRows([]string{"id", "account_id", "channel_id", "model_name", "channel_name", "reason", "notes", "enabled", "created_by", "created_at", "updated_at"}).AddRow(7, 1, 22, "model-x", "channel", "manual", "note", true, 9, time.Now(), time.Now()))
					}
				}
				if fail {
					query.WillReturnError(errors.New("database unavailable"))
				}
				r := gin.New()
				r.GET("/", handler)
				w := httptest.NewRecorder()
				r.ServeHTTP(w, httptest.NewRequest("GET", "/?account_id=1&window_hours=1&model=model-x", nil))
				want := 200
				if fail {
					want = 500
				}
				if w.Code != want {
					t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
				}
				var body struct {
					Code int             `json:"code"`
					Data json.RawMessage `json:"data"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if !fail {
					if body.Code != 0 {
						t.Fatalf("code=%d", body.Code)
					}
					switch endpoint {
					case "stats":
						var data struct {
							Items []any `json:"items"`
							Total int   `json:"total"`
							Page  int   `json:"page"`
						}
						if err := json.Unmarshal(body.Data, &data); err != nil {
							t.Fatal(err)
						}
						if data.Items == nil || data.Total != 0 || data.Page != 1 {
							t.Fatalf("invalid page: %s", body.Data)
						}
					case "sync-status":
						if !strings.Contains(string(body.Data), `"last_sync_status":"ok"`) {
							t.Fatalf("status missing: %s", body.Data)
						}
					case "blacklist":
						if !strings.Contains(string(body.Data), `"channel_id":22`) {
							t.Fatalf("record missing: %s", body.Data)
						}
					}
				}
				if err := mock.ExpectationsWereMet(); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestA6BlacklistCreateResponses(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "created", true: "database failure"}[fail], func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			q := mock.ExpectQuery("INSERT INTO a6_channel_model_blacklist").WithArgs(int64(1), int64(22), "model-x", "channel", "manual", "note", int64(0))
			if fail {
				q.WillReturnError(errors.New("database unavailable"))
			} else {
				q.WillReturnRows(sqlmock.NewRows([]string{"id", "account_id", "channel_id", "model_name", "channel_name", "reason", "notes", "enabled", "created_by", "created_at", "updated_at"}).AddRow(7, 1, 22, "model-x", "channel", "manual", "note", true, 0, time.Now(), time.Now()))
			}
			h := NewA6PoolHandler(a6pool.NewService(a6pool.NewStore(db), nil, a6pool.ClientOptions{}))
			r := gin.New()
			r.POST("/", h.AddBlacklist)
			req := httptest.NewRequest("POST", "/", strings.NewReader(`{"account_id":1,"channel_id":22,"model_name":" model-x ","channel_name":"channel","reason":"manual","notes":"note"}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			want := 200
			if fail {
				want = 500
			}
			if w.Code != want {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			if !fail && !strings.Contains(w.Body.String(), `"id":7`) {
				t.Fatalf("created record missing: %s", w.Body.String())
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestA6SyncAPISkipsConcurrentSync(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	mock.ExpectQuery("SELECT pg_try_advisory_lock").WithArgs(int64(1)).WillReturnRows(sqlmock.NewRows([]string{"locked"}).AddRow(false))
	h := NewA6PoolHandler(a6pool.NewService(a6pool.NewStore(db), nil, a6pool.ClientOptions{}))
	r := gin.New()
	r.POST("/", h.SyncUpstreamLogs)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("POST", "/?account_id=1", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"synced":0`) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestA6SyncAPIHandlesDatabaseFailure(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	mock.ExpectQuery("SELECT pg_try_advisory_lock").WithArgs(int64(1)).WillReturnError(errors.New("database unavailable"))
	h := NewA6PoolHandler(a6pool.NewService(a6pool.NewStore(db), nil, a6pool.ClientOptions{}))
	r := gin.New()
	r.POST("/", h.SyncUpstreamLogs)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("POST", "/?account_id=1", nil))
	if w.Code != 500 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestA6BlacklistUpdateResponses(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name     string
		affected int64
		dbError  error
		want     int
	}{
		{"updated", 1, nil, 200}, {"not found", 0, nil, 404}, {"database error", 0, errors.New("database unavailable"), 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			expect := mock.ExpectExec("UPDATE a6_channel_model_blacklist").WithArgs(int64(7), nil, "", "investigated")
			if tc.dbError != nil {
				expect.WillReturnError(tc.dbError)
			} else {
				expect.WillReturnResult(sqlmock.NewResult(0, tc.affected))
			}
			h := NewA6PoolHandler(a6pool.NewService(a6pool.NewStore(db), nil, a6pool.ClientOptions{}))
			r := gin.New()
			r.PUT("/:id", h.SetBlacklistEnabled)
			w := httptest.NewRecorder()
			req := httptest.NewRequest("PUT", "/7", strings.NewReader(`{"reason":"","notes":"investigated"}`))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestA6ErrorAPIRejectsInvalidInput(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewA6PoolHandler(nil)
	cases := []struct {
		name, method, path, body string
		handler                  gin.HandlerFunc
	}{
		{"negative account", "GET", "/?account_id=-1", "", h.ChannelErrorStats},
		{"bad window", "GET", "/?window_hours=2", "", h.ChannelErrorStats},
		{"invalid account", "GET", "/?account_id=abc", "", h.ChannelErrorStats},
		{"unknown sort", "GET", "/?sort=bogus", "", h.ChannelErrorStats},
		{"bad order", "GET", "/?order=up", "", h.ChannelErrorStats},
		{"negative min requests", "GET", "/?min_requests=-1", "", h.ChannelErrorStats},
		{"bad min requests", "GET", "/?min_requests=abc", "", h.ChannelErrorStats},
		{"bad blacklist filter", "GET", "/?blacklist=maybe", "", h.ChannelErrorStats},
		{"missing sync account", "POST", "/", "", h.SyncUpstreamLogs},
		{"missing enabled", "PUT", "/1", "{}", h.SetBlacklistEnabled},
		{"invalid enabled", "PUT", "/1", "{\"enabled\":\"false\"}", h.SetBlacklistEnabled},
		{"blank model", "POST", "/", "{\"account_id\":1,\"channel_id\":2,\"model_name\":\"   \"}", h.AddBlacklist},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := gin.New()
			r.Handle(tc.method, "/:id", tc.handler)
			r.Handle(tc.method, "/", tc.handler)
			w := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, req)
			if w.Code != 400 {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
		})
	}
}
