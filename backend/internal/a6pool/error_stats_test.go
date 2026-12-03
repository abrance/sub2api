package a6pool

import "testing"

// A6 日志的 id 是查询结果集序号，会随窗口滑动变化，不能当作幂等键；
// 幂等键是 request_id，所以没有请求号的日志必须直接丢弃。
func TestBuildUpstreamAttemptRowsRequiresRequestID(t *testing.T) {
	item := UpstreamLog{ID: 5, CreatedAt: 1796300000, ModelName: "model-x", RequestID: "  ", ChannelID: 11}
	if rows := buildUpstreamAttemptRows(1, item); len(rows) != 0 {
		t.Fatalf("rows without request id = %d, want 0", len(rows))
	}
	item.RequestID = "req-1"
	rows := buildUpstreamAttemptRows(1, item)
	if len(rows) != 1 || rows[0].requestID != "req-1" {
		t.Fatalf("rows = %+v", rows)
	}
}
