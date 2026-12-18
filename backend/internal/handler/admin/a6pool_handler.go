package admin

import (
	"errors"
	"strconv"
	"strings"
	"sync"

	"github.com/Wei-Shaw/sub2api/internal/a6pool"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"

	"github.com/gin-gonic/gin"
)

// A6PoolHandler 是「上游管理」模块的管理端 handler。
type A6PoolHandler struct {
	service *a6pool.Service
}

// NewA6PoolHandler 创建 handler。
func NewA6PoolHandler(service *a6pool.Service) *A6PoolHandler {
	return &A6PoolHandler{service: service}
}

func (h *A6PoolHandler) store() *a6pool.Store { return h.service.Store() }

// --- accounts ---

type a6AccountRequest struct {
	Name        string `json:"name" binding:"required,max=100"`
	BaseURL     string `json:"base_url" binding:"omitempty,max=300"`
	AccessToken string `json:"access_token" binding:"omitempty,max=500"`
	UserID      int64  `json:"user_id" binding:"required,min=1"`
	Enabled     *bool  `json:"enabled"`
}

func (h *A6PoolHandler) ListAccounts(c *gin.Context) {
	items, err := h.store().ListAccounts(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, items)
}

func (h *A6PoolHandler) UpsertAccount(c *gin.Context) {
	var req a6AccountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorFrom(c, infraerrors.BadRequest("VALIDATION_ERROR", err.Error()))
		return
	}
	var sealed []byte
	if strings.TrimSpace(req.AccessToken) != "" {
		cipher := h.service.Cipher()
		if cipher == nil {
			response.ErrorFrom(c, infraerrors.InternalServer("A6POOL_ENC_KEY_MISSING", "A6POOL_ENC_KEY is not configured on the server"))
			return
		}
		enc, err := cipher.Encrypt(strings.TrimSpace(req.AccessToken))
		if err != nil {
			response.ErrorFrom(c, infraerrors.BadRequest("ENCRYPT_FAILED", err.Error()))
			return
		}
		sealed = enc
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	baseURL := strings.TrimSpace(req.BaseURL)
	if baseURL == "" {
		baseURL = a6pool.DefaultBaseURL()
	}
	if baseURL == "" {
		response.ErrorFrom(c, infraerrors.BadRequest("BASE_URL_REQUIRED", "base_url is required (or set UPSTREAM_DEFAULT_BASE_URL on the server)"))
		return
	}
	id, err := h.store().UpsertAccount(c.Request.Context(), strings.TrimSpace(req.Name), baseURL, req.UserID, sealed, enabled)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"id": id})
}

func (h *A6PoolHandler) TestAccount(c *gin.Context) {
	id, err := a6ParseIDParam(c, "id")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	info, err := h.service.TestAccount(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, info)
}

// --- tokens ---

func (h *A6PoolHandler) ListTokens(c *gin.Context) {
	accountID, err := a6ParseQueryInt64(c, "account_id")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if c.Query("refresh") == "1" && accountID > 0 {
		if _, err := h.service.SyncTokens(c.Request.Context(), accountID); err != nil {
			response.ErrorFrom(c, err)
			return
		}
	}
	items, err := h.store().ListTokens(c.Request.Context(), accountID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, items)
}

// TokenPools 返回某令牌下所有池的实时状态（直接读 a6api，不落库）。
func (h *A6PoolHandler) TokenPools(c *gin.Context) {
	tokenID, err := a6ParseIDParam(c, "id")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	accountID, err := a6ParseQueryInt64(c, "account_id")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	client, err := h.service.ClientFor(c.Request.Context(), accountID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	pools, total, err := client.ListPools(c.Request.Context(), tokenID, nil, 1, 100)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	// 池详情逐个拉比较慢（一个令牌可能有 7+ 个池），这里并发拉取并保持原顺序。
	full := make([]a6pool.Pool, len(pools))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i := range pools {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			detail, err := client.GetPool(c.Request.Context(), pools[i].ID)
			if err != nil {
				full[i] = pools[i] // 详情失败时退回列表里的摘要，至少能看到池
				return
			}
			full[i] = *detail
		}(i)
	}
	wg.Wait()
	// 用广场搜索结果补齐手动/自动渠道的展示指标；失败时不影响池内容展示。
	h.service.FillPoolChannelMetrics(c.Request.Context(), client, tokenID, full)
	response.Success(c, gin.H{"items": full, "total": total})
}

// PelicanLatest 代理"最近一次鹈鹕 SVG 检测"（只读，带缓存，不发起新检测）。
func (h *A6PoolHandler) PelicanLatest(c *gin.Context) {
	accountID, err := a6ParseQueryInt64(c, "account_id")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if accountID <= 0 {
		response.ErrorFrom(c, infraerrors.BadRequest("INVALID_QUERY", "account_id is required"))
		return
	}
	channelID, _ := strconv.ParseInt(c.Query("channel_id"), 10, 64)
	model := strings.TrimSpace(c.Query("model"))
	if channelID <= 0 || model == "" {
		response.ErrorFrom(c, infraerrors.BadRequest("INVALID_QUERY", "channel_id and model are required"))
		return
	}
	data, err := h.service.PelicanLatest(c.Request.Context(), accountID, channelID, model)
	if err != nil {
		response.ErrorFrom(c, a6ErrorFrom(err))
		return
	}
	response.Success(c, data)
}

// --- channels ---

// ListChannels 代理 a6api 广场搜索，供前端筛选；不写库。
func (h *A6PoolHandler) ListChannels(c *gin.Context) {
	accountID, err := a6ParseQueryInt64(c, "account_id")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	client, err := h.service.ClientFor(c.Request.Context(), accountID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "100"))
	tokenID, _ := strconv.ParseInt(c.Query("token_id"), 10, 64)

	items, total, cur, err := client.SearchChannels(c.Request.Context(), a6pool.SearchParams{
		Model:    c.Query("model"),
		TokenID:  tokenID,
		Page:     page,
		PageSize: pageSize,
		Sort:     c.DefaultQuery("sort", "id"),
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	payload := gin.H{"items": items, "total": total, "page": cur, "page_size": pageSize}
	if snapAt := client.LastSnapshotAt(); !snapAt.IsZero() {
		payload["snapshot_at"] = snapAt
	}
	response.Success(c, payload)
}

// --- rules ---

type a6RuleRequest struct {
	AccountID int64  `json:"account_id" binding:"required,min=1"`
	TokenID   int64  `json:"token_id" binding:"required,min=1"`
	ModelName string `json:"model_name" binding:"required,max=200"`
	Enabled   *bool  `json:"enabled"`

	IntervalMinutes int `json:"interval_minutes" binding:"omitempty,min=1,max=60"`

	MaxRatioCNY         float64  `json:"max_ratio_cny"`
	MinRatioCNY         float64  `json:"min_ratio_cny"`
	MaxRatioUSD         float64  `json:"max_ratio_usd"`
	MinSuccessRateBp    int      `json:"min_success_rate_bp"`
	MaxSuccessRateBp    int      `json:"max_success_rate_bp"`
	MaxTTFTMs           int      `json:"max_ttft_ms"`
	MinTTFTMs           int      `json:"min_ttft_ms"`
	MinCacheHitRateBps  *int     `json:"min_cache_hit_rate_bps"`
	MaxCacheHitRateBps  *int     `json:"max_cache_hit_rate_bps"`
	MaxConcurrencyRatio float64  `json:"max_concurrency_ratio"`
	MinSampleCount      int      `json:"min_sample_count"`
	RequiredTags        []string `json:"required_tags"`
	ExcludedTags        []string `json:"excluded_tags"`
	RequireSVGTest      bool     `json:"require_svg_test"`

	WRatio   float64 `json:"w_ratio"`
	WSuccess float64 `json:"w_success"`
	WLatency float64 `json:"w_latency"`
	WCache   float64 `json:"w_cache"`

	TopN             int     `json:"top_n"`
	ScoreEnter       float64 `json:"score_enter"`
	ScoreExit        float64 `json:"score_exit"`
	MaxRatioDriftPct int     `json:"max_ratio_drift_pct"`

	MaxChangeRatio   float64 `json:"max_change_ratio"`
	DailyChangeLimit int     `json:"daily_change_limit"`
	MinPoolSize      int     `json:"min_pool_size"`
}

// toRule 把请求体转成规则，未填字段走默认值。
func (r a6RuleRequest) toRule() *a6pool.Rule {
	def := a6pool.DefaultSpec()
	rule := &a6pool.Rule{
		AccountID:        r.AccountID,
		TokenID:          r.TokenID,
		ModelName:        strings.TrimSpace(r.ModelName),
		Enabled:          true,
		IntervalMinutes:  5,
		Spec:             def,
		MaxChangeRatio:   0.30,
		DailyChangeLimit: 500,
		MinPoolSize:      1,
	}
	if r.Enabled != nil {
		rule.Enabled = *r.Enabled
	}
	if r.IntervalMinutes > 0 {
		rule.IntervalMinutes = r.IntervalMinutes
	}
	if r.MaxRatioCNY > 0 {
		rule.MaxRatioCNY = r.MaxRatioCNY
	}
	rule.MinRatioCNY = r.MinRatioCNY
	if r.MaxRatioUSD > 0 {
		rule.MaxRatioUSD = r.MaxRatioUSD
	}
	if r.MinSuccessRateBp > 0 {
		rule.MinSuccessRateBp = r.MinSuccessRateBp
	}
	rule.MaxSuccessRateBp = r.MaxSuccessRateBp
	if r.MaxTTFTMs > 0 {
		rule.MaxTTFTMs = r.MaxTTFTMs
	}
	rule.MinTTFTMs = r.MinTTFTMs
	// nil 表示"不限"：新建和编辑都按显式值处理，方便用户清空
	rule.MinCacheHitRateBps = r.MinCacheHitRateBps
	rule.MaxCacheHitRateBps = r.MaxCacheHitRateBps
	if r.MaxConcurrencyRatio > 0 {
		rule.MaxConcurrencyRatio = r.MaxConcurrencyRatio
	}
	if r.MinSampleCount > 0 {
		rule.MinSampleCount = r.MinSampleCount
	}
	if r.RequiredTags != nil {
		rule.RequiredTags = r.RequiredTags
	}
	if r.ExcludedTags != nil {
		rule.ExcludedTags = r.ExcludedTags
	}
	rule.RequireSVGTest = r.RequireSVGTest
	if r.WRatio > 0 {
		rule.WRatio = r.WRatio
	}
	if r.WSuccess > 0 {
		rule.WSuccess = r.WSuccess
	}
	if r.WLatency > 0 {
		rule.WLatency = r.WLatency
	}
	if r.WCache > 0 {
		rule.WCache = r.WCache
	}
	if r.TopN > 0 {
		rule.TopN = r.TopN
	}
	if r.ScoreEnter > 0 {
		rule.ScoreEnter = r.ScoreEnter
	}
	if r.ScoreExit > 0 {
		rule.ScoreExit = r.ScoreExit
	}
	if r.MaxRatioDriftPct > 0 {
		rule.MaxRatioDriftPct = r.MaxRatioDriftPct
	}
	if r.MaxChangeRatio > 0 {
		rule.MaxChangeRatio = r.MaxChangeRatio
	}
	if r.DailyChangeLimit > 0 {
		rule.DailyChangeLimit = r.DailyChangeLimit
	}
	if r.MinPoolSize > 0 {
		rule.MinPoolSize = r.MinPoolSize
	}
	return rule
}

// PreviewDraft 用当前表单条件立刻搜一遍广场，返回"现在有多少条能入池"，不落库、不写远端。
func (h *A6PoolHandler) PreviewDraft(c *gin.Context) {
	var req a6RuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorFrom(c, infraerrors.BadRequest("VALIDATION_ERROR", err.Error()))
		return
	}
	rule := req.toRule()
	if strings.TrimSpace(rule.ModelName) == "" {
		response.ErrorFrom(c, infraerrors.BadRequest("MODEL_REQUIRED", "model_name is required"))
		return
	}
	if err := validateWeights(rule); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	res, err := h.service.PreviewDraft(c.Request.Context(), a6pool.DraftRequest{
		AccountID: rule.AccountID,
		TokenID:   rule.TokenID,
		ModelName: rule.ModelName,
		Spec:      rule.Spec,
	})
	if err != nil {
		response.ErrorFrom(c, a6ErrorFrom(err))
		return
	}
	response.Success(c, res)
}

func (h *A6PoolHandler) ListRules(c *gin.Context) {
	accountID, err := a6ParseQueryInt64(c, "account_id")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	items, err := h.store().ListRules(c.Request.Context(), accountID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, items)
}

func (h *A6PoolHandler) CreateRule(c *gin.Context) {
	var req a6RuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorFrom(c, infraerrors.BadRequest("VALIDATION_ERROR", err.Error()))
		return
	}
	rule := req.toRule()
	if err := validateWeights(rule); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	created, err := h.store().InsertRule(c.Request.Context(), rule)
	if err != nil {
		response.ErrorFrom(c, a6ErrorFrom(err))
		return
	}
	response.Success(c, created)
}

func (h *A6PoolHandler) UpdateRule(c *gin.Context) {
	id, err := a6ParseIDParam(c, "id")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	var req a6RuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorFrom(c, infraerrors.BadRequest("VALIDATION_ERROR", err.Error()))
		return
	}
	rule := req.toRule()
	rule.ID = id
	if err := validateWeights(rule); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if err := h.store().SaveRule(c.Request.Context(), rule); err != nil {
		response.ErrorFrom(c, a6ErrorFrom(err))
		return
	}
	updated, err := h.store().GetRule(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, a6ErrorFrom(err))
		return
	}
	response.Success(c, updated)
}

func (h *A6PoolHandler) DeleteRule(c *gin.Context) {
	id, err := a6ParseIDParam(c, "id")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if err := h.store().DeleteRule(c.Request.Context(), id); err != nil {
		response.ErrorFrom(c, a6ErrorFrom(err))
		return
	}
	response.Success(c, gin.H{"deleted": id})
}

// PreviewRule 只计算不入库。
func (h *A6PoolHandler) PreviewRule(c *gin.Context) {
	id, err := a6ParseIDParam(c, "id")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	res, err := h.service.Preview(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, a6ErrorFrom(err))
		return
	}
	response.Success(c, res)
}

// RunRule 立即执行一次（真实写入）。
func (h *A6PoolHandler) RunRule(c *gin.Context) {
	id, err := a6ParseIDParam(c, "id")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	res, err := h.service.RunRule(c.Request.Context(), id, false)
	if err != nil && res == nil {
		response.ErrorFrom(c, a6ErrorFrom(err))
		return
	}
	response.Success(c, res)
}

func (h *A6PoolHandler) ListSnapshots(c *gin.Context) {
	id, err := a6ParseIDParam(c, "id")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	items, err := h.store().Snapshots(c.Request.Context(), id, a6pool.SnapshotKeep)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, items)
}

type a6RollbackRequest struct {
	SnapshotID int64 `json:"snapshot_id" binding:"required,min=1"`
}

func (h *A6PoolHandler) Rollback(c *gin.Context) {
	id, err := a6ParseIDParam(c, "id")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	var req a6RollbackRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorFrom(c, infraerrors.BadRequest("VALIDATION_ERROR", err.Error()))
		return
	}
	res, err := h.service.Rollback(c.Request.Context(), id, req.SnapshotID)
	if err != nil {
		response.ErrorFrom(c, a6ErrorFrom(err))
		return
	}
	response.Success(c, res)
}

func (h *A6PoolHandler) ListLogs(c *gin.Context) {
	ruleID, _ := strconv.ParseInt(c.Query("rule_id"), 10, 64)
	page, pageSize := response.ParsePagination(c)
	if pageSize > 200 {
		pageSize = 200
	}
	items, total, err := h.store().ListDecisions(c.Request.Context(), ruleID, c.Query("action"), pageSize, (page-1)*pageSize)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Paginated(c, items, int64(total), page, pageSize)
}

func validateWeights(r *a6pool.Rule) error {
	sum := r.WRatio + r.WSuccess + r.WLatency + r.WCache
	if sum < 0.999 || sum > 1.001 {
		return infraerrors.BadRequest("WEIGHTS_INVALID", "四个权重之和必须等于 1.0")
	}
	return nil
}

// a6ErrorFrom 把 a6pool 的领域错误映射成 HTTP 错误（未命中 404 而不是 500）。
func a6ErrorFrom(err error) error {
	switch {
	case errors.Is(err, a6pool.ErrRuleNotFound):
		return infraerrors.NotFound("A6POOL_RULE_NOT_FOUND", "rule not found")
	case errors.Is(err, a6pool.ErrSnapshotNotFound):
		return infraerrors.NotFound("A6POOL_SNAPSHOT_NOT_FOUND", "snapshot not found")
	case errors.Is(err, a6pool.ErrRuleExists):
		return infraerrors.Conflict("A6POOL_RULE_EXISTS", "a rule for this token and model already exists")
	case errors.Is(err, a6pool.ErrMissingEncKey):
		return infraerrors.InternalServer("A6POOL_ENC_KEY_MISSING", "A6POOL_ENC_KEY is not configured on the server")
	}
	return err
}

func a6ParseIDParam(c *gin.Context, name string) (int64, error) {
	v, err := strconv.ParseInt(c.Param(name), 10, 64)
	if err != nil || v <= 0 {
		return 0, infraerrors.BadRequest("INVALID_ID", "invalid "+name)
	}
	return v, nil
}

func a6ParseQueryInt64(c *gin.Context, name string) (int64, error) {
	raw := strings.TrimSpace(c.Query(name))
	if raw == "" {
		return 0, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, infraerrors.BadRequest("INVALID_QUERY", "invalid "+name)
	}
	return v, nil
}
