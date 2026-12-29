package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"ai-soc/internal/config"
	"ai-soc/internal/engine"
)

// 认证启用时：控制台路由 401 兜底、登录发会话、agent 通道不受会话影响。
func TestAuthGuardAndLogin(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Auth.Enabled = true
	p := engine.New(cfg, filepath.Join(t.TempDir(), "config.json"))
	mux := http.NewServeMux()
	New(p).Routes(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := srv.Client() // 不自动带 cookie  jar：手动控制

	// 未登录：控制台 401。
	r, err := client.Get(srv.URL + "/api/settings")
	if err != nil || r.StatusCode != 401 {
		t.Fatalf("未登录 settings 应 401, got %v %v", r.StatusCode, err)
	}
	// 健康探活公开（install.sh 依赖）。
	r, _ = client.Get(srv.URL + "/api/health")
	if r.StatusCode != 200 {
		t.Fatalf("health 应公开 200, got %d", r.StatusCode)
	}
	// agent 通道无会话也放行（token 留空口径）。
	r, _ = client.Post(srv.URL+"/api/agent/heartbeat", "application/json", strings.NewReader(`{"agent_id":"t1"}`))
	if r.StatusCode != 200 {
		t.Fatalf("agent heartbeat 不应受会话守卫, got %d", r.StatusCode)
	}
	// 错误口令 401。
	r, _ = client.Post(srv.URL+"/api/login", "application/json", strings.NewReader(`{"user":"admin","pass":"nope"}`))
	if r.StatusCode != 401 {
		t.Fatalf("错误口令应 401, got %d", r.StatusCode)
	}
	// 引导账号登录 → cookie。
	r, err = client.Post(srv.URL+"/api/login", "application/json", strings.NewReader(`{"user":"admin","pass":"admin123"}`))
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("引导登录失败: %v %v", r.StatusCode, err)
	}
	var sid *http.Cookie
	for _, c := range r.Cookies() {
		if c.Name == "aisoc_sid" {
			sid = c
		}
	}
	if sid == nil {
		t.Fatal("登录未发放 aisoc_sid")
	}
	// 带会话：settings 200 且含 auth/appearance 段。
	req, _ := http.NewRequest("GET", srv.URL+"/api/settings", nil)
	req.AddCookie(sid)
	r, _ = client.Do(req)
	if r.StatusCode != 200 {
		t.Fatalf("带会话 settings 应 200, got %d", r.StatusCode)
	}
	var body struct {
		Config struct {
			Auth       config.Auth       `json:"auth"`
			Appearance config.Appearance `json:"appearance"`
		} `json:"config"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if !body.Config.Auth.Enabled || body.Config.Appearance.Theme == "" {
		t.Fatalf("settings 应含 auth/appearance: %+v", body.Config)
	}
	// 账号管理：admin 可列；operator 403。
	r, _ = client.Do(req)
	_ = r.Body.Close()
	req2, _ := http.NewRequest("GET", srv.URL+"/api/users", nil)
	req2.AddCookie(sid)
	r, _ = client.Do(req2)
	if r.StatusCode != 200 {
		t.Fatalf("admin 列账号应 200, got %d", r.StatusCode)
	}
	// 建 operator 并登录 → 列账号 403。
	req3, _ := http.NewRequest("POST", srv.URL+"/api/users", strings.NewReader(`{"username":"op1","password":"pass1234","role":"operator"}`))
	req3.AddCookie(sid)
	req3.Header.Set("Content-Type", "application/json")
	r, _ = client.Do(req3)
	if r.StatusCode != 200 {
		t.Fatalf("admin 建账号应 200, got %d", r.StatusCode)
	}
	r, _ = client.Post(srv.URL+"/api/login", "application/json", strings.NewReader(`{"user":"op1","pass":"pass1234"}`))
	var opSid *http.Cookie
	for _, c := range r.Cookies() {
		if c.Name == "aisoc_sid" {
			opSid = c
		}
	}
	req4, _ := http.NewRequest("GET", srv.URL+"/api/users", nil)
	req4.AddCookie(opSid)
	r, _ = client.Do(req4)
	if r.StatusCode != 403 {
		t.Fatalf("operator 列账号应 403, got %d", r.StatusCode)
	}
	// 登出后会话失效。
	req5, _ := http.NewRequest("POST", srv.URL+"/api/logout", nil)
	req5.AddCookie(sid)
	r, _ = client.Do(req5)
	if r.StatusCode != 200 {
		t.Fatalf("登出应 200, got %d", r.StatusCode)
	}
	req6, _ := http.NewRequest("GET", srv.URL+"/api/settings", nil)
	req6.AddCookie(sid)
	r, _ = client.Do(req6)
	if r.StatusCode != 401 {
		t.Fatalf("登出后 settings 应 401, got %d", r.StatusCode)
	}
}

// 认证关闭：控制台免登录（内网演示口径）。
func TestAuthDisabledOpen(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Auth.Enabled = false
	p := engine.New(cfg, filepath.Join(t.TempDir(), "config.json"))
	mux := http.NewServeMux()
	New(p).Routes(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	r, err := srv.Client().Get(srv.URL + "/api/settings")
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("认证关闭时 settings 应免登录 200, got %v %v", r.StatusCode, err)
	}
}