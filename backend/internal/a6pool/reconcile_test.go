package a6pool

import "testing"

func intPtr(v int) *int { return &v }

func TestMergeMembersUsesRemoteAsTruth(t *testing.T) {
	remote := []PoolChannel{
		{ChannelID: 1, ChannelName: "remote-1", UserPriority: intPtr(100)},
		{ChannelID: 2, ChannelName: "remote-2"},
	}
	local := []MemberSnapshot{
		{ChannelID: 1, ChannelName: "local-1", SnapRatio: 0.02, SnapScore: 0.8, Priority: 10},
		// 本地存在但远端已移除：必须被丢弃，不能当成在池渠道
		{ChannelID: 9, ChannelName: "stale", SnapRatio: 0.05},
	}

	got := mergeMembers(remote, local)
	if len(got) != 2 {
		t.Fatalf("merged = %d members, want 2 (remote only)", len(got))
	}
	for _, m := range got {
		if m.ChannelID == 9 {
			t.Fatal("stale local member leaked into merged set")
		}
	}
	first := got[0]
	if first.ChannelID != 1 {
		t.Fatalf("first member = %d, want 1", first.ChannelID)
	}
	if first.SnapRatio != 0.02 {
		t.Fatalf("local snapshot must be preserved, ratio = %v", first.SnapRatio)
	}
	if first.Priority != 100 {
		t.Fatalf("remote priority must win, got %d", first.Priority)
	}
	if got[1].SnapRatio != 0 {
		t.Fatalf("unknown member must have zero snapshot, got %v", got[1].SnapRatio)
	}
}

func TestNeedsEnforcement(t *testing.T) {
	base := func() *Pool {
		return &Pool{
			AutoPoolEnabled: false,
			SortStrategy:    "user_priority_desc",
			FallbackEnabled: false,
			MinRatio:        "",
			MaxRatio:        "",
			Channels: []PoolChannel{
				{ChannelID: 1, UserPriority: intPtr(100)},
				{ChannelID: 2, UserPriority: intPtr(90)},
			},
		}
	}
	if needsEnforcement(base()) {
		t.Fatal("well-managed pool must not need enforcement")
	}
	p := base()
	p.AutoPoolEnabled = true
	if !needsEnforcement(p) {
		t.Fatal("auto pool on must trigger enforcement")
	}
	p = base()
	p.SortStrategy = "success_desc"
	if !needsEnforcement(p) {
		t.Fatal("wrong sort strategy must trigger enforcement")
	}
	p = base()
	p.FallbackEnabled = true
	if !needsEnforcement(p) {
		t.Fatal("fallback on must trigger enforcement")
	}
	p = base()
	p.MinRatio = "0.04"
	if !needsEnforcement(p) {
		t.Fatal("leftover ratio limits must trigger enforcement")
	}
	p = base()
	v := 6000
	p.MinCacheHitRateBps = &v
	if !needsEnforcement(p) {
		t.Fatal("leftover cache limit must trigger enforcement")
	}
	p = base()
	p.Channels[1].UserPriority = intPtr(100)
	if !needsEnforcement(p) {
		t.Fatal("duplicate priorities must trigger enforcement")
	}
	p = base()
	p.Channels[1].UserPriority = nil
	if !needsEnforcement(p) {
		t.Fatal("missing priority must trigger enforcement")
	}
	if got := enforcementReason(base()); got != "" {
		t.Fatalf("reason = %q, want empty", got)
	}
}
