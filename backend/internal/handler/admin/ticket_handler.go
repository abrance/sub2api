package admin

import (
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

// TicketHandler handles admin support ticket operations
type TicketHandler struct {
	ticketService *service.TicketService
}

func NewTicketHandler(ticketService *service.TicketService) *TicketHandler {
	return &TicketHandler{ticketService: ticketService}
}

type adminTicketMessageRequest struct {
	Body       *string `json:"body"`
	IsInternal bool    `json:"is_internal"`
	Status     *string `json:"status"`
}

type adminTicketStatusRequest struct {
	Status string `json:"status" binding:"required"`
}

// List GET /admin/tickets
func (h *TicketHandler) List(c *gin.Context) {
	page, pageSize := response.ParsePagination(c)
	params := pagination.PaginationParams{Page: page, PageSize: pageSize, SortOrder: pagination.SortOrderDesc}

	filters := service.TicketListFilters{
		Status:   strings.TrimSpace(c.Query("status")),
		Category: strings.TrimSpace(c.Query("category")),
		Keyword:  strings.TrimSpace(c.Query("keyword")),
	}
	if raw := strings.TrimSpace(c.Query("user_id")); raw != "" {
		userID, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || userID <= 0 {
			response.BadRequest(c, "Invalid user_id")
			return
		}
		filters.UserID = userID
	}

	items, result, err := h.ticketService.ListForAdmin(c.Request.Context(), params, filters)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	response.PaginatedWithResult(c, dto.AdminTicketsFromService(items), &response.PaginationResult{
		Total:    result.Total,
		Page:     result.Page,
		PageSize: result.PageSize,
		Pages:    result.Pages,
	})
}

// Stats GET /admin/tickets/stats
func (h *TicketHandler) Stats(c *gin.Context) {
	stats, err := h.ticketService.Stats(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, dto.AdminTicketStatsFromService(stats))
}

// GetByID GET /admin/tickets/:id
func (h *TicketHandler) GetByID(c *gin.Context) {
	ticketID, ok := parseTicketID(c)
	if !ok {
		return
	}

	detail, err := h.ticketService.GetForAdmin(c.Request.Context(), ticketID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, dto.AdminTicketDetailFromService(detail))
}

// AppendMessage POST /admin/tickets/:id/messages
func (h *TicketHandler) AppendMessage(c *gin.Context) {
	ticketID, ok := parseTicketID(c)
	if !ok {
		return
	}

	adminID, ok := currentAdminID(c)
	if !ok {
		return
	}

	var req adminTicketMessageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}

	ticket, err := h.ticketService.AdminAppend(c.Request.Context(), adminID, ticketID, service.AdminAppendInput{
		Body:       req.Body,
		IsInternal: req.IsInternal,
		Status:     req.Status,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, dto.AdminTicketFromService(ticket))
}

// UpdateStatus PATCH /admin/tickets/:id
func (h *TicketHandler) UpdateStatus(c *gin.Context) {
	ticketID, ok := parseTicketID(c)
	if !ok {
		return
	}

	adminID, ok := currentAdminID(c)
	if !ok {
		return
	}

	var req adminTicketStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}

	ticket, err := h.ticketService.UpdateStatus(c.Request.Context(), adminID, ticketID, strings.TrimSpace(req.Status))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, dto.AdminTicketFromService(ticket))
}

func parseTicketID(c *gin.Context) (int64, bool) {
	ticketID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || ticketID <= 0 {
		response.BadRequest(c, "Invalid ticket ID")
		return 0, false
	}
	return ticketID, true
}

func currentAdminID(c *gin.Context) (int64, bool) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "Admin not found in context")
		return 0, false
	}
	return subject.UserID, true
}
