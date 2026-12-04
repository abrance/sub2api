package a6pool

import "testing"

// 熔断只降优先级，不把渠道踢出池：排到队尾 → Priorities() 给最低值。
func TestApplyBreakerPriorityMovesChannelToTail(t *testing.T) {
	plan := &Plan{
		Final: []Candidate{
			{Channel: Channel{ChannelID: 1}},
			{Channel: Channel{ChannelID: 2}},
			{Channel: Channel{ChannelID: 3}},
		},
		Priority: map[int64]int{1: 100, 2: 90, 3: 80},
	}
	moved := applyBreakerPriority(plan, map[int64]struct{}{2: {}})
	if moved != 1 {
		t.Fatalf("moved = %d, want 1", moved)
	}
	if len(plan.Final) != 3 {
		t.Fatalf("members = %d, want 3 (breaker must not remove)", len(plan.Final))
	}
	if plan.Final[2].Channel.ChannelID != 2 {
		t.Fatalf("tail = %d, want breaker channel 2", plan.Final[2].Channel.ChannelID)
	}
	if plan.Priority[1] <= plan.Priority[2] {
		t.Fatalf("breaker priority %d must be lower than %d", plan.Priority[2], plan.Priority[1])
	}
}

func TestApplyBreakerPriorityNoopWhenNothingBreached(t *testing.T) {
	plan := &Plan{
		Final:    []Candidate{{Channel: Channel{ChannelID: 1}}},
		Priority: map[int64]int{1: 100},
	}
	if moved := applyBreakerPriority(plan, nil); moved != 0 {
		t.Fatalf("moved = %d, want 0", moved)
	}
}

// 熔断生效/到期时优先级会和远端不一致，靠它触发一次写回，否则改了等于没改。
func TestPrioritiesDrifted(t *testing.T) {
	pool := &Pool{Channels: []PoolChannel{
		{ChannelID: 1, UserPriority: intPtr(100)},
		{ChannelID: 2, UserPriority: intPtr(10)},
	}}
	same := Plan{Priority: map[int64]int{1: 100, 2: 10}}
	if prioritiesDrifted(pool, same) {
		t.Fatal("identical priorities must not drift")
	}
	changed := Plan{Priority: map[int64]int{1: 100, 2: 90}}
	if !prioritiesDrifted(pool, changed) {
		t.Fatal("priority change must be detected")
	}
	if prioritiesDrifted(nil, changed) {
		t.Fatal("nil pool must not drift")
	}
}
