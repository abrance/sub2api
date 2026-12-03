package admin

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/a6pool"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"

	"github.com/gin-gonic/gin"
)

func (h *A6PoolHandler) ChannelErrorStats(c *gin.Context) {
	accountID, err := a6ParseQueryInt64(c, "account_id")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if accountID < 0 {
		response.BadRequest(c, "account_id must not be negative")
		return
	}
	windowHours := 24
	if raw := strings.TrimSpace(c.Query("window_hours")); raw != "" {
		windowHours, err = strconv.Atoi(raw)
		if err != nil || (windowHours != 1 && windowHours != 6 && windowHours != 24) {
			response.BadRequest(c, "window_hours must be 1, 6 or 24")
			return
		}
	}
	filter := a6pool.ChannelStatsFilter{
		AccountID: accountID,
		Window:    time.Duration(windowHours) * time.Hour,
		Model:     strings.TrimSpace(c.Query("model")),
		Sort:      strings.TrimSpace(c.Query("sort")),
		Desc:      strings.TrimSpace(c.Query("order")) != "asc",
	}
	if filter.Sort != "" && !a6pool.IsValidChannelStatsSort(filter.Sort) {
		response.BadRequest(c, "sort must be one of requests, quality_errors, quality_error_rate, error_rate_with_429, stream_aborts, stream_abort_rate")
		return
	}
	switch order := strings.TrimSpace(c.Query("order")); order {
	case "", "asc", "desc":
	default:
		response.BadRequest(c, "order must be asc or desc")
		return
	}
	if raw := strings.TrimSpace(c.Query("min_requests")); raw != "" {
		filter.MinRequests, err = strconv.Atoi(raw)
		if err != nil || filter.MinRequests < 0 {
			response.BadRequest(c, "min_requests must be a non-negative integer")
			return
		}
	}
	switch blacklist := strings.TrimSpace(c.Query("blacklist")); blacklist {
	case "", "all":
	case "only", "exclude":
		filter.Blacklist = blacklist
	default:
		response.BadRequest(c, "blacklist must be all, only or exclude")
		return
	}
	page, pageSize := response.ParsePagination(c)
	if pageSize > 200 {
		pageSize = 200
	}
	items, total, err := h.service.ChannelErrorStats(c.Request.Context(), filter, pageSize, (page-1)*pageSize)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Paginated(c, items, int64(total), page, pageSize)
}

func (h *A6PoolHandler) SyncUpstreamLogs(c *gin.Context) {
	accountID, err := a6ParseQueryInt64(c, "account_id")
	if err != nil || accountID <= 0 {
		response.BadRequest(c, "account_id is required")
		return
	}
	count, err := h.service.SyncUpstreamLogs(c.Request.Context(), accountID)
	if err != nil {
		response.ErrorFrom(c, a6ErrorFrom(err))
		return
	}
	response.Success(c, gin.H{"synced": count})
}

func (h *A6PoolHandler) LogSyncStatus(c *gin.Context) {
	items, err := h.service.LogSyncStatuses(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, items)
}

type a6BlacklistRequest struct {
	AccountID   int64  `json:"account_id" binding:"required,min=1"`
	ChannelID   int64  `json:"channel_id" binding:"required,min=1"`
	ModelName   string `json:"model_name" binding:"required,max=200"`
	ChannelName string `json:"channel_name" binding:"max=200"`
	Reason      string `json:"reason" binding:"max=500"`
	Notes       string `json:"notes" binding:"max=2000"`
}

type a6BlacklistEnabledRequest struct {
	Enabled *bool   `json:"enabled"`
	Reason  *string `json:"reason" binding:"omitempty,max=500"`
	Notes   *string `json:"notes" binding:"omitempty,max=2000"`
}

func (h *A6PoolHandler) ListBlacklist(c *gin.Context) {
	accountID, err := a6ParseQueryInt64(c, "account_id")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if accountID < 0 {
		response.BadRequest(c, "account_id must not be negative")
		return
	}
	items, err := h.service.ListBlacklist(c.Request.Context(), accountID, c.Query("include_disabled") == "1")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, items)
}

func (h *A6PoolHandler) AddBlacklist(c *gin.Context) {
	var req a6BlacklistRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid blacklist entry: "+err.Error())
		return
	}
	req.ModelName = strings.TrimSpace(req.ModelName)
	if req.ModelName == "" {
		response.BadRequest(c, "model_name is required")
		return
	}
	actorID := int64(0)
	if subject, ok := middleware2.GetAuthSubjectFromContext(c); ok {
		actorID = subject.UserID
	}
	item, err := h.service.AddBlacklist(c.Request.Context(), a6pool.BlacklistInput{
		AccountID: req.AccountID, ChannelID: req.ChannelID, ModelName: req.ModelName,
		ChannelName: req.ChannelName, Reason: req.Reason, Notes: req.Notes, CreatedBy: actorID,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, item)
}

func (h *A6PoolHandler) SetBlacklistEnabled(c *gin.Context) {
	id, err := a6ParseIDParam(c, "id")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	var req a6BlacklistEnabledRequest
	if err := c.ShouldBindJSON(&req); err != nil || (req.Enabled == nil && req.Reason == nil && req.Notes == nil) {
		response.BadRequest(c, "enabled, reason or notes is required")
		return
	}
	if err := h.service.Store().UpdateBlacklist(c.Request.Context(), id, req.Enabled, req.Reason, req.Notes); err != nil {
		if errors.Is(err, a6pool.ErrBlacklistNotFound) {
			response.Error(c, 404, "blacklist record not found")
			return
		}
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"id": id, "updated": true})
}
