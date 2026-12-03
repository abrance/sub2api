package repository

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/redis/go-redis/v9"
)

type ticketCreateLimiter struct {
	rdb *redis.Client
}

// NewTicketCreateLimiter 提供 service.TicketCreateLimiter 的 Redis 实现，
// 让 service 层不必直接依赖 redis。
func NewTicketCreateLimiter(rdb *redis.Client) service.TicketCreateLimiter {
	return &ticketCreateLimiter{rdb: rdb}
}

func (l *ticketCreateLimiter) AcquireTicketCreate(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	if l.rdb == nil {
		return true, nil
	}
	return l.rdb.SetNX(ctx, key, 1, ttl).Result()
}
