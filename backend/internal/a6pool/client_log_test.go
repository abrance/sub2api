package a6pool

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
)

func TestListUpstreamLogsRequestAndDecode(t *testing.T) {
	var gotQuery url.Values
	var gotAuth, gotUser string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		gotAuth = r.Header.Get("Authorization")
		gotUser = r.Header.Get("New-Api-User")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":{"page":2,"total":1,"items":[{"id":17,"created_at":1796256000,"type":1,"route_type":"smart","smart_route_subscription_id":123,"channel":456,"channel_name":"channel-456","model_name":"model-x","token_id":789,"request_id":"req-abc","other":"{\"request_final_status\":\"success\"}"}]}}`))
	}))
	defer server.Close()

	client := NewClient(Credentials{BaseURL: server.URL, AccessToken: "system-token", UserID: 42}, ClientOptions{HTTPClient: server.Client()})
	items, total, err := client.ListUpstreamLogs(context.Background(), 2, 50, 1796250000)
	if err != nil {
		t.Fatalf("ListUpstreamLogs() error = %v", err)
	}
	if gotAuth != "system-token" || gotUser != "42" {
		t.Fatalf("auth headers = (%q, %q), want system-token and 42", gotAuth, gotUser)
	}
	if gotQuery.Get("p") != "2" || gotQuery.Get("page_size") != "50" || gotQuery.Get("start_timestamp") != "1796250000" {
		t.Fatalf("query = %v, want p=2, page_size=50, start_timestamp=1796250000", gotQuery)
	}
	if total != 1 || len(items) != 1 {
		t.Fatalf("got total=%d, items=%d; want 1 each", total, len(items))
	}
	got := items[0]
	if got.ID != 17 || got.ChannelID != 456 || got.SubscriptionID != 123 || got.ModelName != "model-x" || got.RequestID != "req-abc" || got.TokenID != 789 {
		t.Fatalf("decoded log = %+v", got)
	}
	if got.requestFailed() {
		t.Fatal("explicit successful request was classified as failed")
	}
}

func TestUpstreamLogOtherAcceptsStringAndObject(t *testing.T) {
	const factsJSON = `{"request_final_status":"failed","status_code":503,"upstream_status":502,"error_code":"upstream_error","smart_route_attempts":[{"channel_id":456,"channel_name":"failed-channel","status_code":502,"error_code":"bad_gateway","kind":"http_error"},{"channel_id":789,"channel_name":"ok-channel","status_code":200}]}`
	encoded, err := json.Marshal(factsJSON)
	if err != nil {
		t.Fatal(err)
	}

	logs := []UpstreamLog{
		{Other: encoded},
		{Other: json.RawMessage(factsJSON)},
	}
	for i, log := range logs {
		if !log.requestFailed() {
			t.Fatalf("log %d: explicit failed status was not recognized", i)
		}
		attempts := log.attemptRows()
		if len(attempts) != 2 {
			t.Fatalf("log %d: got %d attempts, want 2", i, len(attempts))
		}
		if attempts[0].ChannelID != 456 || attempts[0].Success || attempts[0].ErrorCode != "bad_gateway" || attempts[0].StatusCode != 502 {
			t.Fatalf("log %d: first attempt decoded incorrectly: %+v", i, attempts[0])
		}
		if attempts[1].ChannelID != 789 || !attempts[1].Success {
			t.Fatalf("log %d: second attempt decoded incorrectly: %+v", i, attempts[1])
		}
	}
}

func TestUpstreamLogRequestFailedFallbackAndClientCancellation(t *testing.T) {
	cases := []struct {
		name string
		log  UpstreamLog
		want bool
	}{
		{"status code indicates failure", UpstreamLog{Other: json.RawMessage(`{"status_code":400}`)}, true},
		{"error code indicates failure", UpstreamLog{Other: json.RawMessage(`{"error_code":"bad_request"}`)}, true},
		{"explicit success overrides error fields", UpstreamLog{Other: json.RawMessage(`{"request_final_status":"success","status_code":503}`)}, false},
		{"empty facts are not failure", UpstreamLog{Other: json.RawMessage(`{}`)}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.log.requestFailed(); got != tc.want {
				t.Fatalf("requestFailed() = %v, want %v", got, tc.want)
			}
		})
	}

	cancelled := UpstreamLog{ChannelID: 12, Other: json.RawMessage(`{"request_final_status":"failed","cancel_origin":"client","status_code":499}`)}.attemptRows()
	if len(cancelled) != 1 || !cancelled[0].ClientCancelled || cancelled[0].Success {
		t.Fatalf("cancelled attempt = %+v", cancelled)
	}
}

func TestUpstreamLogAttemptRowsWithoutAttemptDetails(t *testing.T) {
	log := UpstreamLog{
		ChannelID:   11,
		ChannelName: "fallback-channel",
		Other:       json.RawMessage(`{"request_final_status":"failed","upstream_status":502,"error_code":"gateway_error"}`),
	}
	got := log.attemptRows()
	want := []UpstreamLogAttempt{{
		Index: 0, ChannelID: 11, ChannelName: "fallback-channel", StatusCode: 502,
		ErrorCode: "gateway_error", Success: false,
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("attemptRows() = %+v, want %+v", got, want)
	}
}
