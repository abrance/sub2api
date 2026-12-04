//go:build unit

package service

import (
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A6 提交流之后商家断流时，上游会在 SSE 里推 response.failed，文案里带商家信息与
// request_id。这类内容不该原样给终端用户看，靠错误透传规则按错误码关键字改写。
func TestApplyOpenAIStreamFailedRuleHidesA6StreamCommitFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	custom := "上游服务在流式响应中中断，请重新发起本次请求。"
	rules := []*model.ErrorPassthroughRule{{
		ID: 1, Name: "hide a6 stream commit failure", Enabled: true, Priority: 1,
		Keywords:        []string{"smart_route_stream_commit_failure"},
		MatchMode:       model.MatchModeAny,
		Platforms:       []string{PlatformOpenAI},
		PassthroughCode: true,
		PassthroughBody: false,
		CustomMessage:   &custom,
	}}
	svc := newTestService(rules)

	payload := []byte(`{"type":"response.failed","sequence_number":10,"response":{"id":"","object":"response","status":"failed","output":[],"error":{"code":"smart_route_stream_commit_failure","message":"智能路由流式响应中途失败。 原因：个人池商家在流式响应开始后中断… request_id: 202612030009195396555348268d9d62rKrldVs"}}}`)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	BindErrorPassthroughService(c, svc)

	_, _, msg, matched := applyOpenAIStreamFailedErrorPassthroughRule(c, PlatformOpenAI, payload, "智能路由流式响应中途失败")
	require.True(t, matched, "keyword rule must match the stream failed frame")
	assert.Equal(t, custom, msg, "client must not see the upstream message")
	assert.NotContains(t, msg, "个人池商家")
	assert.NotContains(t, msg, "request_id")

	// 规则不能误伤正常完成的事件。
	okPayload := []byte(`{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[]}}`)
	_, _, _, okMatched := applyOpenAIStreamFailedErrorPassthroughRule(c, PlatformOpenAI, okPayload, "")
	assert.False(t, okMatched)
}
