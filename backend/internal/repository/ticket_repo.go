package repository

import (
	"context"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/apikey"
	"github.com/Wei-Shaw/sub2api/ent/ticket"
	"github.com/Wei-Shaw/sub2api/ent/ticketmessage"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

type ticketRepository struct {
	client *dbent.Client
}

func NewTicketRepository(client *dbent.Client) service.TicketRepository {
	return &ticketRepository{client: client}
}

// CreateWithMessage 在同一事务内写工单与首条消息，并把工单未读计数设为 1。
func (r *ticketRepository) CreateWithMessage(ctx context.Context, t *service.Ticket, msg *service.TicketMessage) error {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	builder := tx.Ticket.Create().
		SetUserID(t.UserID).
		SetSubject(t.Subject).
		SetCategory(t.Category).
		SetStatus(t.Status).
		SetLastMessageAt(t.LastMessageAt).
		SetLastMessageBy(t.LastMessageBy).
		SetAdminUnreadCount(1)
	if t.APIKeyID != nil {
		builder.SetAPIKeyID(*t.APIKeyID)
	}

	created, err := builder.Save(ctx)
	if err != nil {
		return err
	}

	if _, err := tx.TicketMessage.Create().
		SetTicketID(created.ID).
		SetAuthorType(msg.AuthorType).
		SetAuthorID(msg.AuthorID).
		SetBody(msg.Body).
		SetCreatedAt(msg.CreatedAt).
		Save(ctx); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return err
	}

	t.ID = created.ID
	t.CreatedAt = created.CreatedAt
	t.UpdatedAt = created.UpdatedAt
	t.AdminUnreadCount = created.AdminUnreadCount
	msg.TicketID = created.ID
	msg.ID = 0
	return nil
}

func (r *ticketRepository) GetByID(ctx context.Context, id int64) (*service.Ticket, error) {
	m, err := clientFromContext(ctx, r.client).Ticket.Query().
		Where(ticket.IDEQ(id)).
		Only(ctx)
	if err != nil {
		return nil, translatePersistenceError(err, service.ErrTicketNotFound, nil)
	}
	t := ticketEntityToService(m)
	return &t, nil
}

func (r *ticketRepository) GetForUser(ctx context.Context, id, userID int64) (*service.Ticket, error) {
	m, err := clientFromContext(ctx, r.client).Ticket.Query().
		Where(ticket.IDEQ(id), ticket.UserIDEQ(userID)).
		Only(ctx)
	if err != nil {
		return nil, translatePersistenceError(err, service.ErrTicketNotFound, nil)
	}
	t := ticketEntityToService(m)
	return &t, nil
}

func (r *ticketRepository) GetDetail(ctx context.Context, id int64, includeInternal bool) (*service.TicketDetail, error) {
	m, err := clientFromContext(ctx, r.client).Ticket.Query().
		Where(ticket.IDEQ(id)).
		Only(ctx)
	if err != nil {
		return nil, translatePersistenceError(err, service.ErrTicketNotFound, nil)
	}

	q := clientFromContext(ctx, r.client).TicketMessage.Query().
		Where(ticketmessage.TicketIDEQ(id))
	if !includeInternal {
		q = q.Where(ticketmessage.IsInternalEQ(false))
	}
	msgs, err := q.Order(dbent.Asc(ticketmessage.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}

	out := &service.TicketDetail{Ticket: ticketEntityToService(m), Messages: make([]service.TicketMessage, 0, len(msgs))}
	for i := range msgs {
		out.Messages = append(out.Messages, ticketMessageEntityToService(msgs[i]))
	}
	return out, nil
}

func (r *ticketRepository) ListByUser(
	ctx context.Context,
	userID int64,
	params pagination.PaginationParams,
	filters service.TicketListFilters,
) ([]service.Ticket, *pagination.PaginationResult, error) {
	q := clientFromContext(ctx, r.client).Ticket.Query().
		Where(ticket.UserIDEQ(userID))
	q = applyTicketFilters(q, filters)

	total, err := q.Count(ctx)
	if err != nil {
		return nil, nil, err
	}

	items, err := q.
		Order(dbent.Desc(ticket.FieldLastMessageAt), dbent.Desc(ticket.FieldID)).
		Offset(params.Offset()).
		Limit(params.Limit()).
		All(ctx)
	if err != nil {
		return nil, nil, err
	}

	return ticketEntitiesToService(items), paginationResultFromTotal(int64(total), params), nil
}

// ListAdmin 一次性 JOIN 用户与密钥名称，避免列表 N+1。
func (r *ticketRepository) ListAdmin(
	ctx context.Context,
	params pagination.PaginationParams,
	filters service.TicketListFilters,
) ([]service.Ticket, *pagination.PaginationResult, error) {
	client := clientFromContext(ctx, r.client)
	q := client.Ticket.Query().WithUser()
	q = applyTicketFilters(q, filters)

	total, err := q.Count(ctx)
	if err != nil {
		return nil, nil, err
	}

	items, err := q.
		Order(dbent.Desc(ticket.FieldLastMessageAt), dbent.Desc(ticket.FieldID)).
		Offset(params.Offset()).
		Limit(params.Limit()).
		All(ctx)
	if err != nil {
		return nil, nil, err
	}

	apiKeyIDs := make([]int64, 0, len(items))
	for _, m := range items {
		if m.APIKeyID != nil {
			apiKeyIDs = append(apiKeyIDs, *m.APIKeyID)
		}
	}
	keyNames, err := apiKeyNamesByID(ctx, client, apiKeyIDs)
	if err != nil {
		return nil, nil, err
	}

	out := make([]service.Ticket, 0, len(items))
	for _, m := range items {
		t := ticketEntityToService(m)
		if u, uerr := m.Edges.UserOrErr(); uerr == nil && u != nil {
			t.Username = u.Username
			t.Email = u.Email
		}
		if m.APIKeyID != nil {
			t.APIKeyName = keyNames[*m.APIKeyID]
		}
		out = append(out, t)
	}
	return out, paginationResultFromTotal(int64(total), params), nil
}

// apiKeyNamesByID 用一次 IN 查询取回密钥名，避免列表循环内查询。
func apiKeyNamesByID(ctx context.Context, client *dbent.Client, ids []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := client.APIKey.Query().
		Where(apikey.IDIn(ids...)).
		Select(apikey.FieldID, apikey.FieldName).
		All(ctx)
	if err != nil {
		return nil, err
	}
	for _, k := range rows {
		out[k.ID] = k.Name
	}
	return out, nil
}

func applyTicketFilters(q *dbent.TicketQuery, filters service.TicketListFilters) *dbent.TicketQuery {
	if filters.Status != "" {
		q = q.Where(ticket.StatusEQ(filters.Status))
	}
	if filters.Category != "" {
		q = q.Where(ticket.CategoryEQ(filters.Category))
	}
	if filters.UserID > 0 {
		q = q.Where(ticket.UserIDEQ(filters.UserID))
	}
	if filters.Keyword != "" {
		q = q.Where(ticket.SubjectContainsFold(filters.Keyword))
	}
	return q
}

// CountByStatus 走 status 索引做条件聚合，不扫消息表。
func (r *ticketRepository) CountByStatus(ctx context.Context) (service.TicketStats, error) {
	var rows []struct {
		Status string `json:"status"`
		Count  int64  `json:"count"`
	}
	err := clientFromContext(ctx, r.client).Ticket.Query().
		GroupBy(ticket.FieldStatus).
		Aggregate(dbent.Count()).
		Scan(ctx, &rows)
	if err != nil {
		return service.TicketStats{}, err
	}

	var stats service.TicketStats
	for _, row := range rows {
		switch row.Status {
		case service.TicketStatusOpen:
			stats.Open = row.Count
		case service.TicketStatusProcessing:
			stats.Processing = row.Count
		case service.TicketStatusResolved:
			stats.Resolved = row.Count
		case service.TicketStatusClosed:
			stats.Closed = row.Count
		}
		stats.Total += row.Count
	}
	return stats, nil
}

func (r *ticketRepository) CountOpenByUser(ctx context.Context, userID int64) (int64, error) {
	n, err := clientFromContext(ctx, r.client).Ticket.Query().
		Where(ticket.UserIDEQ(userID), ticket.StatusNEQ(service.TicketStatusClosed)).
		Count(ctx)
	return int64(n), err
}

func (r *ticketRepository) SumUserUnread(ctx context.Context, userID int64) (int64, error) {
	var rows []struct {
		Sum int64 `json:"sum"`
	}
	err := clientFromContext(ctx, r.client).Ticket.Query().
		Where(ticket.UserIDEQ(userID), ticket.StatusNEQ(service.TicketStatusClosed)).
		Aggregate(dbent.Sum(ticket.FieldUserUnreadCount)).
		Scan(ctx, &rows)
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil
	}
	return rows[0].Sum, nil
}

// ApplyMessage 在同一事务内插入消息（可为 nil）并更新工单派生字段。
func (r *ticketRepository) ApplyMessage(
	ctx context.Context,
	id int64,
	msg *service.TicketMessage,
	update service.TicketUpdate,
) (*service.Ticket, error) {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if msg != nil {
		if _, err := tx.TicketMessage.Create().
			SetTicketID(id).
			SetAuthorType(msg.AuthorType).
			SetAuthorID(msg.AuthorID).
			SetBody(msg.Body).
			SetIsInternal(msg.IsInternal).
			SetCreatedAt(msg.CreatedAt).
			Save(ctx); err != nil {
			return nil, err
		}
	}

	builder := tx.Ticket.UpdateOneID(id).SetStatus(update.Status)
	if !update.LastMessageAt.IsZero() {
		builder.SetLastMessageAt(update.LastMessageAt)
	}
	if update.LastMessageBy != "" {
		builder.SetLastMessageBy(update.LastMessageBy)
	}
	if update.ResolvedAt != nil {
		builder.SetResolvedAt(*update.ResolvedAt)
	} else if update.ClearResolved || (msg != nil && msg.AuthorType == "user") {
		builder.ClearResolvedAt()
	}
	if update.ResolvedBy != nil {
		builder.SetResolvedBy(*update.ResolvedBy)
	} else if update.ClearResolved || (msg != nil && msg.AuthorType == "user") {
		builder.ClearResolvedBy()
	}
	if update.ClosedAt != nil {
		builder.SetClosedAt(*update.ClosedAt)
	}
	if update.IncrUserUnread {
		builder.AddUserUnreadCount(1)
	}
	if update.IncrAdminUnread {
		builder.AddAdminUnreadCount(1)
	}

	updated, err := builder.Save(ctx)
	if err != nil {
		return nil, translatePersistenceError(err, service.ErrTicketNotFound, nil)
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	t := ticketEntityToService(updated)
	return &t, nil
}

func (r *ticketRepository) MarkReadByUser(ctx context.Context, id, userID int64) error {
	_, err := clientFromContext(ctx, r.client).Ticket.Update().
		Where(ticket.IDEQ(id), ticket.UserIDEQ(userID)).
		SetUserUnreadCount(0).
		Save(ctx)
	return err
}

func (r *ticketRepository) MarkReadByAdmin(ctx context.Context, id int64) error {
	_, err := clientFromContext(ctx, r.client).Ticket.UpdateOneID(id).
		SetAdminUnreadCount(0).
		Save(ctx)
	return err
}

func ticketEntityToService(m *dbent.Ticket) service.Ticket {
	return service.Ticket{
		ID:               m.ID,
		UserID:           m.UserID,
		Subject:          m.Subject,
		Category:         m.Category,
		Status:           m.Status,
		APIKeyID:         m.APIKeyID,
		UserUnreadCount:  m.UserUnreadCount,
		AdminUnreadCount: m.AdminUnreadCount,
		LastMessageAt:    m.LastMessageAt,
		LastMessageBy:    m.LastMessageBy,
		ResolvedAt:       m.ResolvedAt,
		ResolvedBy:       m.ResolvedBy,
		ClosedAt:         m.ClosedAt,
		CreatedAt:        m.CreatedAt,
		UpdatedAt:        m.UpdatedAt,
	}
}

func ticketMessageEntityToService(m *dbent.TicketMessage) service.TicketMessage {
	return service.TicketMessage{
		ID:         m.ID,
		TicketID:   m.TicketID,
		AuthorType: m.AuthorType,
		AuthorID:   m.AuthorID,
		Body:       m.Body,
		IsInternal: m.IsInternal,
		CreatedAt:  m.CreatedAt,
	}
}

func ticketEntitiesToService(models []*dbent.Ticket) []service.Ticket {
	out := make([]service.Ticket, 0, len(models))
	for _, m := range models {
		out = append(out, ticketEntityToService(m))
	}
	return out
}
