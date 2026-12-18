package a6pool

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestFillPoolChannelMetrics(t *testing.T) {
	var searches int32
	var badPath, badQuery atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&searches, 1)
		if r.URL.Path != "/api/marketplace/channels/search" {
			badPath.Store(true)
		}
		if r.URL.Query().Get("model") != "model-x" || r.URL.Query().Get("token_id") != "77" {
			badQuery.Store(true)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":{"total":1,"page":1,"items":[{
			"listing_id":1,"channel_id":11,"channel_name":"ch-11","model_name":"model-x",
			"recent_success_rate":9850,"p50_ttft_ms":1234,"cache_hit_rate_24h":4567,
			"cache_hit_state":"rate","sample_count":200,
			"realtime_ratio_cny":0.123456,"realtime_ratio_usd":0.017,"realtime_ratio_domestic":true
		}]}}`))
	}))
	defer server.Close()

	client := NewClient(Credentials{BaseURL: server.URL, AccessToken: "token", UserID: 1}, ClientOptions{HTTPClient: server.Client()})
	pools := []Pool{
		{
			ModelName:    "model-x",
			Channels:     []PoolChannel{{ChannelID: 11, ChannelName: "ch-11"}},
			AutoChannels: []PoolAutoChannel{{ChannelID: 11, ChannelName: "ch-11", CacheHitRateBps: 111}},
		},
		{
			ModelName: "model-x",
			Channels:  []PoolChannel{{ChannelID: 99, ChannelName: "missing"}},
		},
	}

	(&Service{}).FillPoolChannelMetrics(context.Background(), client, 77, pools)

	if got := atomic.LoadInt32(&searches); got != 1 {
		t.Fatalf("search calls = %d, want 1", got)
	}
	if badPath.Load() || badQuery.Load() {
		t.Fatalf("unexpected request: badPath=%v badQuery=%v", badPath.Load(), badQuery.Load())
	}
	manual := pools[0].Channels[0]
	if manual.Ratio != 0.123456 || manual.SuccessRateBp != 9850 || manual.TTFTMs != 1234 ||
		manual.CacheHitRateBps != 4567 || manual.CacheHitState != "rate" || manual.SampleCount != 200 {
		t.Fatalf("manual metrics not filled: %+v", manual)
	}
	auto := pools[0].AutoChannels[0]
	if auto.Ratio != 0.123456 || auto.SuccessRateBp != 9850 || auto.TTFTMs != 1234 ||
		auto.CacheHitRateBps != 4567 || auto.CacheHitState != "rate" || auto.SampleCount != 200 {
		t.Fatalf("auto metrics not filled: %+v", auto)
	}
	missing := pools[1].Channels[0]
	if missing.Ratio != 0 || missing.SuccessRateBp != 0 || missing.TTFTMs != 0 || missing.CacheHitRateBps != 0 {
		t.Fatalf("missing channel should stay zero: %+v", missing)
	}
}
