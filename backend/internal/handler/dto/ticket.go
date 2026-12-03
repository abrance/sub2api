package dto

import (
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// TicketMessage 用户端消息：不含 is_internal（用户永远看不到内部备注）。
type TicketMessage struct {
	ID         int64     `json:"id"`
	AuthorType string    `json:"author_type"`
	Body       string    `json:"body"`
	CreatedAt  time.Time `json:"created_at"`
}

// UserTicket 用户端工单：不含 admin_unread_count 与 resolved_by。
type UserTicket struct {
	ID              int64      `json:"id"`
	Subject         string     `json:"subject"`
	Category        string     `json:"category"`
	Status          string     `json:"status"`
	APIKeyID        *int64     `json:"api_key_id,omitempty"`
	UserUnreadCount int        `json:"user_unread_count"`
	LastMessageAt   time.Time  `json:"last_message_at"`
	LastMessageBy   string     `json:"last_message_by"`
	ResolvedAt      *time.Time `json:"resolved_at,omitempty"`
	ClosedAt        *time.Time `json:"closed_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
}

type UserTicketDetail struct {
	Ticket   UserTicket      `json:"ticket"`
	Messages []TicketMessage `json:"messages"`
}

func UserTicketFromService(t *service.Ticket) *UserTicket {
	if t == nil {
		return nil
	}
	return &UserTicket{
		ID:              t.ID,
		Subject:         t.Subject,
		Category:        t.Category,
		Status:          t.Status,
		APIKeyID:        t.APIKeyID,
		UserUnreadCount: t.UserUnreadCount,
		LastMessageAt:   t.LastMessageAt,
		LastMessageBy:   t.LastMessageBy,
		ResolvedAt:      t.ResolvedAt,
		ClosedAt:        t.ClosedAt,
		CreatedAt:       t.CreatedAt,
	}
}

func UserTicketsFromService(items []service.Ticket) []UserTicket {
	out := make([]UserTicket, 0, len(items))
	for i := range items {
		if v := UserTicketFromService(&items[i]); v != nil {
			out = append(out, *v)
		}
	}
	return out
}

func UserTicketDetailFromService(d *service.TicketDetail) *UserTicketDetail {
	if d == nil {
		return nil
	}
	msgs := make([]TicketMessage, 0, len(d.Messages))
	for i := range d.Messages {
		m := d.Messages[i]
		msgs = append(msgs, TicketMessage{
			ID:         m.ID,
			AuthorType: m.AuthorType,
			Body:       m.Body,
			CreatedAt:  m.CreatedAt,
		})
	}
	return &UserTicketDetail{Ticket: *UserTicketFromService(&d.Ticket), Messages: msgs}
}

// AdminTicketMessage 管理端消息：含 is_internal。
type AdminTicketMessage struct {
	ID         int64     `json:"id"`
	AuthorType string    `json:"author_type"`
	AuthorID   int64     `json:"author_id"`
	Body       string    `json:"body"`
	IsInternal bool      `json:"is_internal"`
	CreatedAt  time.Time `json:"created_at"`
}

// AdminTicket 管理端工单：含用户信息、密钥名与管理员未读。
type AdminTicket struct {
	ID               int64      `json:"id"`
	UserID           int64      `json:"user_id"`
	Username         string     `json:"username"`
	Email            string     `json:"email"`
	Subject          string     `json:"subject"`
	Category         string     `json:"category"`
	Status           string     `json:"status"`
	APIKeyID         *int64     `json:"api_key_id,omitempty"`
	APIKeyName       string     `json:"api_key_name,omitempty"`
	UserUnreadCount  int        `json:"user_unread_count"`
	AdminUnreadCount int        `json:"admin_unread_count"`
	LastMessageAt    time.Time  `json:"last_message_at"`
	LastMessageBy    string     `json:"last_message_by"`
	ResolvedAt       *time.Time `json:"resolved_at,omitempty"`
	ResolvedBy       *int64     `json:"resolved_by,omitempty"`
	ClosedAt         *time.Time `json:"closed_at,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
}

type AdminTicketDetail struct {
	Ticket   AdminTicket          `json:"ticket"`
	Messages []AdminTicketMessage `json:"messages"`
}

type AdminTicketStats struct {
	Open       int64 `json:"open"`
	Processing int64 `json:"processing"`
	Resolved   int64 `json:"resolved"`
	Closed     int64 `json:"closed"`
	Total      int64 `json:"total"`
}

func AdminTicketFromService(t *service.Ticket) *AdminTicket {
	if t == nil {
		return nil
	}
	return &AdminTicket{
		ID:               t.ID,
		UserID:           t.UserID,
		Username:         t.Username,
		Email:            t.Email,
		Subject:          t.Subject,
		Category:         t.Category,
		Status:           t.Status,
		APIKeyID:         t.APIKeyID,
		APIKeyName:       t.APIKeyName,
		UserUnreadCount:  t.UserUnreadCount,
		AdminUnreadCount: t.AdminUnreadCount,
		LastMessageAt:    t.LastMessageAt,
		LastMessageBy:    t.LastMessageBy,
		ResolvedAt:       t.ResolvedAt,
		ResolvedBy:       t.ResolvedBy,
		ClosedAt:         t.ClosedAt,
		CreatedAt:        t.CreatedAt,
	}
}

func AdminTicketsFromService(items []service.Ticket) []AdminTicket {
	out := make([]AdminTicket, 0, len(items))
	for i := range items {
		if v := AdminTicketFromService(&items[i]); v != nil {
			out = append(out, *v)
		}
	}
	return out
}

func AdminTicketDetailFromService(d *service.TicketDetail) *AdminTicketDetail {
	if d == nil {
		return nil
	}
	msgs := make([]AdminTicketMessage, 0, len(d.Messages))
	for i := range d.Messages {
		m := d.Messages[i]
		msgs = append(msgs, AdminTicketMessage{
			ID:         m.ID,
			AuthorType: m.AuthorType,
			AuthorID:   m.AuthorID,
			Body:       m.Body,
			IsInternal: m.IsInternal,
			CreatedAt:  m.CreatedAt,
		})
	}
	return &AdminTicketDetail{Ticket: *AdminTicketFromService(&d.Ticket), Messages: msgs}
}

func AdminTicketStatsFromService(s service.TicketStats) AdminTicketStats {
	return AdminTicketStats{
		Open:       s.Open,
		Processing: s.Processing,
		Resolved:   s.Resolved,
		Closed:     s.Closed,
		Total:      s.Total,
	}
}
