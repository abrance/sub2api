package a6pool

import "testing"

func TestChannelQualityErrorClassification(t *testing.T) {
	cases := []struct {
		name    string
		attempt UpstreamLogAttempt
		quality bool
	}{
		{"server failure", UpstreamLogAttempt{StatusCode: 502}, true},
		{"rate limit separate", UpstreamLogAttempt{StatusCode: 429}, false},
		{"timeout", UpstreamLogAttempt{ErrorType: "timeout"}, true},
		{"network", UpstreamLogAttempt{ErrorCode: "do_request_failed"}, true},
		{"capability", UpstreamLogAttempt{StatusCode: 503, ErrorCode: "capability_not_supported"}, false},
		{"invalid request", UpstreamLogAttempt{StatusCode: 400, ErrorType: "invalid_request"}, false},
		{"policy", UpstreamLogAttempt{StatusCode: 400, ErrorType: "content_policy"}, false},
		{"cancel", UpstreamLogAttempt{StatusCode: 502, ClientCancelled: true}, false},
		{"unknown", UpstreamLogAttempt{}, false},
		{"success", UpstreamLogAttempt{StatusCode: 200, Success: true}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, quality := classifyQualityError(UpstreamLog{}, tc.attempt)
			if quality != tc.quality || status != tc.attempt.StatusCode {
				t.Fatalf("status=%d quality=%v want %d,%v", status, quality, tc.attempt.StatusCode, tc.quality)
			}
		})
	}
}
