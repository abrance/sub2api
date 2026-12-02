//go:build unit

package service

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newEarlyPingTestContext() (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader("{}"))
	return c, rec
}

// 上游迟迟不给响应头时，阈值到了就先写出 SSE 头 + 注释帧，让链路上有字节流动。
func TestDoUpstreamWithEarlyPingWritesKeepaliveWhenHeadersAreSlow(t *testing.T) {
	cfg := &config.Config{Gateway: config.GatewayConfig{StreamEarlyPingSeconds: 1}}
	c, rec := newEarlyPingTestContext()

	resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}
	got, err := doUpstreamWithEarlyPing(cfg, c, true, 7, func() (*http.Response, error) {
		time.Sleep(1200 * time.Millisecond)
		return resp, nil
	})
	require.NoError(t, err)
	require.Same(t, resp, got)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "text/event-stream", rec.Header().Get("Content-Type"))
	require.Equal(t, "no", rec.Header().Get("X-Accel-Buffering"))
	require.Equal(t, ": keepalive\n\n", rec.Body.String())
}

// 上游在阈值内就返回时不应提前写任何字节，保持「可以换账号/改状态码」的原行为。
func TestDoUpstreamWithEarlyPingStaysSilentWhenHeadersAreFast(t *testing.T) {
	cfg := &config.Config{Gateway: config.GatewayConfig{StreamEarlyPingSeconds: 2}}
	c, rec := newEarlyPingTestContext()

	resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}
	got, err := doUpstreamWithEarlyPing(cfg, c, true, 7, func() (*http.Response, error) {
		return resp, nil
	})
	require.NoError(t, err)
	require.Same(t, resp, got)
	require.False(t, c.Writer.Written())
	require.Empty(t, rec.Body.String())
}

// 阈值 0（默认）与上游错误必须原样透传，不写任何字节。
func TestDoUpstreamWithEarlyPingDisabledOrErrorPassesThrough(t *testing.T) {
	t.Run("disabled", func(t *testing.T) {
		cfg := &config.Config{}
		c, rec := newEarlyPingTestContext()
		resp := &http.Response{StatusCode: http.StatusOK}
		got, err := doUpstreamWithEarlyPing(cfg, c, true, 7, func() (*http.Response, error) {
			time.Sleep(50 * time.Millisecond)
			return resp, nil
		})
		require.NoError(t, err)
		require.Same(t, resp, got)
		require.Empty(t, rec.Body.String())
	})

	t.Run("upstream error", func(t *testing.T) {
		cfg := &config.Config{Gateway: config.GatewayConfig{StreamEarlyPingSeconds: 1}}
		c, rec := newEarlyPingTestContext()
		wantErr := io.ErrUnexpectedEOF
		got, err := doUpstreamWithEarlyPing(cfg, c, true, 7, func() (*http.Response, error) {
			return nil, wantErr
		})
		require.Nil(t, got)
		require.ErrorIs(t, err, wantErr)
		require.Empty(t, rec.Body.String())
	})

	t.Run("non stream", func(t *testing.T) {
		cfg := &config.Config{Gateway: config.GatewayConfig{StreamEarlyPingSeconds: 1}}
		c, rec := newEarlyPingTestContext()
		resp := &http.Response{StatusCode: http.StatusOK}
		got, err := doUpstreamWithEarlyPing(cfg, c, false, 7, func() (*http.Response, error) {
			return resp, nil
		})
		require.NoError(t, err)
		require.Same(t, resp, got)
		require.Empty(t, rec.Body.String())
	})
}

// 回归：转发路径常常一上来就把 200 + text/event-stream 头写出去，但 body 要等上游首 token。
// CDN 判的是首字节（body），所以「头已发、body 为空」时仍然必须补一帧。
func TestDoUpstreamWithEarlyPingStillPingsWhenOnlyHeadersWereWritten(t *testing.T) {
	cfg := &config.Config{Gateway: config.GatewayConfig{StreamEarlyPingSeconds: 1}}
	c, rec := newEarlyPingTestContext()
	c.Header("Content-Type", "text/event-stream")
	c.Writer.WriteHeader(http.StatusOK)
	c.Writer.Flush() // 模拟「头已发出、body 还没写」

	resp := &http.Response{StatusCode: http.StatusOK}
	got, err := doUpstreamWithEarlyPing(cfg, c, true, 7, func() (*http.Response, error) {
		time.Sleep(1200 * time.Millisecond)
		return resp, nil
	})
	require.NoError(t, err)
	require.Same(t, resp, got)
	require.Equal(t, ": keepalive\n\n", rec.Body.String())
}
