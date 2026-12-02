package service

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
)

// Ticket 是工单主体。消息单独存放，避免用户二次追问时字段膨胀。
type Ticket struct {
	ID               int64
	UserID           int64
	Subject          string
	Category         string
	Status           string
	APIKeyID         *int64
	UserUnreadCount  int
	AdminUnreadCount int
	LastMessageAt    time.Time
	LastMessageBy    string
	ResolvedAt       *time.Time
	ResolvedBy       *int64
	ClosedAt         *time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time

	// 列表查询一次性 JOIN 出的展示字段，避免循环内查询。
	Username   string
	Email      string
	APIKeyName string
}

type TicketMessage struct {
	ID         int64
	TicketID   int64
	AuthorType string
	AuthorID   int64
	Body       string
	IsInternal bool
	CreatedAt  time.Time
}

// TicketDetail 是工单 + 完整消息流。
type TicketDetail struct {
	Ticket   Ticket
	Messages []TicketMessage
}

type TicketListFilters struct {
	Status   string
	Category string
	UserID   int64
	Keyword  string
}

type TicketStats struct {
	Open       int64
	Processing int64
	Resolved   int64
	Closed     int64
	Total      int64
}

type CreateTicketInput struct {
	Subject  string
	Category string
	Content  string
	APIKeyID *int64
}

// AdminAppendInput 合并「回复」与「状态流转」，一次事务完成，避免中间态。
type AdminAppendInput struct {
	Body       *string
	IsInternal bool
	Status     *string
}

// TicketRepository 是工单持久化端口。
//
// 消息写入只暴露 AppendMessage，且要求调用方传入事务，保证「消息 + 未读计数 + last_message_at」
// 原子提交；不提供裸 Create，防止绕过计数器的写入路径。
type TicketRepository interface {
	CreateWithMessage(ctx context.Context, t *Ticket, msg *TicketMessage) error
	GetByID(ctx context.Context, id int64) (*Ticket, error)
	GetForUser(ctx context.Context, id, userID int64) (*Ticket, error)
	GetDetail(ctx context.Context, id int64, includeInternal bool) (*TicketDetail, error)
	ListByUser(ctx context.Context, userID int64, params pagination.PaginationParams, filters TicketListFilters) ([]Ticket, *pagination.PaginationResult, error)
	ListAdmin(ctx context.Context, params pagination.PaginationParams, filters TicketListFilters) ([]Ticket, *pagination.PaginationResult, error)
	CountByStatus(ctx context.Context) (TicketStats, error)
	CountOpenByUser(ctx context.Context, userID int64) (int64, error)
	SumUserUnread(ctx context.Context, userID int64) (int64, error)

	// ApplyMessage 在同一事务内写入消息、更新工单派生字段，并返回更新后的工单。
	ApplyMessage(ctx context.Context, id int64, msg *TicketMessage, update TicketUpdate) (*Ticket, error)
	// MarkReadByUser / MarkReadByAdmin 将对应未读计数归零。
	MarkReadByUser(ctx context.Context, id, userID int64) error
	MarkReadByAdmin(ctx context.Context, id int64) error
}

// TicketUpdate 描述一次状态流转对工单派生字段的影响，零值字段表示不变。
type TicketUpdate struct {
	Status          string
	ResolvedAt      *time.Time
	ResolvedBy      *int64
	ClearResolved   bool
	ClosedAt        *time.Time
	LastMessageAt   time.Time
	LastMessageBy   string
	IncrUserUnread  bool
	IncrAdminUnread bool
}

// domain 常量在本包内直接复用，避免多处重复定义。
const (
	TicketStatusOpen       = domain.TicketStatusOpen
	TicketStatusProcessing = domain.TicketStatusProcessing
	TicketStatusResolved   = domain.TicketStatusResolved
	TicketStatusClosed     = domain.TicketStatusClosed
)

var (
	ErrTicketNotFound           = domain.ErrTicketNotFound
	ErrTicketClosed             = domain.ErrTicketClosed
	ErrInvalidTicketTransition  = domain.ErrInvalidTicketTransition
	ErrTicketQuotaExceeded      = domain.ErrTicketQuotaExceeded
	ErrTicketRateLimited        = domain.ErrTicketRateLimited
	ErrInvalidTicketCategory    = domain.ErrInvalidTicketCategory
	ErrInvalidTicketReference   = domain.ErrInvalidTicketReference
	ErrInvalidTicketBody        = domain.ErrInvalidTicketBody
	ErrInvalidTicketSubject     = domain.ErrInvalidTicketSubject
	ErrTicketNoChangeRequested  = domain.ErrTicketNoChangeRequested
	ErrTicketInvalidAdminStatus = domain.ErrTicketInvalidAdminStatus
)
