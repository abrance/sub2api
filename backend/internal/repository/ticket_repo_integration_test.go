//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// ticketIntegrationFixture 建一个用户 + 一个 API Key + 一个工单，测试结束按外键顺序清理。
type ticketIntegrationFixture struct {
	userID  int64
	keyID   int64
	ticket  *service.Ticket
	cleanup func()
}

func newTicketFixture(t *testing.T) *ticketIntegrationFixture {
	t.Helper()
	ctx := context.Background()
	client := testEntClient(t)

	user, err := client.User.Create().
		SetUsername("ticket-user").
		SetEmail("ticket-" + time.Now().Format("150405.000000000") + "@example.com").
		SetPasswordHash("test").
		Save(ctx)
	require.NoError(t, err)

	key, err := client.APIKey.Create().
		SetUserID(user.ID).
		SetName("ticket-key").
		SetKey("sk-ticket-" + time.Now().Format("150405.000000000")).
		Save(ctx)
	require.NoError(t, err)

	now := time.Now().UTC().Truncate(time.Microsecond)
	ticket := &service.Ticket{
		UserID:        user.ID,
		Subject:       "integration " + time.Now().Format("150405.000000000"),
		Category:      domain.TicketCategoryOther,
		Status:        domain.TicketStatusOpen,
		APIKeyID:      &key.ID,
		LastMessageAt: now,
		LastMessageBy: domain.TicketAuthorUser,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	msg := &service.TicketMessage{
		AuthorType: domain.TicketAuthorUser,
		AuthorID:   user.ID,
		Body:       "first message",
		CreatedAt:  now,
	}

	repo := NewTicketRepository(client)
	require.NoError(t, repo.CreateWithMessage(ctx, ticket, msg))

	fx := &ticketIntegrationFixture{userID: user.ID, keyID: key.ID, ticket: ticket}
	fx.cleanup = func() {
		bg := context.Background()
		_, err := integrationDB.ExecContext(bg, `DELETE FROM tickets WHERE user_id=$1`, user.ID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(bg, `DELETE FROM api_keys WHERE id=$1`, key.ID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(bg, `DELETE FROM users WHERE id=$1`, user.ID)
		require.NoError(t, err)
	}
	t.Cleanup(fx.cleanup)
	return fx
}

func TestTicketRepository_CreateWithMessageSeedsAdminUnread(t *testing.T) {
	fx := newTicketFixture(t)
	ctx := context.Background()

	got, err := NewTicketRepository(testEntClient(t)).GetByID(ctx, fx.ticket.ID)
	require.NoError(t, err)
	require.Equal(t, 1, got.AdminUnreadCount)
	require.Equal(t, 0, got.UserUnreadCount)

	detail, err := NewTicketRepository(testEntClient(t)).GetDetail(ctx, fx.ticket.ID, true)
	require.NoError(t, err)
	require.Len(t, detail.Messages, 1)
	require.Equal(t, "first message", detail.Messages[0].Body)
}

func TestTicketRepository_DeletingTicketCascadesMessages(t *testing.T) {
	fx := newTicketFixture(t)
	ctx := context.Background()

	_, err := NewTicketRepository(testEntClient(t)).ApplyMessage(ctx, fx.ticket.ID, &service.TicketMessage{
		AuthorType: domain.TicketAuthorAdmin,
		AuthorID:   1,
		Body:       "reply",
		CreatedAt:  time.Now(),
	}, service.TicketUpdate{
		Status:        domain.TicketStatusProcessing,
		LastMessageAt: time.Now(),
		LastMessageBy: domain.TicketAuthorAdmin,
	})
	require.NoError(t, err)

	_, err = integrationDB.ExecContext(ctx, `DELETE FROM tickets WHERE id=$1`, fx.ticket.ID)
	require.NoError(t, err)

	var count int
	require.NoError(t, integrationDB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM ticket_messages WHERE ticket_id=$1`, fx.ticket.ID).Scan(&count))
	require.Zero(t, count, "ticket_messages must cascade with the ticket")
}

func TestTicketRepository_DeletingUserCascadesTickets(t *testing.T) {
	fx := newTicketFixture(t)
	ctx := context.Background()

	// api_keys 先删，避免 key 的 RESTRICT 挡住用户删除，只验证 tickets 的级联。
	_, err := integrationDB.ExecContext(ctx, `DELETE FROM api_keys WHERE id=$1`, fx.keyID)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `DELETE FROM users WHERE id=$1`, fx.userID)
	require.NoError(t, err)

	var count int
	require.NoError(t, integrationDB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM tickets WHERE id=$1`, fx.ticket.ID).Scan(&count))
	require.Zero(t, count, "tickets must cascade with the user")
}

func TestTicketRepository_DeletingAPIKeySetsTicketReferenceNull(t *testing.T) {
	fx := newTicketFixture(t)
	ctx := context.Background()

	require.NoError(t, func() error {
		_, err := integrationDB.ExecContext(ctx, `DELETE FROM api_keys WHERE id=$1`, fx.keyID)
		return err
	}())

	got, err := NewTicketRepository(testEntClient(t)).GetByID(ctx, fx.ticket.ID)
	require.NoError(t, err)
	require.Nil(t, got.APIKeyID, "api_key_id must be SET NULL, not cascade the ticket")
}

func TestTicketRepository_ListAdminJoinsUserAndKey(t *testing.T) {
	fx := newTicketFixture(t)
	ctx := context.Background()

	items, result, err := NewTicketRepository(testEntClient(t)).ListAdmin(ctx, pagination.PaginationParams{Page: 1, PageSize: 10}, service.TicketListFilters{
		UserID: fx.userID,
	})
	require.NoError(t, err)
	require.EqualValues(t, 1, result.Total)
	require.Len(t, items, 1)
	require.NotEmpty(t, items[0].Username, "admin list must join the username")
	require.Equal(t, "ticket-key", items[0].APIKeyName, "admin list must join the key name")
}
