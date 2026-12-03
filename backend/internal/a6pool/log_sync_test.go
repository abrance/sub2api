package a6pool

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestLogSyncCursorPreservesMaximumTimestamp(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	store := NewStore(db)
	checkpoint := time.Unix(1796256000, 0).UTC()
	mock.ExpectExec("INSERT INTO a6_upstream_log_sync").WithArgs(int64(1), int64(1796200000), 3, checkpoint).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := store.SaveLogSyncCursor(context.Background(), 1, 1796200000, 3, checkpoint); err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery("SELECT account_id,last_log_at").WithArgs(int64(1)).WillReturnRows(sqlmock.NewRows([]string{"account_id", "last_log_at", "last_sync_at", "status", "message", "since", "page", "max"}).AddRow(1, nil, nil, "partial", "", 1796200000, 3, checkpoint))
	state, err := store.GetLogSyncStatus(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if state.SyncPage != 3 || state.SyncSinceUnix != 1796200000 || state.SyncMaxLogAt == nil || !state.SyncMaxLogAt.Equal(checkpoint) {
		t.Fatalf("incorrect resume state: %+v", state)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestLogAttemptBatchRollbackAndDeduplication(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "duplicate contributes zero", true: "failed batch rolls back"}[fail], func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			row := upstreamAttemptRow{accountID: 1, logID: 2, createdAt: time.Now()}
			mock.ExpectBegin()
			mock.ExpectExec("INSERT INTO a6_upstream_log_attempt").WillReturnResult(sqlmock.NewResult(0, 1))
			failure := errors.New("insert failed")
			if fail {
				mock.ExpectExec("INSERT INTO a6_upstream_log_attempt").WillReturnError(failure)
				mock.ExpectRollback()
			} else {
				mock.ExpectExec("INSERT INTO a6_upstream_log_attempt").WillReturnResult(sqlmock.NewResult(0, 0))
				mock.ExpectCommit()
			}
			count, err := NewStore(db).UpsertUpstreamLogAttempts(context.Background(), []upstreamAttemptRow{row, row})
			if fail {
				if !errors.Is(err, failure) || count != 0 {
					t.Fatalf("rolled-back batch count=%d error=%v", count, err)
				}
			} else if err != nil || count != 1 {
				t.Fatalf("count=%d error=%v", count, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestBuildUpstreamAttemptRowsRetainsEveryChannel(t *testing.T) {
	log := UpstreamLog{ID: 9, CreatedAt: 1796256000, ModelName: "model-x", RequestID: "request-1", Other: json.RawMessage(`{"request_final_status":"success","smart_route_attempts":[{"channel_id":11,"status_code":502},{"channel_id":22,"status_code":200}]}`)}
	rows := buildUpstreamAttemptRows(1, log)
	if len(rows) != 2 {
		t.Fatalf("rows=%d, want 2", len(rows))
	}
	if rows[0].channelID != 11 || !rows[0].qualityError || rows[0].attemptSuccess || !rows[0].requestCount {
		t.Fatalf("failed attempt lost: %+v", rows[0])
	}
	if rows[1].channelID != 22 || !rows[1].attemptSuccess || !rows[1].requestCount {
		t.Fatalf("successful channel lost: %+v", rows[1])
	}
	if got := buildUpstreamAttemptRows(0, log); len(got) != 0 {
		t.Fatal("invalid account accepted")
	}
}
