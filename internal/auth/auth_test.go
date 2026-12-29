package auth

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"ai-soc/internal/config"
)

func newSvc(t *testing.T, enabled bool) *Service {
	t.Helper()
	s, err := New(config.Auth{Enabled: enabled, SessionTTL: "1h"}, filepath.Join(t.TempDir(), "auth-users.json"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestBootstrapLoginLock(t *testing.T) {
	s := newSvc(t, true)
	// 引导账号 admin/admin123（easm 惯例）。
	if _, err := s.Authenticate("admin", "admin123"); err != nil {
		t.Fatalf("引导账号登录失败: %v", err)
	}
	if _, err := s.Authenticate("admin", "wrong"); err == nil {
		t.Fatal("错误口令应拒绝")
	}
	// 连续失败锁定（引导登录已清零计数，再打 5 次）。
	for i := 0; i < 5; i++ {
		_, _ = s.Authenticate("admin", "wrong")
	}
	_, err := s.Authenticate("admin", "admin123")
	if err == nil || !strings.Contains(err.Error(), "锁定") {
		t.Fatalf("5 次失败后应锁定，got %v", err)
	}
}

func TestSessionCookieRoundtrip(t *testing.T) {
	s := newSvc(t, true)
	u, err := s.Authenticate("admin", "admin123")
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.NewSession(rec, u)
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly {
		t.Fatalf("会话 cookie 缺失或非 HttpOnly: %+v", cookies)
	}
	r := httptest.NewRequest("GET", "/api/settings", nil)
	r.AddCookie(cookies[0])
	sess, ok := s.Session(r)
	if !ok || sess.Username != "admin" || sess.Role != "admin" {
		t.Fatalf("会话校验失败: %+v ok=%v", sess, ok)
	}
	// 登出后会话失效。
	rec2 := httptest.NewRecorder()
	s.Logout(rec2, r)
	if _, ok := s.Session(r); ok {
		t.Fatal("登出后会话应失效")
	}
}

func TestUsersManageGuard(t *testing.T) {
	s := newSvc(t, true)
	if err := s.SaveUser("op1", "pass1234", "operator"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveUser("op1", "short", "operator"); err == nil {
		t.Fatal("短口令应拒绝")
	}
	if err := s.DeleteUser("admin"); err == nil {
		t.Fatal("最后一个启用 admin 不可删")
	}
	if err := s.SaveUser("admin2", "pass1234", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser("admin"); err != nil {
		t.Fatalf("存在第二个 admin 时应可删: %v", err)
	}
	if err := s.DeleteUser("op1"); err != nil {
		t.Fatal(err)
	}
	// 落盘恢复：新实例读同路径。
	s2, err := New(config.Auth{Enabled: true}, s.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Authenticate("admin2", "pass1234"); err != nil {
		t.Fatalf("用户库落盘恢复失败: %v", err)
	}
	for _, u := range s2.Users() {
		if u.PassHash != "" {
			t.Fatal("Users() 不应出口令派生值")
		}
	}
}

func TestDisabledAndReload(t *testing.T) {
	s := newSvc(t, false)
	if _, err := s.Authenticate("admin", "admin123"); err == nil {
		t.Fatal("认证未启用时 Authenticate 应报错（控制台走免登录口径）")
	}
	s.Reconfigure(config.Auth{Enabled: true, SessionTTL: "2h"})
	if !s.Enabled() {
		t.Fatal("Reconfigure 启用未生效")
	}
	// 启用后无账号文件（本实例 path 有文件但引导发生在 New 时 enabled=false）→ 内存无账号，登录拒绝。
	if _, err := s.Authenticate("admin", "admin123"); err == nil {
		t.Fatal("无账号时登录应拒绝")
	}
}

func TestVerifyPasswordFormat(t *testing.T) {
	h, err := hashPassword("abc12345")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "pbkdf2-sha256$120000$") {
		t.Fatalf("派生格式与 easm 不一致: %s", h)
	}
	if !verifyPassword("abc12345", h) || verifyPassword("abc12345x", h) {
		t.Fatal("PBKDF2 校验错误")
	}
	if verifyPassword("x", "garbage") {
		t.Fatal("坏格式应拒绝")
	}
}

