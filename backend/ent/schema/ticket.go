package schema

import (
	"time"

	"github.com/Wei-Shaw/sub2api/internal/domain"

	"entgo.io/ent"
	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Ticket holds the schema definition for the Ticket entity.
//
// 删除策略：硬删除（消息通过外键级联删除）；用户删除时工单随之级联删除。
type Ticket struct {
	ent.Schema
}

func (Ticket) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "tickets"},
	}
}

func (Ticket) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("user_id"),
		field.String("subject").
			MaxLen(200).
			NotEmpty().
			Comment("工单主题"),
		field.String("category").
			MaxLen(32).
			Default(domain.TicketCategoryOther).
			Comment("分类: recharge, quota, api_key, api_error, other"),
		field.String("status").
			MaxLen(20).
			Default(domain.TicketStatusOpen).
			Comment("状态: open, processing, resolved, closed"),
		field.Int64("api_key_id").
			Optional().
			Nillable().
			Comment("关联密钥ID（可选）"),
		field.Int("user_unread_count").
			Default(0).
			Comment("用户未读消息数"),
		field.Int("admin_unread_count").
			Default(0).
			Comment("管理员未读消息数"),
		field.Time("last_message_at").
			Default(time.Now).
			SchemaType(map[string]string{dialect.Postgres: "timestamptz"}).
			Comment("最后消息时间（列表排序键）"),
		field.String("last_message_by").
			MaxLen(10).
			Default(domain.TicketAuthorUser).
			Comment("最后发言方: user, admin"),
		field.Time("resolved_at").
			Optional().
			Nillable().
			SchemaType(map[string]string{dialect.Postgres: "timestamptz"}),
		field.Int64("resolved_by").
			Optional().
			Nillable().
			Comment("标记解决的管理员ID"),
		field.Time("closed_at").
			Optional().
			Nillable().
			SchemaType(map[string]string{dialect.Postgres: "timestamptz"}),
		field.Time("created_at").
			Immutable().
			Default(time.Now).
			SchemaType(map[string]string{dialect.Postgres: "timestamptz"}),
		field.Time("updated_at").
			Default(time.Now).
			UpdateDefault(time.Now).
			SchemaType(map[string]string{dialect.Postgres: "timestamptz"}),
	}
}

func (Ticket) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("messages", TicketMessage.Type),
		edge.From("user", User.Type).
			Ref("tickets").
			Field("user_id").
			Unique().
			Required(),
	}
}

func (Ticket) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("user_id", "last_message_at"),
		index.Fields("status", "last_message_at"),
		index.Fields("status", "user_id"),
	}
}
