package domain

import "testing"

func TestCanTransitionMatrix(t *testing.T) {
	statuses := []string{
		TicketStatusOpen,
		TicketStatusProcessing,
		TicketStatusResolved,
		TicketStatusClosed,
	}
	// 期望矩阵必须与 design D2 状态表逐格一致。
	allowed := map[string]map[string]bool{
		TicketStatusOpen: {
			TicketStatusProcessing: true,
			TicketStatusResolved:   true,
			TicketStatusClosed:     true,
		},
		TicketStatusProcessing: {
			TicketStatusResolved: true,
			TicketStatusClosed:   true,
		},
		TicketStatusResolved: {
			TicketStatusOpen:   true,
			TicketStatusClosed: true,
		},
		TicketStatusClosed: {},
	}

	for _, from := range statuses {
		for _, to := range statuses {
			want := allowed[from][to]
			if got := CanTransition(from, to); got != want {
				t.Fatalf("CanTransition(%q, %q) = %v, want %v", from, to, got, want)
			}
		}
	}
}

func TestCanTransitionRejectsUnknownStatus(t *testing.T) {
	cases := []struct{ from, to string }{
		{"", TicketStatusOpen},
		{"bogus", TicketStatusOpen},
		{TicketStatusOpen, "bogus"},
		{TicketStatusOpen, ""},
	}
	for _, tc := range cases {
		if CanTransition(tc.from, tc.to) {
			t.Fatalf("CanTransition(%q, %q) = true, want false", tc.from, tc.to)
		}
	}
}

func TestCanTransitionClosedIsTerminal(t *testing.T) {
	for _, to := range []string{TicketStatusOpen, TicketStatusProcessing, TicketStatusResolved} {
		if CanTransition(TicketStatusClosed, to) {
			t.Fatalf("closed should not transition to %q", to)
		}
	}
}

func TestIsValidTicketCategory(t *testing.T) {
	for _, c := range []string{TicketCategoryRecharge, TicketCategoryQuota, TicketCategoryAPIKey, TicketCategoryAPIError, TicketCategoryOther} {
		if !IsValidTicketCategory(c) {
			t.Fatalf("category %q should be valid", c)
		}
	}
	for _, c := range []string{"", "billing", "RECHARGE", "other "} {
		if IsValidTicketCategory(c) {
			t.Fatalf("category %q should be invalid", c)
		}
	}
}

func TestNormalizeTicketCategory(t *testing.T) {
	if got := NormalizeTicketCategory("  "); got != TicketCategoryOther {
		t.Fatalf("blank category normalized to %q, want %q", got, TicketCategoryOther)
	}
	if got := NormalizeTicketCategory(" quota "); got != TicketCategoryQuota {
		t.Fatalf("padded category normalized to %q, want %q", got, TicketCategoryQuota)
	}
}

func TestIsValidTicketStatus(t *testing.T) {
	for _, s := range []string{TicketStatusOpen, TicketStatusProcessing, TicketStatusResolved, TicketStatusClosed} {
		if !IsValidTicketStatus(s) {
			t.Fatalf("status %q should be valid", s)
		}
	}
	for _, s := range []string{"", "pending", "OPEN"} {
		if IsValidTicketStatus(s) {
			t.Fatalf("status %q should be invalid", s)
		}
	}
}
