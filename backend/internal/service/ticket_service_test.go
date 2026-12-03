//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
)

// fakeTicketRepo 只在内存里保存工单与消息，够验证 service 的分支；持久化语义由集成测试覆盖。
type fakeTicketRepo struct {
	tickets  map[int64]*Ticket
	messages map[int64][]TicketMessage
	nextID   int64
	// openCount 覆盖 CountOpenByUser 的返回值，便于构造配额边界。
	openCount int64
	lastMsg   *TicketMessage
	lastUpd   *TicketUpdate
}

func newFakeTicketRepo() *fakeTicketRepo {
	return &fakeTicketRepo{tickets: map[int64]*Ticket{}, messages: map[int64][]TicketMessage{}, nextID: 1}
}

func (f *fakeTicketRepo) CreateWithMessage(_ context.Context, t *Ticket, msg *TicketMessage) error {
	t.ID = f.nextID
	f.nextID++
	cp := *t
	f.tickets[t.ID] = &cp
	msg.TicketID = t.ID
	f.messages[t.ID] = append(f.messages[t.ID], *msg)
	return nil
}

func (f *fakeTicketRepo) GetByID(_ context.Context, id int64) (*Ticket, error) {
	t, ok := f.tickets[id]
	if !ok {
		return nil, ErrTicketNotFound
	}
	cp := *t
	return &cp, nil
}

func (f *fakeTicketRepo) GetForUser(ctx context.Context, id, userID int64) (*Ticket, error) {
	t, err := f.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	// 非本人工单一律 404，避免泄露工单是否存在。
	if t.UserID != userID {
		return nil, ErrTicketNotFound
	}
	return t, nil
}

func (f *fakeTicketRepo) GetDetail(_ context.Context, id int64, includeInternal bool) (*TicketDetail, error) {
	t, ok := f.tickets[id]
	if !ok {
		return nil, ErrTicketNotFound
	}
	detail := &TicketDetail{Ticket: *t}
	for _, m := range f.messages[id] {
		if m.IsInternal && !includeInternal {
			continue
		}
		detail.Messages = append(detail.Messages, m)
	}
	return detail, nil
}

func (f *fakeTicketRepo) ListByUser(context.Context, int64, pagination.PaginationParams, TicketListFilters) ([]Ticket, *pagination.PaginationResult, error) {
	return nil, &pagination.PaginationResult{}, nil
}

func (f *fakeTicketRepo) ListAdmin(context.Context, pagination.PaginationParams, TicketListFilters) ([]Ticket, *pagination.PaginationResult, error) {
	return nil, &pagination.PaginationResult{}, nil
}

func (f *fakeTicketRepo) CountByStatus(context.Context) (TicketStats, error) {
	return TicketStats{}, nil
}

func (f *fakeTicketRepo) CountOpenByUser(context.Context, int64) (int64, error) {
	return f.openCount, nil
}

func (f *fakeTicketRepo) SumUserUnread(context.Context, int64) (int64, error) {
	return 0, nil
}

func (f *fakeTicketRepo) ApplyMessage(_ context.Context, id int64, msg *TicketMessage, update TicketUpdate) (*Ticket, error) {
	t, ok := f.tickets[id]
	if !ok {
		return nil, ErrTicketNotFound
	}
	if msg != nil {
		msg.TicketID = id
		f.messages[id] = append(f.messages[id], *msg)
		f.lastMsg = msg
	}
	if update.Status != "" {
		t.Status = update.Status
	}
	t.ResolvedAt = update.ResolvedAt
	t.ResolvedBy = update.ResolvedBy
	t.ClosedAt = update.ClosedAt
	if !update.LastMessageAt.IsZero() {
		t.LastMessageAt = update.LastMessageAt
		t.LastMessageBy = update.LastMessageBy
	}
	if update.IncrUserUnread {
		t.UserUnreadCount++
	}
	if update.IncrAdminUnread {
		t.AdminUnreadCount++
	}
	f.lastUpd = &update
	cp := *t
	return &cp, nil
}

func (f *fakeTicketRepo) MarkReadByUser(_ context.Context, id, _ int64) error {
	if t, ok := f.tickets[id]; ok {
		t.UserUnreadCount = 0
	}
	return nil
}

func (f *fakeTicketRepo) MarkReadByAdmin(_ context.Context, id int64) error {
	if t, ok := f.tickets[id]; ok {
		t.AdminUnreadCount = 0
	}
	return nil
}

// fakeAPIKeyRepo 只实现工单用到的归属校验，其余方法留空（不会被走到）。
type fakeAPIKeyRepo struct {
	APIKeyRepository
	owned map[int64]bool
}

func (f *fakeAPIKeyRepo) VerifyOwnership(_ context.Context, _ int64, ids []int64) ([]int64, error) {
	var out []int64
	for _, id := range ids {
		if f.owned[id] {
			out = append(out, id)
		}
	}
	return out, nil
}

// fakeTicketLimiter 用 miniredis 模拟 Redis SetNX，避免 service 直接依赖 redis 客户端。
type fakeTicketLimiter struct {
	rdb *redis.Client
}

func (l *fakeTicketLimiter) AcquireTicketCreate(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	return l.rdb.SetNX(ctx, key, 1, ttl).Result()
}

func newTicketServiceForTest(t *testing.T) (*TicketService, *fakeTicketRepo, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	repo := newFakeTicketRepo()
	return NewTicketService(repo, &fakeAPIKeyRepo{owned: map[int64]bool{}}, &fakeTicketLimiter{rdb: rdb}), repo, mr
}

func seedTicket(repo *fakeTicketRepo, status string) *Ticket {
	now := time.Now()
	tk := &Ticket{ID: repo.nextID, UserID: 1, Subject: "s", Category: domain.TicketCategoryOther, Status: status, LastMessageAt: now, CreatedAt: now, UpdatedAt: now}
	repo.nextID++
	repo.tickets[tk.ID] = tk
	return tk
}

func TestTicketCreate_QuotaExceeded(t *testing.T) {
	svc, repo, _ := newTicketServiceForTest(t)
	repo.openCount = ticketMaxOpenPerUser

	_, err := svc.Create(context.Background(), 1, CreateTicketInput{Subject: "s", Content: "c"})
	require.ErrorIs(t, err, ErrTicketQuotaExceeded)
}

func TestTicketCreate_RateLimitedWithinInterval(t *testing.T) {
	svc, _, mr := newTicketServiceForTest(t)
	in := CreateTicketInput{Subject: "s", Content: "c"}

	_, err := svc.Create(context.Background(), 1, in)
	require.NoError(t, err)

	// 第一个工单已占位，间隔内第二次必被拒。
	_, err = svc.Create(context.Background(), 1, in)
	require.ErrorIs(t, err, ErrTicketRateLimited)

	// 时间窗口过去后允许再次提交。
	mr.FastForward(ticketCreateInterval + time.Second)
	_, err = svc.Create(context.Background(), 1, in)
	require.NoError(t, err)
}

func TestTicketCreate_RateLimitDegradesWhenRedisDown(t *testing.T) {
	svc, _, mr := newTicketServiceForTest(t)
	mr.Close()

	// 缓存不可用时限流放行，不能阻塞正常提交。
	_, err := svc.Create(context.Background(), 1, CreateTicketInput{Subject: "s", Content: "c"})
	require.NoError(t, err)
}

func TestTicketCreate_RejectsForeignAPIKey(t *testing.T) {
	svc, _, _ := newTicketServiceForTest(t)
	keyID := int64(42)

	_, err := svc.Create(context.Background(), 1, CreateTicketInput{Subject: "s", Content: "c", APIKeyID: &keyID})
	require.ErrorIs(t, err, ErrInvalidTicketReference)
}

func TestTicketAdminAppend_InternalNoteDoesNotTouchUserUnread(t *testing.T) {
	svc, repo, _ := newTicketServiceForTest(t)
	tk := seedTicket(repo, TicketStatusOpen)
	body := "internal only"

	_, err := svc.AdminAppend(context.Background(), 9, tk.ID, AdminAppendInput{Body: &body, IsInternal: true})
	require.NoError(t, err)
	require.Equal(t, 0, repo.tickets[tk.ID].UserUnreadCount)
	require.Equal(t, 1, repo.tickets[tk.ID].AdminUnreadCount)
	// 内部备注不推进 last_message_at，避免影响用户侧排序。
	require.True(t, repo.tickets[tk.ID].LastMessageAt.Equal(tk.LastMessageAt))

	// 用户视角详情不得出现内部备注。
	detail, err := svc.GetForUser(context.Background(), 1, tk.ID)
	require.NoError(t, err)
	require.Empty(t, detail.Messages)
}

func TestTicketAdminAppend_PublicReplyBumpsUserUnread(t *testing.T) {
	svc, repo, _ := newTicketServiceForTest(t)
	tk := seedTicket(repo, TicketStatusOpen)
	body := "public"

	_, err := svc.AdminAppend(context.Background(), 9, tk.ID, AdminAppendInput{Body: &body})
	require.NoError(t, err)
	require.Equal(t, 1, repo.tickets[tk.ID].UserUnreadCount)
	require.Equal(t, 0, repo.tickets[tk.ID].AdminUnreadCount)
}

func TestTicketAdminAppend_ClosedTicketRejected(t *testing.T) {
	svc, repo, _ := newTicketServiceForTest(t)
	tk := seedTicket(repo, TicketStatusClosed)
	body := "reply"

	_, err := svc.AdminAppend(context.Background(), 9, tk.ID, AdminAppendInput{Body: &body})
	require.ErrorIs(t, err, ErrTicketClosed)
}

func TestTicketUserReply_ClosedTicketRejected(t *testing.T) {
	svc, repo, _ := newTicketServiceForTest(t)
	tk := seedTicket(repo, TicketStatusClosed)

	_, err := svc.AppendUserMessage(context.Background(), 1, tk.ID, "hello")
	require.ErrorIs(t, err, ErrTicketClosed)
	require.Empty(t, repo.messages[tk.ID])
}

func TestTicketUserReply_ReopensResolvedTicket(t *testing.T) {
	svc, repo, _ := newTicketServiceForTest(t)
	tk := seedTicket(repo, TicketStatusResolved)
	resolvedAt := time.Now().Add(-time.Hour)
	adminID := int64(9)
	repo.tickets[tk.ID].ResolvedAt = &resolvedAt
	repo.tickets[tk.ID].ResolvedBy = &adminID

	got, err := svc.AppendUserMessage(context.Background(), 1, tk.ID, "still broken")
	require.NoError(t, err)
	require.Equal(t, TicketStatusOpen, got.Status)
	require.Nil(t, got.ResolvedAt)
	require.Nil(t, got.ResolvedBy)
	require.Equal(t, 1, got.AdminUnreadCount)
}

func TestTicketAdminAppend_ResolveRecordsResolver(t *testing.T) {
	svc, repo, _ := newTicketServiceForTest(t)
	tk := seedTicket(repo, TicketStatusProcessing)
	resolved := TicketStatusResolved

	got, err := svc.AdminAppend(context.Background(), 9, tk.ID, AdminAppendInput{Status: &resolved})
	require.NoError(t, err)
	require.Equal(t, TicketStatusResolved, got.Status)
	require.NotNil(t, got.ResolvedAt)
	require.NotNil(t, got.ResolvedBy)
	require.EqualValues(t, 9, *got.ResolvedBy)
	// 只流转状态不产生消息。
	require.Empty(t, repo.messages[tk.ID])
}

func TestTicketAdminAppend_InvalidTransitionRejected(t *testing.T) {
	svc, repo, _ := newTicketServiceForTest(t)
	tk := seedTicket(repo, TicketStatusResolved)
	processing := TicketStatusProcessing

	// resolved 不能回退到 processing，只能重开（open）或关闭。
	_, err := svc.AdminAppend(context.Background(), 9, tk.ID, AdminAppendInput{Status: &processing})
	require.ErrorIs(t, err, ErrInvalidTicketTransition)
}

func TestTicketAdminAppend_NoBodyNoStatusRejected(t *testing.T) {
	svc, repo, _ := newTicketServiceForTest(t)
	tk := seedTicket(repo, TicketStatusOpen)

	_, err := svc.AdminAppend(context.Background(), 9, tk.ID, AdminAppendInput{})
	require.ErrorIs(t, err, ErrTicketNoChangeRequested)
}

func TestTicketGetForUser_OtherUsersTicketIsNotFound(t *testing.T) {
	svc, repo, _ := newTicketServiceForTest(t)
	tk := seedTicket(repo, TicketStatusOpen)

	_, err := svc.GetForUser(context.Background(), 2, tk.ID)
	require.ErrorIs(t, err, ErrTicketNotFound)
}

func TestTicketGetForUser_ClearsUserUnread(t *testing.T) {
	svc, repo, _ := newTicketServiceForTest(t)
	tk := seedTicket(repo, TicketStatusOpen)
	repo.tickets[tk.ID].UserUnreadCount = 3

	_, err := svc.GetForUser(context.Background(), 1, tk.ID)
	require.NoError(t, err)
	require.Equal(t, 0, repo.tickets[tk.ID].UserUnreadCount)
}

func TestTicketCloseByUser_SetsClosedAt(t *testing.T) {
	svc, repo, _ := newTicketServiceForTest(t)
	tk := seedTicket(repo, TicketStatusOpen)

	got, err := svc.CloseByUser(context.Background(), 1, tk.ID)
	require.NoError(t, err)
	require.Equal(t, TicketStatusClosed, got.Status)
	require.NotNil(t, got.ClosedAt)
}

func TestTicketCreate_ValidatesSubjectAndBody(t *testing.T) {
	cases := []struct {
		name  string
		input CreateTicketInput
		want  error
	}{
		{"blank subject", CreateTicketInput{Subject: "   ", Content: "c"}, ErrInvalidTicketSubject},
		{"blank body", CreateTicketInput{Subject: "s", Content: " "}, ErrInvalidTicketBody},
		{"bad category", CreateTicketInput{Subject: "s", Content: "c", Category: "nope"}, ErrInvalidTicketCategory},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 每次用干净 service：限流占位在入参校验之前，复用会互相污染。
			svc, _, _ := newTicketServiceForTest(t)
			_, err := svc.Create(context.Background(), 1, tc.input)
			require.ErrorIs(t, err, tc.want)
		})
	}
}
