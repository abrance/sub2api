.PHONY: build build-backend build-frontend test test-backend test-frontend test-frontend-critical dev-start dev-stop

FRONTEND_CRITICAL_VITEST := \
	src/i18n/__tests__/localeKeyCompleteness.spec.ts \
	src/api/__tests__/client.spec.ts \
	src/api/__tests__/tokenRefresh.spec.ts \
	src/api/__tests__/keys.bulkUpdate.spec.ts \
	src/composables/__tests__/useModelWhitelist.spec.ts \
	src/components/account/__tests__/OpenAIReferralCell.spec.ts \
	src/components/account/__tests__/OpenAIReferralCell.transport.spec.ts \
	src/components/account/__tests__/OpenAIQuotaResetCell.spark_shadow.spec.ts \
	src/constants/__tests__/platforms.spec.ts \
	src/components/account/__tests__/credentialsBuilder.platformCatalog.spec.ts \
	src/components/account/__tests__/CNProviderQuotaCell.spec.ts \
	src/components/account/__tests__/CreateAccountModal.spec.ts \
	src/components/account/__tests__/EditAccountModal.spec.ts \
	src/components/account/__tests__/credentialsBuilder.spec.ts \
	src/components/account/__tests__/OpenCodeGoProtocolRulesEditor.spec.ts \
	src/components/keys/__tests__/BulkEditKeysModal.spec.ts \
	src/components/admin/user/__tests__/UserPlatformQuotaModal.spec.ts \
	src/views/user/__tests__/KeysView.spec.ts \
	src/api/__tests__/channelMonitorV2.spec.ts \
	src/views/auth/__tests__/LinuxDoCallbackView.spec.ts \
	src/views/auth/__tests__/WechatCallbackView.spec.ts \
	src/views/user/__tests__/PaymentView.spec.ts \
	src/views/user/__tests__/PaymentResultView.spec.ts \
	src/views/user/__tests__/ChannelStatusView.mode.spec.ts \
	src/components/user/profile/__tests__/ProfileInfoCard.spec.ts \
	src/components/user/profile/__tests__/ProfileIdentityBindingsSection.spec.ts \
	src/views/admin/__tests__/SettingsView.spec.ts \
	src/features/channel-monitor-v2/__tests__/designSystem.structure.spec.ts \
	src/features/channel-monitor-v2/__tests__/monitorFormat.spec.ts \
	src/features/channel-monitor-v2/__tests__/monitorZoom.spec.ts \
	src/components/admin/channel/__tests__/PricingEntryCard.modelDefaultPrice.spec.ts

# 一键编译前后端
build: build-backend build-frontend

# 编译后端（复用 backend/Makefile）
build-backend:
	@$(MAKE) -C backend build

# 编译前端（需要已安装依赖）
build-frontend:
	@pnpm --dir frontend run build

# 运行测试（后端 + 前端）
test: test-backend test-frontend

test-backend:
	@$(MAKE) -C backend test

test-frontend:
	@pnpm --dir frontend run lint:check
	@pnpm --dir frontend run typecheck
	@$(MAKE) test-frontend-critical

test-frontend-critical:
	@pnpm --dir frontend exec vitest run $(FRONTEND_CRITICAL_VITEST)

# =============================================================================
# 本地开发环境：PG 用已有 server-postgres-1 容器的 sub2api 库，Redis 用 sub2api-redis-dev
# 后端 :11021（backend/config.yaml），前端 :11020（vite 代理 /api /v1 /setup → 11021）
# =============================================================================
DEV_DIR ?= /tmp/sub2api-dev

dev-start:
	@mkdir -p $(DEV_DIR)
	@fuser -k 11021/tcp 11020/tcp >/dev/null 2>&1 && echo "重启：已停掉占用 11021/11020 的旧进程" || true
	@rm -f $(DEV_DIR)/backend.pid $(DEV_DIR)/frontend.pid
	@docker start sub2api-redis-dev >/dev/null 2>&1 || { echo "错误: redis 容器 sub2api-redis-dev 不存在"; exit 1; }
	@test -f backend/config.yaml || { echo "错误: backend/config.yaml 不存在（先跑一次 AUTO_SETUP=true go run ./cmd/server/）"; exit 1; }
	@cd backend && go build -o $(DEV_DIR)/server ./cmd/server
	@test -f $(DEV_DIR)/backend.env || { echo "错误: $(DEV_DIR)/backend.env 不存在（需要 DATABASE_*/JWT_SECRET/A6POOL_ENC_KEY）"; exit 1; }
	@grep -q '^A6POOL_ENC_KEY=' $(DEV_DIR)/backend.env || echo "警告: backend.env 没有 A6POOL_ENC_KEY，上游管理凭据读写会失败"
	@cd backend && (set -a; . $(DEV_DIR)/backend.env; set +a; setsid nohup $(DEV_DIR)/server >$(DEV_DIR)/backend.log 2>&1 </dev/null & echo $$! >$(DEV_DIR)/backend.pid)
	@cd frontend && (setsid nohup ./node_modules/.bin/vite >$(DEV_DIR)/frontend.log 2>&1 </dev/null & echo $$! >$(DEV_DIR)/frontend.pid)
	@for i in $$(seq 1 60); do curl -fsS -m1 -o /dev/null http://127.0.0.1:11021/health && break; sleep 1; done
	@curl -fsS -m1 -o /dev/null http://127.0.0.1:11020/ || { echo "前端未就绪，看 $(DEV_DIR)/frontend.log"; exit 1; }
	@echo "backend  http://127.0.0.1:11021    frontend  http://127.0.0.1:11020    日志 $(DEV_DIR)/*.log"

dev-stop:
	@for f in backend frontend; do \
		if [ -f $(DEV_DIR)/$$f.pid ]; then kill -TERM -$$(cat $(DEV_DIR)/$$f.pid) 2>/dev/null; rm -f $(DEV_DIR)/$$f.pid; fi; \
	done
	@fuser -k 11021/tcp 11020/tcp >/dev/null 2>&1 || true
	@echo "已停止前后端（redis 容器保持运行）"
