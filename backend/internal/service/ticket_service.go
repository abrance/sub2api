package service

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
)

const (
	// ticketMaxOpenPerUser 单用户未关闭工单上限。
	ticketMaxOpenPerUser = 10
	// ticketCreateInterval 创建工单的最小间隔。
	ticketCreateInterval  = 60 * time.Second
	ticketCreateKeyPrefix = "ticket:create:"
)

// TicketCreateLimiter 限制单用户创建工单的最小间隔，由 repository 实现。
type TicketCreateLimiter interface {
	AcquireTicketCreate(ctx context.Context, key string, ttl time.Duration) (bool, error)
}

// TicketService 是工单用例入口。所有状态流转都经过 domain.CanTransition。
type TicketService struct {
	repo       TicketRepository
	apiKeyRepo APIKeyRepository
	limiter    TicketCreateLimiter
}

func NewTicketService(repo TicketRepository, apiKeyRepo APIKeyRepository, limiter TicketCreateLimiter) *TicketService {
	return &TicketService{repo: repo, apiKeyRepo: apiKeyRepo, limiter: limiter}
}

// Create 创建工单：先限流（在事务外），再校验入参，最后写工单与首条消息。
func (s *TicketService) Create(ctx context.Context, userID int64, input CreateTicketInput) (*Ticket, error) {
	subject := strings.TrimSpace(input.Subject)
	if subject == "" || utf8.RuneCountInString(subject) > domain.TicketSubjectMaxLen {
		return nil, ErrInvalidTicketSubject
	}

	category := domain.NormalizeTicketCategory(input.Category)
	if !domain.IsValidTicketCategory(category) {
		return nil, ErrInvalidTicketCategory
	}

	body := strings.TrimSpace(input.Content)
	if body == "" || utf8.RuneCountInString(body) > domain.TicketBodyMaxLen {
		return nil, ErrInvalidTicketBody
	}

	apiKeyID, err := s.resolveAPIKeyID(ctx, userID, input.APIKeyID)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	ticket := &Ticket{
		UserID:        userID,
		Subject:       subject,
		Category:      category,
		Status:        TicketStatusOpen,
		APIKeyID:      apiKeyID,
		LastMessageAt: now,
		LastMessageBy: domain.TicketAuthorUser,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	msg := &TicketMessage{
		AuthorType: domain.TicketAuthorUser,
		AuthorID:   userID,
		Body:       body,
		CreatedAt:  now,
	}

	if err := s.checkCreateLimits(ctx, userID); err != nil {
		return nil, err
	}
	if err := s.repo.CreateWithMessage(ctx, ticket, msg); err != nil {
		return nil, err
	}

	return ticket, nil
}

func (s *TicketService) checkCreateLimits(ctx context.Context, userID int64) error {
	count, err := s.repo.CountOpenByUser(ctx, userID)
	if err != nil {
		return err
	}
	if count >= ticketMaxOpenPerUser {
		return ErrTicketQuotaExceeded
	}

	if s.limiter == nil {
		return nil
	}
	ok, err := s.limiter.AcquireTicketCreate(ctx, ticketCreateKey(userID), ticketCreateInterval)
	if err != nil {
		// 缓存不可用时降级放行：限流是防滥用，不应阻塞正常提交。
		return nil
	}
	if !ok {
		return ErrTicketRateLimited
	}
	return nil
}

func ticketCreateKey(userID int64) string {
	return fmt.Sprintf("%s%d", ticketCreateKeyPrefix, userID)
}

func (s *TicketService) resolveAPIKeyID(ctx context.Context, userID int64, apiKeyID *int64) (*int64, error) {
	if apiKeyID == nil {
		return nil, nil
	}
	owned, err := s.apiKeyRepo.VerifyOwnership(ctx, userID, []int64{*apiKeyID})
	if err != nil {
		return nil, err
	}
	if len(owned) == 0 {
		return nil, ErrInvalidTicketReference
	}
	id := *apiKeyID
	return &id, nil
}

// ListForUser 返回当前用户的工单列表。
func (s *TicketService) ListForUser(ctx context.Context, userID int64, params pagination.PaginationParams, filters TicketListFilters) ([]Ticket, *pagination.PaginationResult, error) {
	filters.UserID = userID
	return s.repo.ListByUser(ctx, userID, params, filters)
}

// GetForUser 读取用户视角详情（不含内部备注），并把用户未读归零。
func (s *TicketService) GetForUser(ctx context.Context, userID, ticketID int64) (*TicketDetail, error) {
	if _, err := s.repo.GetForUser(ctx, ticketID, userID); err != nil {
		return nil, err
	}
	detail, err := s.repo.GetDetail(ctx, ticketID, false)
	if err != nil {
		return nil, err
	}
	if err := s.repo.MarkReadByUser(ctx, ticketID, userID); err != nil {
		return nil, err
	}
	detail.Ticket.UserUnreadCount = 0
	return detail, nil
}

// AppendUserMessage 追加用户回复；resolved 工单会被隐式重开。
func (s *TicketService) AppendUserMessage(ctx context.Context, userID, ticketID int64, body string) (*Ticket, error) {
	body = strings.TrimSpace(body)
	if body == "" || utf8.RuneCountInString(body) > domain.TicketBodyMaxLen {
		return nil, ErrInvalidTicketBody
	}

	ticket, err := s.repo.GetForUser(ctx, ticketID, userID)
	if err != nil {
		return nil, err
	}
	if ticket.Status == TicketStatusClosed {
		return nil, ErrTicketClosed
	}

	now := time.Now()
	nextStatus := ticket.Status
	update := TicketUpdate{
		LastMessageAt:   now,
		LastMessageBy:   domain.TicketAuthorUser,
		IncrAdminUnread: true,
	}
	if ticket.Status == TicketStatusResolved {
		if !domain.CanTransition(ticket.Status, TicketStatusOpen) {
			return nil, ErrInvalidTicketTransition
		}
		nextStatus = TicketStatusOpen
		update.ClearResolved = true
	}
	update.Status = nextStatus

	msg := &TicketMessage{
		TicketID:   ticketID,
		AuthorType: domain.TicketAuthorUser,
		AuthorID:   userID,
		Body:       body,
		CreatedAt:  now,
	}
	if _, err := s.repo.ApplyMessage(ctx, ticketID, msg, update); err != nil {
		return nil, err
	}
	return s.repo.GetByID(ctx, ticketID)
}

// CloseByUser 用户确认关闭工单。
func (s *TicketService) CloseByUser(ctx context.Context, userID, ticketID int64) (*Ticket, error) {
	ticket, err := s.repo.GetForUser(ctx, ticketID, userID)
	if err != nil {
		return nil, err
	}
	if !domain.CanTransition(ticket.Status, TicketStatusClosed) {
		if ticket.Status == TicketStatusClosed {
			return nil, ErrTicketClosed
		}
		return nil, ErrInvalidTicketTransition
	}

	now := time.Now()
	update := TicketUpdate{Status: TicketStatusClosed, ClosedAt: &now, LastMessageAt: ticket.LastMessageAt, LastMessageBy: ticket.LastMessageBy}
	if _, err := s.repo.ApplyMessage(ctx, ticketID, nil, update); err != nil {
		return nil, err
	}
	return s.repo.GetByID(ctx, ticketID)
}

// UnreadCount 返回用户所有未关闭工单的未读消息总数，用于侧栏徽标。
func (s *TicketService) UnreadCount(ctx context.Context, userID int64) (int64, error) {
	return s.repo.SumUserUnread(ctx, userID)
}

// ListForAdmin 返回管理端工单列表。
func (s *TicketService) ListForAdmin(ctx context.Context, params pagination.PaginationParams, filters TicketListFilters) ([]Ticket, *pagination.PaginationResult, error) {
	if filters.Status != "" && !domain.IsValidTicketStatus(filters.Status) {
		return nil, nil, ErrTicketInvalidAdminStatus
	}
	if filters.Category != "" && !domain.IsValidTicketCategory(filters.Category) {
		return nil, nil, ErrInvalidTicketCategory
	}
	return s.repo.ListAdmin(ctx, params, filters)
}

// GetForAdmin 读取管理端详情（含内部备注），并把管理员未读归零。
func (s *TicketService) GetForAdmin(ctx context.Context, ticketID int64) (*TicketDetail, error) {
	detail, err := s.repo.GetDetail(ctx, ticketID, true)
	if err != nil {
		return nil, err
	}
	if err := s.repo.MarkReadByAdmin(ctx, ticketID); err != nil {
		return nil, err
	}
	detail.Ticket.AdminUnreadCount = 0
	return detail, nil
}

// AdminAppend 在一次事务内追加消息（可含内部备注）并可选流转状态。
func (s *TicketService) AdminAppend(ctx context.Context, adminID, ticketID int64, input AdminAppendInput) (*Ticket, error) {
	ticket, err := s.repo.GetByID(ctx, ticketID)
	if err != nil {
		return nil, err
	}
	if ticket.Status == TicketStatusClosed {
		return nil, ErrTicketClosed
	}

	var body string
	if input.Body != nil {
		body = strings.TrimSpace(*input.Body)
		if body == "" || utf8.RuneCountInString(body) > domain.TicketBodyMaxLen {
			return nil, ErrInvalidTicketBody
		}
	}
	if body == "" && input.Status == nil {
		return nil, ErrTicketNoChangeRequested
	}

	now := time.Now()
	update := TicketUpdate{Status: ticket.Status}
	if input.Status != nil {
		if !domain.IsValidTicketStatus(*input.Status) {
			return nil, ErrTicketInvalidAdminStatus
		}
		if !domain.CanTransition(ticket.Status, *input.Status) {
			return nil, ErrInvalidTicketTransition
		}
		update.Status = *input.Status
		switch *input.Status {
		case TicketStatusResolved:
			update.ResolvedAt = &now
			update.ResolvedBy = &adminID
		case TicketStatusClosed:
			update.ClosedAt = &now
		}
	}

	var msg *TicketMessage
	if body != "" {
		update.LastMessageAt = now
		update.LastMessageBy = domain.TicketAuthorAdmin
		msg = &TicketMessage{
			TicketID:   ticketID,
			AuthorType: domain.TicketAuthorAdmin,
			AuthorID:   adminID,
			Body:       body,
			IsInternal: input.IsInternal,
			CreatedAt:  now,
		}
		// 内部备注只对管理员侧产生未读；用户永远不会看到它。
		if input.IsInternal {
			update.IncrAdminUnread = true
			update.LastMessageBy = ticket.LastMessageBy
			update.LastMessageAt = ticket.LastMessageAt
		} else {
			update.IncrUserUnread = true
		}
	}

	if _, err := s.repo.ApplyMessage(ctx, ticketID, msg, update); err != nil {
		return nil, err
	}
	return s.repo.GetByID(ctx, ticketID)
}

// UpdateStatus 仅流转状态，不追加消息。
func (s *TicketService) UpdateStatus(ctx context.Context, adminID, ticketID int64, status string) (*Ticket, error) {
	if !domain.IsValidTicketStatus(status) {
		return nil, ErrTicketInvalidAdminStatus
	}
	return s.AdminAppend(ctx, adminID, ticketID, AdminAppendInput{Status: &status})
}

// Stats 返回各状态工单数量，用于管理端侧栏徽标。
func (s *TicketService) Stats(ctx context.Context) (TicketStats, error) {
	return s.repo.CountByStatus(ctx)
}
