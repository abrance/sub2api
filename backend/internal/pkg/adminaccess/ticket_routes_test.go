package adminaccess

import "testing"

// 工单路由的读写分离是管理端唯一的安全边界：读权限密钥不能借回复接口写库。
// RouteAllowed 收到的是 Gin 的 c.FullPath()，即含 :id 的路由模板而非解析后的真实路径。
func TestTicketRoutesSplitReadAndWrite(t *testing.T) {
	read := Policy{GlobalPermissions: []string{"tickets.read"}}
	write := Policy{GlobalPermissions: []string{"tickets.write"}}

	readRoutes := []struct{ method, path string }{
		{"GET", "/api/v1/admin/tickets"},
		{"GET", "/api/v1/admin/tickets/stats"},
		{"GET", "/api/v1/admin/tickets/:id"},
	}
	for _, r := range readRoutes {
		if !RouteAllowed(read, r.method, r.path) {
			t.Errorf("读取权限应允许 %s %s", r.method, r.path)
		}
		if RouteAllowed(write, r.method, r.path) {
			t.Errorf("写权限不应放行读取路由 %s %s", r.method, r.path)
		}
	}

	writeRoutes := []struct{ method, path string }{
		{"POST", "/api/v1/admin/tickets/:id/messages"},
		{"PATCH", "/api/v1/admin/tickets/:id"},
	}
	for _, r := range writeRoutes {
		if !RouteAllowed(write, r.method, r.path) {
			t.Errorf("写权限应允许 %s %s", r.method, r.path)
		}
		if RouteAllowed(read, r.method, r.path) {
			t.Errorf("只读密钥不得写入 %s %s", r.method, r.path)
		}
	}

	if RouteAllowed(Policy{}, "GET", "/api/v1/admin/tickets") {
		t.Error("无工单权限的密钥必须被拒绝")
	}
	if !RouteAllowed(Policy{FullAccess: true}, "GET", "/api/v1/admin/tickets") {
		t.Error("全权限管理密钥必须放行")
	}
}
