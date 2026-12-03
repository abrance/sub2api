package a6pool

import (
	"context"
	"database/sql"
	"log"
	"os"
	"strings"
	"time"
)

// EnvEncKey 是凭据加密密钥的环境变量名（32 字节，64 个 hex 字符）。
const EnvEncKey = "A6POOL_ENC_KEY"

// EnvEnabled 控制是否启用定时 reconcile（默认启用）。
const EnvEnabled = "A6POOL_ENABLED"

// EnvDefaultBaseURL 是上游平台的默认 Base URL。
//
// 留空时要求每个上游账户自己填 base_url；不再把任何具体上游域名写死在代码里。
const EnvDefaultBaseURL = "UPSTREAM_DEFAULT_BASE_URL"

// legacyEnvDefaultBaseURL 兼容早期配置名。
const legacyEnvDefaultBaseURL = "A6POOL_DEFAULT_BASE_URL"

// DefaultBaseURL 返回配置的默认上游 Base URL（可能为空）。
func DefaultBaseURL() string {
	for _, env := range []string{EnvDefaultBaseURL, legacyEnvDefaultBaseURL} {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			return strings.TrimRight(v, "/")
		}
	}
	return ""
}

// ProvideService 构造 Service，供 wire 注入。
//
// 设计取舍：加密密钥从环境变量读取（与 .env 部署方式一致），不落库；
// 未配置时 Service 仍可用，只是账户凭据读写会返回 ErrMissingEncKey。
func ProvideService(db *sql.DB) *Service {
	store := NewStore(db)

	var cipher *Cipher
	if key := strings.TrimSpace(os.Getenv(EnvEncKey)); key != "" {
		c, err := NewCipher(key)
		if err != nil {
			log.Printf("[a6pool] %s invalid: %v (credential features disabled)", EnvEncKey, err)
		} else {
			cipher = c
		}
	} else {
		log.Printf("[a6pool] %s not set: credential encryption disabled", EnvEncKey)
	}

	return NewService(store, cipher, ClientOptions{Timeout: 90 * time.Second})
}

// Scheduler 按规则自身的 next_run_at 定时执行 reconcile。
type Scheduler struct {
	service *Service
	tick    time.Duration
}

// NewScheduler 构造调度器（tick 默认 1 分钟）。供 wire 注入。
func NewScheduler(service *Service) *Scheduler {
	return &Scheduler{service: service, tick: time.Minute}
}

// Start 在后台运行，直到 ctx 结束。
func (s *Scheduler) Start(ctx context.Context) {
	if strings.EqualFold(strings.TrimSpace(os.Getenv(EnvEnabled)), "false") {
		log.Printf("[a6pool] scheduler disabled via %s=false", EnvEnabled)
		return
	}
	if s.service.Cipher() == nil {
		log.Printf("[a6pool] scheduler disabled: no encryption key configured")
		return
	}
	go func() {
		ticker := time.NewTicker(s.tick)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				ctx2, cancel := context.WithTimeout(ctx, time.Minute)
				if strings.EqualFold(strings.TrimSpace(os.Getenv(EnvEnabled)), "false") {
					cancel()
					continue
				}
				if n, err := s.service.RunDueRules(ctx2, 20); err != nil {
					log.Printf("[a6pool] run due rules: %v", err)
				} else if n > 0 {
					log.Printf("[a6pool] executed %d rule(s)", n)
				}
				cancel()
				ctx2, cancel = context.WithTimeout(ctx, time.Minute)
				if n, err := s.service.SyncDueUpstreamLogs(ctx2, 20); err != nil {
					log.Printf("[a6pool] sync upstream logs: %v", err)
				} else if n > 0 {
					log.Printf("[a6pool] synced upstream logs for %d account(s)", n)
				}
				cancel()
			}
		}
	}()
}
