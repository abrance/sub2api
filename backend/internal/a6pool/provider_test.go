package a6pool

import "testing"

func TestDefaultBaseURL(t *testing.T) {
	t.Setenv("UPSTREAM_DEFAULT_BASE_URL", "")
	t.Setenv("A6POOL_DEFAULT_BASE_URL", "")
	if got := DefaultBaseURL(); got != "" {
		t.Fatalf("empty config -> %q, want empty", got)
	}

	t.Setenv("UPSTREAM_DEFAULT_BASE_URL", " https://example.test/ ")
	if got := DefaultBaseURL(); got != "https://example.test" {
		t.Fatalf("generic env -> %q", got)
	}

	// 通用变量优先于旧变量
	t.Setenv("A6POOL_DEFAULT_BASE_URL", "https://legacy.test")
	if got := DefaultBaseURL(); got != "https://example.test" {
		t.Fatalf("precedence broken: %q", got)
	}

	t.Setenv("UPSTREAM_DEFAULT_BASE_URL", "")
	if got := DefaultBaseURL(); got != "https://legacy.test" {
		t.Fatalf("legacy fallback -> %q", got)
	}
}
