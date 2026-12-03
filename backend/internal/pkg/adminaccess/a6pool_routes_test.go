package adminaccess

import "testing"

func TestA6ErrorPermissionsAreSeparated(t *testing.T) {
	cases := []struct{ method, path, permission string }{
		{"GET", "/a6pool/channel-error-stats", "a6pool.errors.read"},
		{"GET", "/a6pool/log-sync-status", "a6pool.errors.read"},
		{"GET", "/a6pool/blacklist", "a6pool.errors.read"},
		{"POST", "/a6pool/log-sync", "a6pool.errors.sync"},
		{"POST", "/a6pool/blacklist", "a6pool.blacklist.write"},
		{"PUT", "/a6pool/blacklist/:id", "a6pool.blacklist.write"},
	}
	for _, tc := range cases {
		for _, permission := range []string{"", "a6pool.errors.read", "a6pool.errors.sync", "a6pool.blacklist.write"} {
			got := RouteAllowed(Policy{GlobalPermissions: []string{permission}}, tc.method, "/api/v1/admin"+tc.path)
			if got != (permission == tc.permission) {
				t.Errorf("permission=%q route=%s %s allowed=%v", permission, tc.method, tc.path, got)
			}
		}
	}
}
