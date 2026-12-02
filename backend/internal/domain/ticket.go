package domain

import (
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	TicketStatusOpen       = "open"
	TicketStatusProcessing = "processing"
	TicketStatusResolved   = "resolved"
	TicketStatusClosed     = "closed"
)

const (
	TicketCategoryRecharge = "recharge"
	TicketCategoryQuota    = "quota"
	TicketCategoryAPIKey   = "api_key"
	TicketCategoryAPIError = "api_error"
	TicketCategoryOther    = "other"
)

const (
	TicketAuthorUser  = "user"
	TicketAuthorAdmin = "admin"
)

// TicketSubjectMaxLen / TicketBodyMaxLen 与迁移中 subject VARCHAR(200) 对齐；正文上限为业务约束。
const (
	TicketSubjectMaxLen = 200
	TicketBodyMaxLen    = 10000
)

var (
	ErrTicketNotFound           = infraerrors.NotFound("TICKET_NOT_FOUND", "ticket not found")
	ErrTicketClosed             = infraerrors.Conflict("TICKET_CLOSED", "ticket is closed")
	ErrInvalidTicketTransition  = infraerrors.Conflict("INVALID_TICKET_TRANSITION", "invalid ticket status transition")
	ErrTicketQuotaExceeded      = infraerrors.TooManyRequests("TICKET_QUOTA_EXCEEDED", "too many open tickets")
	ErrTicketRateLimited        = infraerrors.TooManyRequests("TICKET_RATE_LIMITED", "ticket creation rate limited")
	ErrInvalidTicketCategory    = infraerrors.BadRequest("INVALID_TICKET_CATEGORY", "invalid ticket category")
	ErrInvalidTicketReference   = infraerrors.BadRequest("INVALID_API_KEY_REFERENCE", "api key does not belong to user")
	ErrInvalidTicketBody        = infraerrors.BadRequest("INVALID_TICKET_BODY", "ticket body is empty or too long")
	ErrInvalidTicketSubject     = infraerrors.BadRequest("INVALID_TICKET_SUBJECT", "ticket subject is empty or too long")
	ErrTicketNoChangeRequested  = infraerrors.BadRequest("TICKET_NO_CHANGE_REQUESTED", "no message body or status provided")
	ErrTicketInvalidAdminStatus = infraerrors.BadRequest("TICKET_INVALID_ADMIN_STATUS", "invalid admin target status")
)

// ticketTransitions 是状态机的唯一事实来源，service 层不得绕开它直接赋值状态。
var ticketTransitions = map[string]map[string]bool{
	TicketStatusOpen: {
		TicketStatusProcessing: true,
		TicketStatusResolved:   true,
		TicketStatusClosed:     true,
	},
	TicketStatusProcessing: {
		TicketStatusResolved: true,
		TicketStatusClosed:   true,
	},
	TicketStatusResolved: {
		TicketStatusOpen:   true, // 用户回复自动重开
		TicketStatusClosed: true,
	},
	TicketStatusClosed: {},
}

var ticketCategories = map[string]bool{
	TicketCategoryRecharge: true,
	TicketCategoryQuota:    true,
	TicketCategoryAPIKey:   true,
	TicketCategoryAPIError: true,
	TicketCategoryOther:    true,
}

// CanTransition 判断工单状态是否允许从 from 流转到 to。closed 是终态。
func CanTransition(from, to string) bool {
	allowed, ok := ticketTransitions[from]
	if !ok {
		return false
	}
	return allowed[to]
}

// IsValidTicketCategory 校验分类枚举；空字符串由调用方先补默认值。
func IsValidTicketCategory(category string) bool {
	return ticketCategories[category]
}

// IsValidTicketStatus 校验状态枚举。
func IsValidTicketStatus(status string) bool {
	_, ok := ticketTransitions[status]
	return ok
}

// NormalizeTicketCategory 空值回落为 other，其余原样返回交给校验。
func NormalizeTicketCategory(category string) string {
	category = strings.TrimSpace(category)
	if category == "" {
		return TicketCategoryOther
	}
	return category
}
