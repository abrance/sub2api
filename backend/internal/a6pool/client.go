package a6pool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// 错误码，来自 a6api 文档与实测。
const (
	CodeRateLimited        = "access_token_rate_limit_reached"
	CodeAuthRequired       = "dashboard_auth_required"
	CodeAuthTokenInvalid   = "dashboard_auth_access_token_invalid"
	CodeUserIDMissing      = "dashboard_auth_user_id_missing"
	CodeSearchOverloaded   = "marketplace_search_overloaded"
	CodeDuplicatePool      = "subscription_duplicate_token_model"
	CodeVersionConflict    = "subscription_config_version_conflict"
	CodeChannelRequired    = "subscription_channel_required"
	CodeChannelNotInMarket = "channel_not_in_marketplace"
	CodeChannelUnavailable = "channel_disabled_or_unavailable"
	CodeChannelNotMarket   = "channel_not_marketplace"
	CodeSupplierBlocked    = "user_supplier_blocked"
	CodeChannelNotFound    = "subscription_channel_not_found"
	CodePoolNotFound       = "subscription_not_found"
)

// APIError 是一次 a6api 调用失败的结构化错误。
type APIError struct {
	HTTPStatus int
	Code       string
	Message    string
	Field      string
	RequestID  string
	RetryAfter time.Duration
	ChannelIDs []int64 // channel_not_in_marketplace 等会附带被拒渠道
}

func (e *APIError) Error() string {
	parts := []string{fmt.Sprintf("upstream http=%d", e.HTTPStatus)}
	if e.Code != "" {
		parts = append(parts, "code="+e.Code)
	}
	if e.Field != "" {
		parts = append(parts, "field="+e.Field)
	}
	if e.Message != "" && e.Message != e.Code {
		parts = append(parts, "msg="+e.Message)
	}
	if e.RequestID != "" {
		parts = append(parts, "request_id="+e.RequestID)
	}
	return strings.Join(parts, " ")
}

// Retryable 报告该错误是否值得重试。
func (e *APIError) Retryable() bool {
	switch {
	case e.HTTPStatus == http.StatusTooManyRequests:
		return true
	case e.HTTPStatus >= 500:
		return true
	case e.Code == CodeSearchOverloaded:
		return true
	}
	return false
}

// IsCode 判断错误码是否匹配（同时兼容 errors.Is 的包装）。
func IsCode(err error, code string) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Code == code
	}
	return false
}

// APIErrorFrom 提取 *APIError。
func APIErrorFrom(err error) (*APIError, bool) {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr, true
	}
	return nil, false
}

// Credentials 是一套 a6api 账户凭据。
type Credentials struct {
	BaseURL     string // 账户配置的上游 Base URL（为空时取 UPSTREAM_DEFAULT_BASE_URL）
	AccessToken string
	UserID      int64
}

// ClientOptions 控制重试与限流。
type ClientOptions struct {
	HTTPClient *http.Client
	Timeout    time.Duration
	MaxRetries int
	ReadRPS    float64                                          // GET 类
	SearchRPS  float64                                          // 搜索类
	WriteRPS   float64                                          // 写类
	Sleep      func(ctx context.Context, d time.Duration) error // 便于测试
}

func (o *ClientOptions) applyDefaults() {
	if o.HTTPClient == nil {
		o.HTTPClient = &http.Client{Timeout: 60 * time.Second}
	}
	if o.Timeout <= 0 {
		o.Timeout = 60 * time.Second
	}
	if o.MaxRetries <= 0 {
		o.MaxRetries = 5
	}
	if o.ReadRPS <= 0 {
		o.ReadRPS = 8
	}
	if o.SearchRPS <= 0 {
		o.SearchRPS = 1.5
	}
	if o.WriteRPS <= 0 {
		o.WriteRPS = 1.5
	}
	if o.Sleep == nil {
		o.Sleep = func(ctx context.Context, d time.Duration) error {
			if d <= 0 {
				return nil
			}
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-t.C:
				return nil
			}
		}
	}
}

// bucket 是令牌桶：按固定补充速率限制并发调用频率。
type bucket struct {
	mu       sync.Mutex
	tokens   float64
	capacity float64
	rate     float64
	last     time.Time
	now      func() time.Time
}

func newBucket(ratePerSec float64) *bucket {
	capacity := ratePerSec
	if capacity < 1 {
		capacity = 1
	}
	return &bucket{tokens: capacity, capacity: capacity, rate: ratePerSec, last: time.Now(), now: time.Now}
}

// take 阻塞直到取到一个令牌或 ctx 结束。
func (b *bucket) take(ctx context.Context, sleep func(context.Context, time.Duration) error) error {
	for {
		b.mu.Lock()
		now := b.now()
		b.tokens += now.Sub(b.last).Seconds() * b.rate
		if b.tokens > b.capacity {
			b.tokens = b.capacity
		}
		b.last = now
		if b.tokens >= 1 {
			b.tokens--
			b.mu.Unlock()
			return nil
		}
		wait := time.Duration((1 - b.tokens) / b.rate * float64(time.Second))
		b.mu.Unlock()
		if wait <= 0 {
			wait = time.Millisecond
		}
		if err := sleep(ctx, wait); err != nil {
			return err
		}
	}
}

// Client 是 a6api 用户开发 API 的最小客户端。
type Client struct {
	cred   Credentials
	opts   ClientOptions
	reads  *bucket
	search *bucket
	writes *bucket
	// lastSnapshotAt 记录最近一次 search 返回的平台快照时间（unix 秒），
	// 用于判断"拿到的指标是否已经过时"。
	lastSnapshotAt atomic.Int64
}

// LastSnapshotAt 返回最近一次 search 的平台快照时间；零值表示未知。
func (c *Client) LastSnapshotAt() time.Time {
	v := c.lastSnapshotAt.Load()
	if v <= 0 {
		return time.Time{}
	}
	return time.Unix(v, 0)
}

// NewClient 构造客户端。
func NewClient(cred Credentials, opts ClientOptions) *Client {
	opts.applyDefaults()
	base := strings.TrimRight(strings.TrimSpace(cred.BaseURL), "/")
	if base == "" {
		base = DefaultBaseURL()
	}
	cred.BaseURL = base
	return &Client{
		cred:   cred,
		opts:   opts,
		reads:  newBucket(opts.ReadRPS),
		search: newBucket(opts.SearchRPS),
		writes: newBucket(opts.WriteRPS),
	}
}

// kind 区分限流桶。
type reqKind int

const (
	kindRead reqKind = iota
	kindSearch
	kindWrite
)

func (c *Client) bucketFor(kind reqKind) *bucket {
	switch kind {
	case kindSearch:
		return c.search
	case kindWrite:
		return c.writes
	default:
		return c.reads
	}
}

// envelope 是 a6api 的通用响应包装。
type envelope struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Code    string          `json:"code"`
	Field   string          `json:"field"`
	Data    json.RawMessage `json:"data"`
	// 部分老接口失败时只有 success/message
}

// UpstreamLog is the minimal routing/error subset returned by GET /api/log/self.
type UpstreamLog struct {
	ID             int64           `json:"id"`
	CreatedAt      int64           `json:"created_at"`
	Type           int             `json:"type"`
	RouteType      string          `json:"route_type"`
	SubscriptionID int64           `json:"smart_route_subscription_id"`
	ChannelID      int64           `json:"channel"`
	ChannelName    string          `json:"channel_name"`
	ModelName      string          `json:"model_name"`
	TokenID        int64           `json:"token_id"`
	RequestID      string          `json:"request_id"`
	Other          json.RawMessage `json:"other"`
}

type upstreamLogOther struct {
	ErrorCode       string `json:"error_code"`
	ErrorType       string `json:"error_type"`
	RequestStatus   string `json:"request_final_status"`
	StatusCode      int    `json:"status_code"`
	UpstreamStatus  int    `json:"upstream_status"`
	FailureOwner    string `json:"failure_owner"`
	FailureCategory string `json:"failure_category"`
	FailureStage    string `json:"failure_stage"`
	CancelOrigin    string `json:"cancel_origin"`
	Attempts        []struct {
		ChannelID   int64  `json:"channel_id"`
		ChannelName string `json:"channel_name"`
		StatusCode  int    `json:"status_code"`
		ErrorCode   string `json:"error_code"`
		Message     string `json:"message"`
		Kind        string `json:"kind"`
	} `json:"smart_route_attempts"`
}

// ListUpstreamLogs fetches one A6 user-log page. p is 1-based on this endpoint.
func (c *Client) ListUpstreamLogs(ctx context.Context, page, pageSize int, sinceUnix int64) ([]UpstreamLog, int, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 100
	}
	q := url.Values{}
	q.Set("p", strconv.Itoa(page))
	q.Set("page_size", strconv.Itoa(pageSize))
	if sinceUnix > 0 {
		q.Set("start_timestamp", strconv.FormatInt(sinceUnix, 10))
	}
	var out struct {
		Page  int           `json:"page"`
		Total int           `json:"total"`
		Items []UpstreamLog `json:"items"`
	}
	_, err := c.do(ctx, kindRead, http.MethodGet, "/api/log/self", q, nil, &out)
	return out.Items, out.Total, err
}

func (l UpstreamLog) errorFacts() upstreamLogOther {
	var facts upstreamLogOther
	if len(l.Other) == 0 {
		return facts
	}
	var encoded string
	if err := json.Unmarshal(l.Other, &encoded); err == nil {
		_ = json.Unmarshal([]byte(encoded), &facts)
		return facts
	}
	_ = json.Unmarshal(l.Other, &facts)
	return facts
}

func (l UpstreamLog) requestFailed() bool {
	facts := l.errorFacts()
	switch strings.ToLower(strings.TrimSpace(facts.RequestStatus)) {
	case "failed", "error":
		return true
	case "success", "succeeded", "ok":
		return false
	}
	return facts.StatusCode >= http.StatusBadRequest || facts.UpstreamStatus >= http.StatusBadRequest || facts.ErrorCode != ""
}

func (l UpstreamLog) attemptRows() []UpstreamLogAttempt {
	facts := l.errorFacts()
	if len(facts.Attempts) == 0 {
		status := firstPositive(facts.UpstreamStatus, facts.StatusCode)
		failed := l.requestFailed()
		return []UpstreamLogAttempt{{
			Index: 0, ChannelID: l.ChannelID, ChannelName: l.ChannelName,
			StatusCode: status,
			ErrorCode:  facts.ErrorCode, ErrorType: facts.ErrorType,
			FailureOwner: facts.FailureOwner, FailureCategory: facts.FailureCategory,
			FailureStage: facts.FailureStage, Success: !failed,
			ClientCancelled: facts.CancelOrigin == "client" || facts.FailureOwner == "client" || facts.FailureCategory == "client_canceled",
		}}
	}
	rows := make([]UpstreamLogAttempt, 0, len(facts.Attempts))
	for i, attempt := range facts.Attempts {
		rows = append(rows, UpstreamLogAttempt{
			Index: i, ChannelID: attempt.ChannelID, ChannelName: attempt.ChannelName,
			StatusCode: attempt.StatusCode, ErrorCode: attempt.ErrorCode,
			ErrorType: attempt.Kind, Success: attempt.StatusCode > 0 && attempt.StatusCode < http.StatusBadRequest && attempt.ErrorCode == "",
			ClientCancelled: facts.CancelOrigin == "client" || facts.FailureOwner == "client" || facts.FailureCategory == "client_canceled",
		})
	}
	return rows
}

type UpstreamLogAttempt struct {
	Index           int
	ChannelID       int64
	ChannelName     string
	StatusCode      int
	ErrorCode       string
	ErrorMessage    string
	ErrorType       string
	FailureOwner    string
	FailureCategory string
	FailureStage    string
	ClientCancelled bool
	Success         bool
}

func firstPositive(values ...int) int {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}

// do 执行一次带鉴权、限流、重试的请求，并把 data 解到 out。
func (c *Client) do(ctx context.Context, kind reqKind, method, path string, query url.Values, body any, out any) (requestID string, err error) {
	if c.cred.BaseURL == "" {
		return "", errors.New("upstream base url is not configured (set it on the account or UPSTREAM_DEFAULT_BASE_URL)")
	}
	u := c.cred.BaseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}

	var payload []byte
	if body != nil {
		if payload, err = json.Marshal(body); err != nil {
			return "", fmt.Errorf("marshal body: %w", err)
		}
	}

	var lastErr error
	for attempt := 0; attempt <= c.opts.MaxRetries; attempt++ {
		if err := c.bucketFor(kind).take(ctx, c.opts.Sleep); err != nil {
			return "", err
		}

		requestID, retryAfter, retryable, err := c.once(ctx, method, u, payload, out)
		if err == nil {
			return requestID, nil
		}
		lastErr = err

		var apiErr *APIError
		if errors.As(err, &apiErr) {
			// 鉴权/参数类错误不重试
			if !retryable && !apiErr.Retryable() {
				return apiErr.RequestID, err
			}
			if apiErr.RetryAfter > 0 {
				retryAfter = apiErr.RetryAfter
			}
		} else {
			// 网络错误可重试
			retryable = true
		}
		if !retryable && attempt > 0 {
			break
		}

		if retryAfter <= 0 {
			retryAfter = backoff(attempt)
		}
		if sleepErr := c.opts.Sleep(ctx, retryAfter); sleepErr != nil {
			return requestID, sleepErr
		}
	}
	return requestID, lastErr
}

func backoff(attempt int) time.Duration {
	base := 500 * time.Millisecond
	d := base << attempt
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	// ±20% 抖动，避免多实例同步重试
	jitter := time.Duration(float64(d) * 0.2 * (rand.Float64()*2 - 1))
	return d + jitter
}

func (c *Client) once(ctx context.Context, method, u string, payload []byte, out any) (requestID string, retryAfter time.Duration, retryable bool, err error) {
	var rdr io.Reader
	if payload != nil {
		rdr = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rdr)
	if err != nil {
		return "", 0, false, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", c.cred.AccessToken)
	req.Header.Set("New-Api-User", strconv.FormatInt(c.cred.UserID, 10))
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.opts.HTTPClient.Do(req)
	if err != nil {
		return "", 0, true, err
	}
	defer func() { _ = resp.Body.Close() }()

	requestID = resp.Header.Get("X-Oneapi-Request-Id")
	if ra := resp.Header.Get("Retry-After"); ra != "" {
		if secs, convErr := strconv.Atoi(strings.TrimSpace(ra)); convErr == nil && secs > 0 {
			retryAfter = time.Duration(secs) * time.Second
		}
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return requestID, retryAfter, true, err
	}

	var env envelope
	if len(bytes.TrimSpace(raw)) > 0 {
		if jsonErr := json.Unmarshal(raw, &env); jsonErr != nil {
			// 非 JSON 响应：按状态码判断
			return requestID, retryAfter, resp.StatusCode >= 500, &APIError{
				HTTPStatus: resp.StatusCode, RequestID: requestID,
				Message: truncate(string(raw), 200),
			}
		}
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 && env.Success {
		if out != nil && len(env.Data) > 0 && string(env.Data) != "null" {
			if err := json.Unmarshal(env.Data, out); err != nil {
				return requestID, retryAfter, false, fmt.Errorf("decode data: %w", err)
			}
		}
		return requestID, retryAfter, false, nil
	}

	apiErr := &APIError{
		HTTPStatus: resp.StatusCode,
		Code:       env.Code,
		Message:    env.Message,
		Field:      env.Field,
		RequestID:  requestID,
		RetryAfter: retryAfter,
	}
	// 错误体里可能带 channel_ids
	var extra struct {
		ChannelIDs []int64 `json:"channel_ids"`
	}
	if len(env.Data) > 0 {
		_ = json.Unmarshal(env.Data, &extra)
	}
	apiErr.ChannelIDs = extra.ChannelIDs
	return requestID, retryAfter, false, apiErr
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// --- 具体接口 ---

// WhoAmI 读取账户信息，用于连通性测试。
func (c *Client) WhoAmI(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	_, err := c.do(ctx, kindRead, http.MethodGet, "/api/user/self", nil, nil, &out)
	return out, err
}

// ListTokens 列出账户下的转发令牌。
func (c *Client) ListTokens(ctx context.Context, page, pageSize int) ([]Token, int, error) {
	q := url.Values{}
	q.Set("p", strconv.Itoa(page))
	q.Set("page_size", strconv.Itoa(pageSize))
	var out struct {
		Total int     `json:"total"`
		Items []Token `json:"items"`
	}
	_, err := c.do(ctx, kindRead, http.MethodGet, "/api/token/", q, nil, &out)
	return out.Items, out.Total, err
}

// GetToken 读取单枚令牌。
func (c *Client) GetToken(ctx context.Context, id int64) (*Token, error) {
	var out Token
	_, err := c.do(ctx, kindRead, http.MethodGet, fmt.Sprintf("/api/token/%d", id), nil, nil, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ListPools 列出路由池。modelNames 为空表示不筛选。
func (c *Client) ListPools(ctx context.Context, tokenID int64, modelNames []string, page, pageSize int) ([]Pool, int, error) {
	q := url.Values{}
	q.Set("p", strconv.Itoa(page))
	q.Set("page_size", strconv.Itoa(pageSize))
	if tokenID > 0 {
		q.Set("token_id", strconv.FormatInt(tokenID, 10))
	}
	if len(modelNames) > 0 {
		q.Set("model_names", strings.Join(modelNames, ","))
	}
	var out struct {
		Total int    `json:"total"`
		Items []Pool `json:"items"`
	}
	_, err := c.do(ctx, kindRead, http.MethodGet, "/api/subscriptions", q, nil, &out)
	return out.Items, out.Total, err
}

// GetPool 读取单个路由池。
func (c *Client) GetPool(ctx context.Context, id int64) (*Pool, error) {
	var out Pool
	_, err := c.do(ctx, kindRead, http.MethodGet, fmt.Sprintf("/api/subscriptions/%d", id), nil, nil, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// SearchParams 是广场渠道搜索参数。
type SearchParams struct {
	Model              string
	TokenID            int64
	Page               int
	PageSize           int
	Sort               string
	ExcludeUnavailable *bool // nil = 服务端默认（true）
	ChannelID          int64
}

// SearchChannels 搜索一页广场渠道。
//
// page_size 必须 <= 100：实测 >100 时服务端会省略 cache_hit_rate_24h、
// cache_hit_state、throughput_tps、success_rate_24h 等趋势字段。
func (c *Client) SearchChannels(ctx context.Context, p SearchParams) (items []Channel, total int, page int, err error) {
	if p.PageSize <= 0 {
		p.PageSize = 100
	}
	if p.PageSize > 100 {
		p.PageSize = 100
	}
	if p.Page <= 0 {
		p.Page = 1
	}
	q := url.Values{}
	q.Set("page", strconv.Itoa(p.Page))
	q.Set("page_size", strconv.Itoa(p.PageSize))
	if p.Model != "" {
		q.Set("model", p.Model)
	}
	if p.TokenID > 0 {
		q.Set("token_id", strconv.FormatInt(p.TokenID, 10))
	}
	if p.Sort != "" {
		q.Set("sort", p.Sort)
	}
	if p.ChannelID > 0 {
		q.Set("channel_id", strconv.FormatInt(p.ChannelID, 10))
	}
	if p.ExcludeUnavailable != nil {
		q.Set("exclude_unavailable", strconv.FormatBool(*p.ExcludeUnavailable))
	}
	var out struct {
		Total               int       `json:"total"`
		Page                int       `json:"page"`
		Items               []Channel `json:"items"`
		SnapshotGeneratedAt int64     `json:"snapshot_generated_at"`
	}
	_, err = c.do(ctx, kindSearch, http.MethodGet, "/api/marketplace/channels/search", q, nil, &out)
	if out.SnapshotGeneratedAt > 0 {
		c.lastSnapshotAt.Store(out.SnapshotGeneratedAt)
	}
	return out.Items, out.Total, out.Page, err
}

// SearchAll 翻页拉取全部结果（按 total 循环，不依赖空页）。
func (c *Client) SearchAll(ctx context.Context, p SearchParams) ([]Channel, error) {
	include := false
	p.ExcludeUnavailable = &include
	p.Sort = "id"
	pageSize := 100
	first, total, _, err := c.SearchChannels(ctx, SearchParams{
		Model: p.Model, TokenID: p.TokenID, Page: 1, PageSize: pageSize,
		Sort: p.Sort, ExcludeUnavailable: p.ExcludeUnavailable,
	})
	if err != nil {
		return nil, err
	}
	all := make([]Channel, 0, total)
	all = append(all, first...)
	pages := (total + pageSize - 1) / pageSize
	for page := 2; page <= pages; page++ {
		items, _, _, err := c.SearchChannels(ctx, SearchParams{
			Model: p.Model, TokenID: p.TokenID, Page: page, PageSize: pageSize,
			Sort: p.Sort, ExcludeUnavailable: p.ExcludeUnavailable,
		})
		if err != nil {
			return nil, err
		}
		if len(items) == 0 {
			break
		}
		all = append(all, items...)
	}
	return all, nil
}

// PelicanLatest 读取某渠道某模型最近一次鹈鹕 SVG 检测结果（只读，不产生费用）。
func (c *Client) PelicanLatest(ctx context.Context, channelID int64, model string) (*PelicanLatest, error) {
	q := url.Values{}
	q.Set("channel_id", strconv.FormatInt(channelID, 10))
	q.Set("model", model)
	var out PelicanLatest
	_, err := c.do(ctx, kindRead, http.MethodGet, "/api/marketplace/self-tests/pelican/latest", q, nil, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// QueryConcurrency 批量查询并发（按 listing）。
func (c *Client) QueryConcurrency(ctx context.Context, listingIDs []int64) ([]Concurrency, error) {
	if len(listingIDs) == 0 {
		return nil, nil
	}
	var out struct {
		Items []Concurrency `json:"items"`
	}
	body := map[string]any{"listing_ids": listingIDs}
	_, err := c.do(ctx, kindRead, http.MethodPost, "/api/marketplace/public/channel-concurrency/query", nil, body, &out)
	return out.Items, err
}

// CreatePoolBody 是新建路由池的正文。
type CreatePoolBody struct {
	TokenID            int64           `json:"token_id"`
	ModelName          string          `json:"model_name"`
	Channels           []PoolChannelIn `json:"channels,omitempty"`
	SortStrategy       string          `json:"sort_strategy,omitempty"`
	FallbackEnabled    *bool           `json:"fallback_enabled,omitempty"`
	AutoPoolEnabled    *bool           `json:"auto_pool_enabled,omitempty"`
	MinCacheHitRateBps *int            `json:"min_cache_hit_rate_bps,omitempty"`
}

// PoolChannelIn 是写入池的渠道项。
type PoolChannelIn struct {
	ChannelID int64 `json:"channel_id"`
	Priority  *int  `json:"priority,omitempty"`
}

// CreatePool 新建路由池（非幂等：重复会返回 409 duplicate）。
// 返回的 requestID 用于决策日志对账。
func (c *Client) CreatePool(ctx context.Context, body CreatePoolBody) (*Pool, string, error) {
	var out Pool
	requestID, err := c.do(ctx, kindWrite, http.MethodPost, "/api/subscriptions", nil, body, &out)
	if err != nil {
		return nil, requestID, err
	}
	return &out, requestID, nil
}

// ReplacePoolConfigBody 是整体替换路由池配置的正文（全量，缺字段会被置空）。
type ReplacePoolConfigBody struct {
	ExpectedConfigVersion int64           `json:"expected_config_version"`
	Channels              []PoolChannelIn `json:"channels"`
	MinCacheHitRateBps    *int            `json:"min_cache_hit_rate_bps"`
	Caps                  *Caps           `json:"caps,omitempty"`
	SortStrategy          string          `json:"sort_strategy,omitempty"`
	AutoPoolEnabled       *bool           `json:"auto_pool_enabled,omitempty"`
	MinRatio              string          `json:"min_ratio,omitempty"`
	MaxRatio              string          `json:"max_ratio,omitempty"`
	FallbackEnabled       *bool           `json:"fallback_enabled,omitempty"`
}

// ReplacePoolConfig 整体替换路由池配置（原子）。
// 返回的 requestID 用于决策日志对账。
func (c *Client) ReplacePoolConfig(ctx context.Context, poolID int64, body ReplacePoolConfigBody) (*Pool, string, error) {
	var out Pool
	requestID, err := c.do(ctx, kindWrite, http.MethodPut, fmt.Sprintf("/api/subscriptions/%d/config", poolID), nil, body, &out)
	if err != nil {
		return nil, requestID, err
	}
	return &out, requestID, nil
}

// AddChannel 向池中添加一个渠道（幂等）。
func (c *Client) AddChannel(ctx context.Context, poolID, channelID int64) (*Pool, error) {
	var out Pool
	body := map[string]int64{"channel_id": channelID}
	_, err := c.do(ctx, kindWrite, http.MethodPatch, fmt.Sprintf("/api/subscriptions/%d/channels", poolID), nil, body, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// RemoveChannel 从池中移除一个渠道（幂等）。
func (c *Client) RemoveChannel(ctx context.Context, poolID, channelID int64) (*Pool, error) {
	var out Pool
	_, err := c.do(ctx, kindWrite, http.MethodDelete, fmt.Sprintf("/api/subscriptions/%d/channels/%d", poolID, channelID), nil, nil, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// SetChannelPriority 设置渠道优先级（0-100，nil 清除）。
func (c *Client) SetChannelPriority(ctx context.Context, poolID, channelID int64, priority *int) (*Pool, error) {
	var out Pool
	body := map[string]any{"priority": priority}
	_, err := c.do(ctx, kindWrite, http.MethodPatch, fmt.Sprintf("/api/subscriptions/%d/channels/%d/priority", poolID, channelID), nil, body, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// DeletePool 删除路由池。
func (c *Client) DeletePool(ctx context.Context, poolID int64) error {
	_, err := c.do(ctx, kindWrite, http.MethodDelete, fmt.Sprintf("/api/subscriptions/%d", poolID), nil, nil, nil)
	return err
}
