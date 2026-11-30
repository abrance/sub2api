package a6pool

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

func loadFixture(t *testing.T) []Channel {
	t.Helper()
	raw, err := os.ReadFile("testdata/channels_dsv41.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var payload struct {
		Items []Channel `json:"items"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	if len(payload.Items) == 0 {
		t.Fatal("fixture is empty")
	}
	return payload.Items
}

func baseChannel() Channel {
	return Channel{
		ListingID: 1, ChannelID: 10, ModelName: "m",
		ListingAvailability:   1,
		SampleCount:           100,
		RecentSuccessRate:     10000,
		P50TTFTMs:             2000,
		CacheHitState:         "rate",
		CacheHitRate24h:       8000,
		RealtimeRatioCNY:      0.05,
		RealtimeRatioUSD:      0.05,
		RealtimeRatioDomestic: true,
		SmartRoutingLabels:    []string{"cheap"},
	}
}

func TestEvaluateRejectReasons(t *testing.T) {
	spec := DefaultSpec()
	cases := []struct {
		name   string
		mutate func(*Channel)
		want   string
	}{
		{"unavailable", func(c *Channel) { c.ListingAvailability = 0 }, ReasonUnavailable},
		{"supplier disabled", func(c *Channel) { c.SupplierChannelDisabled = true }, ReasonSupplierDisabled},
		{"user disabled", func(c *Channel) { c.UserChannelDisabled = true }, ReasonUserDisabled},
		{"low sample", func(c *Channel) { c.SampleCount = 9 }, ReasonLowSample},
		{"low success", func(c *Channel) { c.RecentSuccessRate = 9499 }, ReasonLowSuccess},
		{"no ttft", func(c *Channel) { c.P50TTFTMs = 0 }, ReasonNoTTFT},
		{"slow ttft", func(c *Channel) { c.P50TTFTMs = 8001 }, ReasonSlowTTFT},
		{"high ratio", func(c *Channel) { c.RealtimeRatioCNY = 0.13 }, ReasonHighRatio},
		{"low cache", func(c *Channel) { c.CacheHitRate24h = 100 }, ReasonLowCache},
		{"missing tag", func(c *Channel) { c.SmartRoutingLabels = []string{"stable"} }, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ch := baseChannel()
			tc.mutate(&ch)
			got := Evaluate(ch, spec, nil)
			if got.Rejected != tc.want {
				t.Fatalf("rejected = %q, want %q", got.Rejected, tc.want)
			}
		})
	}
}

func TestEvaluateRequiredAndExcludedTags(t *testing.T) {
	spec := DefaultSpec()
	spec.RequiredTags = []string{"stable"}

	ch := baseChannel()
	if cand := Evaluate(ch, spec, nil); cand.Rejected != ReasonMissingTag {
		t.Fatalf("missing tag: got %q", cand.Rejected)
	}

	ch.SmartRoutingLabels = []string{"stable", "cheap"}
	spec.ExcludedTags = []string{"cheap"}
	if cand := Evaluate(ch, spec, nil); cand.Rejected != ReasonExcludedTag {
		t.Fatalf("excluded tag: got %q", cand.Rejected)
	}
}

func TestEvaluateConcurrency(t *testing.T) {
	spec := DefaultSpec()
	ch := baseChannel()
	lookup := func(int64) (int, int, bool) { return 90, 100, true }
	if cand := Evaluate(ch, spec, lookup); cand.Rejected != ReasonHighConcurrency {
		t.Fatalf("got %q, want %q", cand.Rejected, ReasonHighConcurrency)
	}
	lookup = func(int64) (int, int, bool) { return 50, 100, true }
	if cand := Evaluate(ch, spec, lookup); cand.Rejected != "" {
		t.Fatalf("got %q, want accepted", cand.Rejected)
	}
	// 未配置上限时不参与判定
	lookup = func(int64) (int, int, bool) { return 999, 0, true }
	if cand := Evaluate(ch, spec, lookup); cand.Rejected != "" {
		t.Fatalf("got %q, want accepted when limit unset", cand.Rejected)
	}
}

func TestCacheMissingRenormalizesWeights(t *testing.T) {
	spec := DefaultSpec()
	ch := baseChannel()
	ch.CacheHitState = "no_calls"
	ch.CacheHitRate24h = 0

	cand := Evaluate(ch, spec, nil)
	if cand.Rejected != "" {
		t.Fatalf("unexpected reject: %s", cand.Rejected)
	}
	if cand.CacheUsed {
		t.Fatal("cache should be marked as not used")
	}
	want := (spec.WRatio*cand.Parts.Ratio + spec.WSuccess*cand.Parts.Success + spec.WLatency*cand.Parts.Latency) /
		(spec.WRatio + spec.WSuccess + spec.WLatency)
	if diff := cand.Score - want; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("score = %v, want %v (cache must be renormalized)", cand.Score, want)
	}
}

func TestCacheZeroCountsAsZero(t *testing.T) {
	spec := DefaultSpec()
	ch := baseChannel()
	ch.CacheHitState = "zero"
	ch.CacheHitRate24h = 0
	cand := Evaluate(ch, spec, nil)
	if !cand.CacheUsed {
		t.Fatal("cache_hit_state=zero must count as real data")
	}
	if cand.Rejected != ReasonLowCache {
		t.Fatalf("rejected = %q, want %q", cand.Rejected, ReasonLowCache)
	}
}

func TestSelectTopNAndPriorities(t *testing.T) {
	items := loadFixture(t)
	spec := DefaultSpec()

	cands := make([]Candidate, 0, len(items))
	for _, ch := range items {
		cands = append(cands, Evaluate(ch, spec, nil))
	}
	ranked := Rank(cands)
	selected := Select(ranked, spec)

	if len(selected) != spec.TopN {
		t.Fatalf("selected %d, want %d", len(selected), spec.TopN)
	}
	for i := 1; i < len(selected); i++ {
		if selected[i-1].Score < selected[i].Score {
			t.Fatalf("selection not sorted at %d: %v < %v", i, selected[i-1].Score, selected[i].Score)
		}
	}
	for _, c := range selected {
		if c.Score < spec.ScoreEnter {
			t.Fatalf("selected below enter threshold: %v", c.Score)
		}
	}
	priorities := Priorities(len(selected))
	if priorities[0] != 100 || priorities[1] != 90 || priorities[2] != 80 {
		t.Fatalf("priorities = %v", priorities)
	}
	// 排名必须稳定（同分按 channel_id 升序），重复调用一致
	again := Select(Rank(cands), spec)
	for i := range selected {
		if selected[i].Channel.ChannelID != again[i].Channel.ChannelID {
			t.Fatal("selection is not deterministic")
		}
	}
}

func TestCapsUsesHighestPrice(t *testing.T) {
	cands := []Candidate{
		{Channel: Channel{InputMicros: 100, OutputMicros: 900}},
		{Channel: Channel{InputMicros: 300, OutputMicros: 200}},
	}
	caps := CapsFor(cands)
	if caps.InputMicros != 300 || caps.OutputMicros != 900 {
		t.Fatalf("caps = %+v", caps)
	}
}

func TestRatioDrifted(t *testing.T) {
	if !RatioDrifted(0.05, 0.061, 20) {
		t.Fatal("0.05 -> 0.061 should drift >20%")
	}
	if RatioDrifted(0.05, 0.059, 20) {
		t.Fatal("0.05 -> 0.059 should not drift")
	}
	if RatioDrifted(0, 1, 20) {
		t.Fatal("missing snapshot must not report drift")
	}
}

func TestBuildPlanAddAndKeep(t *testing.T) {
	items := loadFixture(t)
	spec := DefaultSpec()
	cands := make([]Candidate, 0, len(items))
	for _, ch := range items {
		cands = append(cands, Evaluate(ch, spec, nil))
	}
	ranked := Rank(cands)

	plan := BuildPlan(1, 2, "m", 100, 5, ranked, nil, spec, 0.30, 1, time.Now(), 0)
	if len(plan.Add) == 0 {
		t.Fatal("expected adds into an empty pool")
	}
	if len(plan.Remove) != 0 {
		t.Fatal("empty pool must not produce removals")
	}
	if plan.PoolSizeAfter != len(plan.Add) {
		t.Fatalf("pool size after = %d, want %d", plan.PoolSizeAfter, len(plan.Add))
	}
	for id, p := range plan.Priority {
		if p < 10 || p > 100 {
			t.Fatalf("priority out of range for %d: %d", id, p)
		}
	}
}

func TestBuildPlanKeepsStableMembers(t *testing.T) {
	items := loadFixture(t)
	spec := DefaultSpec()
	cands := make([]Candidate, 0, len(items))
	for _, ch := range items {
		cands = append(cands, Evaluate(ch, spec, nil))
	}
	ranked := Rank(cands)
	selected := Select(ranked, spec)

	members := make([]MemberSnapshot, 0, len(selected))
	for _, c := range selected {
		members = append(members, MemberSnapshot{
			ChannelID: c.Channel.ChannelID, Priority: 100,
			JoinedAt: time.Now(), SnapRatio: c.Ratio, SnapScore: c.Score,
		})
	}

	plan := BuildPlan(1, 2, "m", 100, 9, ranked, members, spec, 0.30, 1, time.Now(), 0)
	if len(plan.Add) != 0 {
		t.Fatalf("expected no adds, got %d", len(plan.Add))
	}
	if len(plan.Remove) != 0 {
		t.Fatalf("expected no removals, got %d", len(plan.Remove))
	}
	if len(plan.Keep) != len(members) {
		t.Fatalf("keep = %d, want %d", len(plan.Keep), len(members))
	}
}

func TestBuildPlanRemovesFailedThreshold(t *testing.T) {
	spec := DefaultSpec()

	var ranked []Candidate
	var members []MemberSnapshot
	// 池里 4 条：2 条合格（会被 top-N 保留）+ 2 条涨价到不达标
	for i := 0; i < 2; i++ {
		ch := baseChannel()
		ch.ChannelID = int64(100 + i)
		ch.RealtimeRatioCNY = 0.02 + float64(i)*0.001
		ranked = append(ranked, Evaluate(ch, spec, nil))
		members = append(members, MemberSnapshot{ChannelID: ch.ChannelID, SnapRatio: 0.02})
	}
	for i := 0; i < 2; i++ {
		ch := baseChannel()
		ch.ChannelID = int64(900 + i)
		ch.RealtimeRatioCNY = 0.9 // 超上限, 硬阈值淘汰
		ranked = append(ranked, Evaluate(ch, spec, nil))
		// 已被判过一轮"该移出"（指标类原因需连续两轮确认）
		members = append(members, MemberSnapshot{ChannelID: ch.ChannelID, SnapRatio: 0.05, PendingRemove: 1})
	}
	ranked = Rank(ranked)

	plan := BuildPlan(1, 2, "m", 100, 3, ranked, members, spec, 0.30, 1, time.Now(), 0)
	if len(plan.Add) != 0 {
		t.Fatalf("adds = %+v, want none", plan.Add)
	}
	// 4 条池 * 30% -> 上限 2 条移除
	if len(plan.Remove) != 2 {
		t.Fatalf("removes = %d, want 2", len(plan.Remove))
	}
	for _, m := range plan.Remove {
		if m.ChannelID < 900 {
			t.Fatalf("removed a healthy member: %d", m.ChannelID)
		}
	}
	if plan.PoolSizeAfter != 2 {
		t.Fatalf("pool size after = %d, want 2", plan.PoolSizeAfter)
	}
}

func TestBuildPlanBlocksRemovalBelowMinPoolSize(t *testing.T) {
	spec := DefaultSpec()
	bad := baseChannel()
	bad.ChannelID = 1
	bad.RecentSuccessRate = 10 // 不达标
	ranked := Rank([]Candidate{Evaluate(bad, spec, nil)})
	members := []MemberSnapshot{{ChannelID: 1, SnapRatio: 0.05}}

	plan := BuildPlan(1, 2, "m", 100, 3, ranked, members, spec, 0.30, 1, time.Now(), 0)
	if len(plan.Remove) != 0 {
		t.Fatalf("removal must be blocked to keep pool non-empty, got %+v", plan.Remove)
	}
	if len(plan.Warnings) == 0 {
		t.Fatal("expected a warning about blocked removal")
	}
}

func TestBuildPlanLimitsChangeMagnitude(t *testing.T) {
	spec := DefaultSpec()
	spec.TopN = 10

	var ranked []Candidate
	var members []MemberSnapshot
	for i := 0; i < 10; i++ {
		ch := baseChannel()
		ch.ChannelID = int64(100 + i)
		ch.RealtimeRatioCNY = 0.05 + float64(i)*0.001
		ranked = append(ranked, Evaluate(ch, spec, nil))
	}
	ranked = Rank(ranked)

	// 池里只有最差的 10 条 -> 全都要被换掉
	for i := 0; i < 10; i++ {
		members = append(members, MemberSnapshot{ChannelID: int64(200 + i), SnapRatio: 0.5})
	}
	plan := BuildPlan(1, 2, "m", 100, 3, ranked, members, spec, 0.30, 1, time.Now(), 0)
	// 单轮幅度按"处"计：一次换人 = 1 处（同批删除 + 补位，池子不变小）。
	// 10 条 * 30% -> 3 处，所以最多换 3 条。
	if len(plan.Remove) > 3 {
		t.Fatalf("removes = %d, want <= ceil(10*0.3)=3", len(plan.Remove))
	}
	if len(plan.Add) > 3 {
		t.Fatalf("adds = %d, want <= 3", len(plan.Add))
	}
	if len(plan.Add) != len(plan.Remove) {
		t.Fatalf("adds = %d, removes = %d, want paired swaps", len(plan.Add), len(plan.Remove))
	}
	if plan.PoolSizeAfter != len(members) {
		t.Fatalf("pool size after = %d, want %d (no empty window during swaps)", plan.PoolSizeAfter, len(members))
	}
}

func TestSelectTargetKeepsIncumbentAgainstSmallGain(t *testing.T) {
	spec := DefaultSpec()
	spec.TopN, spec.ScoreEnter, spec.ScoreExit = 1, 0.1, 0.1

	incumbent := baseChannel()
	incumbent.ChannelID = 10
	current := Evaluate(incumbent, spec, nil)
	// 让在池渠道的分数略低（模拟指标波动）
	current.Score = 0.80

	challenger := baseChannel()
	challenger.ChannelID = 20
	better := Evaluate(challenger, spec, nil)
	better.Score = 0.80 + DisplaceMargin/2

	members := []MemberSnapshot{{ChannelID: 10, SnapRatio: current.Ratio}}
	target := SelectTarget(Rank([]Candidate{better, current}), members, spec)
	if len(target) != 1 || target[0].Channel.ChannelID != 10 {
		t.Fatalf("small gain must not displace incumbent, got %+v", target)
	}

	better.Score = 0.80 + DisplaceMargin + 0.001
	target = SelectTarget(Rank([]Candidate{better, current}), members, spec)
	if len(target) != 1 || target[0].Channel.ChannelID != 20 {
		t.Fatalf("clear gain should displace incumbent, got %+v", target)
	}
}

func TestSelectTargetDropsDisqualifiedIncumbent(t *testing.T) {
	spec := DefaultSpec()
	spec.TopN = 2

	bad := baseChannel()
	bad.ChannelID = 30
	bad.RealtimeRatioCNY = 0.9 // 超上限，硬阈值淘汰

	good := baseChannel()
	good.ChannelID = 40

	members := []MemberSnapshot{{ChannelID: 30, SnapRatio: 0.05}}
	target := SelectTarget(Rank([]Candidate{Evaluate(bad, spec, nil), Evaluate(good, spec, nil)}), members, spec)
	for _, c := range target {
		if c.Channel.ChannelID == 30 {
			t.Fatal("disqualified incumbent must not stay in target")
		}
	}
}

func TestBuildPlanDefersRankOutUntilConfirmed(t *testing.T) {
	spec := DefaultSpec()
	spec.TopN, spec.ScoreEnter, spec.ScoreExit = 1, 0.1, 0.1

	incumbent := baseChannel()
	incumbent.ChannelID = 60
	incumbent.RealtimeRatioCNY = 0.05
	incumbent.RealtimeRatioUSD = 0.05

	challenger := baseChannel()
	challenger.ChannelID = 50
	challenger.RealtimeRatioCNY = 0.01
	challenger.RealtimeRatioUSD = 0.01

	ranked := Rank([]Candidate{Evaluate(challenger, spec, nil), Evaluate(incumbent, spec, nil)})

	// 第一轮：判为 rank_out 但只累计确认次数，不移除
	members := []MemberSnapshot{{ChannelID: 60, SnapRatio: 0.05}}
	plan := BuildPlan(1, 2, "m", 100, 3, ranked, members, spec, 0.30, 1, time.Now(), 0)
	if len(plan.Remove) != 0 {
		t.Fatalf("first round must not remove on rank_out only, got %+v", plan.Remove)
	}
	if len(plan.ConfirmRemove) != 1 || plan.ConfirmRemove[0] != 60 {
		t.Fatalf("want confirm counter for 60, got %+v", plan.ConfirmRemove)
	}
	found := false
	for _, c := range plan.Final {
		if c.Channel.ChannelID == 60 {
			found = true
		}
	}
	if !found {
		t.Fatal("deferred member must stay in the written set")
	}

	// 第二轮：已确认一次 -> 允许移出，并且同批补位
	members = []MemberSnapshot{{ChannelID: 60, SnapRatio: 0.05, PendingRemove: 1}}
	plan = BuildPlan(1, 2, "m", 100, 3, ranked, members, spec, 0.30, 1, time.Now(), 0)
	if len(plan.Remove) != 1 || plan.Remove[0].ChannelID != 60 {
		t.Fatalf("confirmed rank_out should be removed, got %+v", plan.Remove)
	}
	if len(plan.Add) != 1 || plan.Add[0].Channel.ChannelID != 50 {
		t.Fatalf("removal must be paired with a replacement, got %+v", plan.Add)
	}
}

func TestBuildPlanDwellProtectsFreshMetricDrop(t *testing.T) {
	spec := DefaultSpec()
	spec.TopN, spec.ScoreEnter, spec.ScoreExit = 1, 0.1, 0.1
	now := time.Now()

	bad := baseChannel()
	bad.ChannelID = 70
	bad.RecentSuccessRate = 1000 // 指标类：成功率跌破

	good := baseChannel()
	good.ChannelID = 71

	ranked := Rank([]Candidate{Evaluate(bad, spec, nil), Evaluate(good, spec, nil)})
	members := []MemberSnapshot{{
		ChannelID: 70, SnapRatio: bad.RealtimeRatioCNY, JoinedAt: now.Add(-time.Minute),
		PendingRemove: 5, // 即便已经确认多次，保护期内也不动
	}}

	plan := BuildPlan(1, 2, "m", 100, 3, ranked, members, spec, 0.30, 1, now, 10*time.Minute)
	if len(plan.Remove) != 0 {
		t.Fatalf("fresh member must be protected by dwell, got %+v", plan.Remove)
	}
	if len(plan.DeferredRemove) != 1 {
		t.Fatalf("expected the removal to be deferred, got %+v", plan.DeferredRemove)
	}

	// 渠道真的不可用：立即移出，不受保护期限制
	bad.ListingAvailability = 0
	ranked = Rank([]Candidate{Evaluate(bad, spec, nil), Evaluate(good, spec, nil)})
	plan = BuildPlan(1, 2, "m", 100, 3, ranked, members, spec, 0.30, 1, now, 10*time.Minute)
	if len(plan.Remove) != 1 || plan.Remove[0].ChannelID != 70 {
		t.Fatalf("unavailable member must be removed immediately, got %+v", plan.Remove)
	}
}

func TestPrioritiesDistinctAboveTen(t *testing.T) {
	ps := Priorities(15)
	if len(ps) != 15 {
		t.Fatalf("len = %d", len(ps))
	}
	if ps[0] != 100 || ps[len(ps)-1] != 10 {
		t.Fatalf("range = %v..%v, want 100..10", ps[0], ps[len(ps)-1])
	}
	seen := map[int]bool{}
	for _, p := range ps {
		if seen[p] {
			t.Fatalf("duplicate priority %d in %v", p, ps)
		}
		seen[p] = true
	}
	for i := 1; i < len(ps); i++ {
		if ps[i] >= ps[i-1] {
			t.Fatalf("not descending: %v", ps)
		}
	}
	// 3 条时保持设计里的 100/90/80
	if got := Priorities(3); got[0] != 100 || got[1] != 90 || got[2] != 80 {
		t.Fatalf("Priorities(3) = %v", got)
	}
}
