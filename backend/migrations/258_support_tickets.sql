-- 工单系统：用户提交工单，管理员在后台回复并闭环。
-- 两张表：tickets（工单主体 + 派生状态）、ticket_messages（会话消息）。
-- 必须是幂等的：可重复执行。

CREATE TABLE IF NOT EXISTS tickets (
    id                 BIGSERIAL PRIMARY KEY,
    user_id            BIGINT       NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    subject            VARCHAR(200) NOT NULL,
    category           VARCHAR(32)  NOT NULL DEFAULT 'other',
    status             VARCHAR(20)  NOT NULL DEFAULT 'open',
    api_key_id         BIGINT       NULL REFERENCES api_keys(id) ON DELETE SET NULL,
    user_unread_count  INT          NOT NULL DEFAULT 0,
    admin_unread_count INT          NOT NULL DEFAULT 0,
    last_message_at    TIMESTAMPTZ  NOT NULL DEFAULT now(),
    last_message_by    VARCHAR(10)  NOT NULL DEFAULT 'user',
    resolved_at        TIMESTAMPTZ  NULL,
    resolved_by        BIGINT       NULL,
    closed_at          TIMESTAMPTZ  NULL,
    created_at         TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ  NOT NULL DEFAULT now(),
    CONSTRAINT tickets_status_check   CHECK (status IN ('open','processing','resolved','closed')),
    CONSTRAINT tickets_category_check CHECK (category IN ('recharge','quota','api_key','api_error','other')),
    CONSTRAINT tickets_last_message_by_check CHECK (last_message_by IN ('user','admin'))
);

COMMENT ON TABLE tickets IS '用户工单主体（状态机 open→processing→resolved→closed）';
COMMENT ON COLUMN tickets.user_unread_count IS '用户未读消息数（冗余计数，读取详情归零）';
COMMENT ON COLUMN tickets.admin_unread_count IS '管理员未读消息数（冗余计数，读取详情归零）';

CREATE TABLE IF NOT EXISTS ticket_messages (
    id          BIGSERIAL PRIMARY KEY,
    ticket_id   BIGINT      NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    author_type VARCHAR(10) NOT NULL,
    author_id   BIGINT      NOT NULL,
    body        TEXT        NOT NULL,
    is_internal BOOLEAN     NOT NULL DEFAULT false,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT ticket_messages_author_check CHECK (author_type IN ('user','admin'))
);

COMMENT ON TABLE ticket_messages IS '工单会话消息；author_id 不加外键以保留审计';
COMMENT ON COLUMN ticket_messages.is_internal IS '管理员内部备注，仅管理端可见';

CREATE INDEX IF NOT EXISTS idx_tickets_user_last ON tickets (user_id, last_message_at DESC);
CREATE INDEX IF NOT EXISTS idx_tickets_status_last ON tickets (status, last_message_at DESC);
CREATE INDEX IF NOT EXISTS idx_tickets_status_user ON tickets (status, user_id);
CREATE INDEX IF NOT EXISTS idx_ticket_messages_ticket ON ticket_messages (ticket_id, id);