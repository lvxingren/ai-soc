// Package auth 控制台认证：PBKDF2-SHA256 加盐口令、服务端会话 cookie、
// 登录失败锁定、用户库落盘。惯例对齐 easm-platform（pbkdf2-sha256$iter$salt$dk、
// 首次启用引导 admin/admin123、登录成功/失败均留痕由调用方审计）。
// agent 通道不走本包：仍用 X-Agent-Token 共享令牌。
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/pbkdf2"

	"ai-soc/internal/config"
)

const (
	pbkdf2Iter   = 120000
	cookieName   = "aisoc_sid"
	maxFails     = 5
	lockDuration = 60 * time.Second
)

// User 控制台账号（口令只存 PBKDF2 派生值）。
type User struct {
	Username  string    `json:"username"`
	PassHash  string    `json:"pass_hash"`
	Role      string    `json:"role"` // admin | operator
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	LastLogin time.Time `json:"last_login,omitempty"`
}

// Session 服务端会话（内存态：重启需重新登录）。
type Session struct {
	Username string
	Role     string
	Expires  time.Time
}

type failState struct {
	n     int
	until time.Time
}

// Service 认证服务：用户库落盘 auth-users.json，会话内存态。
type Service struct {
	mu       sync.Mutex
	path     string
	enabled  bool
	ttl      time.Duration
	users    map[string]*User
	sessions map[string]Session
	fails    map[string]*failState
}

// New 加载用户库；启用且无账号时引导 admin/admin123（easm 惯例，登录后应立即改密）。
func New(cfg config.Auth, path string) (*Service, error) {
	s := &Service{path: path, users: map[string]*User{},
		sessions: map[string]Session{}, fails: map[string]*failState{}}
	s.applyCfg(cfg)
	if path != "" {
		if b, err := os.ReadFile(path); err == nil {
			var list []User
			if err := json.Unmarshal(b, &list); err != nil {
				return nil, fmt.Errorf("用户库 %s 解析失败: %w", path, err)
			}
			for i := range list {
				u := list[i]
				s.users[u.Username] = &u
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	if s.enabled && len(s.users) == 0 {
		h, err := hashPassword("admin123")
		if err != nil {
			return nil, err
		}
		s.users["admin"] = &User{Username: "admin", PassHash: h, Role: "admin",
			Enabled: true, CreatedAt: time.Now()}
		if err := s.save(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Service) applyCfg(cfg config.Auth) {
	s.enabled = cfg.Enabled
	s.ttl = 12 * time.Hour
	if d, err := time.ParseDuration(cfg.SessionTTL); err == nil && d > 0 {
		s.ttl = d
	}
}

// Reconfigure 设置页热更新（启用开关/会话时长）。
func (s *Service) Reconfigure(cfg config.Auth) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applyCfg(cfg)
}

func (s *Service) Enabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.enabled
}

// Authenticate 校验口令；连续失败 5 次锁定 60s（按用户名计）。
func (s *Service) Authenticate(username, password string) (*User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.enabled {
		return nil, fmt.Errorf("认证未启用")
	}
	username = strings.TrimSpace(username)
	if f := s.fails[username]; f != nil && time.Now().Before(f.until) {
		return nil, fmt.Errorf("失败次数过多，账号锁定至 %s", f.until.Format("15:04:05"))
	}
	u := s.users[username]
	if u == nil || !u.Enabled || !verifyPassword(password, u.PassHash) {
		f := s.fails[username]
		if f == nil {
			f = &failState{}
			s.fails[username] = f
		}
		f.n++
		if f.n >= maxFails {
			f.until = time.Now().Add(lockDuration)
			f.n = 0
		}
		return nil, fmt.Errorf("用户名或密码错误")
	}
	delete(s.fails, username)
	u.LastLogin = time.Now()
	_ = s.save()
	cp := *u
	return &cp, nil
}

// NewSession 发放会话 cookie（HttpOnly/SameSite=Lax）。
func (s *Service) NewSession(w http.ResponseWriter, u *User) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return
	}
	tok := hex.EncodeToString(b)
	s.mu.Lock()
	s.sessions[tok] = Session{Username: u.Username, Role: u.Role, Expires: time.Now().Add(s.ttl)}
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: tok, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: int(s.ttl.Seconds())})
}

// Session 校验请求会话（过期即销毁）。
func (s *Service) Session(r *http.Request) (Session, bool) {
	c, err := r.Cookie(cookieName)
	if err != nil || c.Value == "" {
		return Session{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[c.Value]
	if !ok {
		return Session{}, false
	}
	if time.Now().After(sess.Expires) {
		delete(s.sessions, c.Value)
		return Session{}, false
	}
	return sess, true
}

// Logout 销毁会话并清 cookie。
func (s *Service) Logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		s.mu.Lock()
		delete(s.sessions, c.Value)
		s.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
}

// Users 账号列表（不出口令派生值）。
func (s *Service) Users() []User {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]User, 0, len(s.users))
	for _, u := range s.users {
		cp := *u
		cp.PassHash = ""
		out = append(out, cp)
	}
	return out
}

// SaveUser 新建/改密/改角色；用户名已存在即更新（口令留空=仅改角色/启用态由调用方语义决定，此处口令必填）。
func (s *Service) SaveUser(username, password, role string) error {
	username = strings.TrimSpace(username)
	if username == "" || len(username) > 64 || strings.ContainsAny(username, " \t\n\"'") {
		return fmt.Errorf("用户名非法（1-64 字符，不含空白与引号）")
	}
	if len(password) < 8 {
		return fmt.Errorf("口令至少 8 位")
	}
	if role != "admin" && role != "operator" {
		return fmt.Errorf("角色仅 admin/operator")
	}
	h, err := hashPassword(password)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if u := s.users[username]; u != nil {
		u.PassHash, u.Role = h, role
	} else {
		s.users[username] = &User{Username: username, PassHash: h, Role: role,
			Enabled: true, CreatedAt: time.Now()}
	}
	return s.save()
}

// DeleteUser 删除账号；禁止删掉最后一个启用的 admin（防锁死控制台）。
func (s *Service) DeleteUser(username string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.users[username]
	if u == nil {
		return fmt.Errorf("账号不存在: %s", username)
	}
	if u.Role == "admin" && u.Enabled {
		n := 0
		for _, x := range s.users {
			if x.Role == "admin" && x.Enabled {
				n++
			}
		}
		if n <= 1 {
			return fmt.Errorf("不能删除最后一个启用的 admin 账号")
		}
	}
	delete(s.users, username)
	return s.save()
}

func (s *Service) save() error {
	if s.path == "" {
		return nil
	}
	list := make([]User, 0, len(s.users))
	for _, u := range s.users {
		list = append(list, *u)
	}
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// ---- 口令派生（格式与 easm 一致：pbkdf2-sha256$iter$salt$dk） ----

func hashPassword(pw string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk := pbkdf2.Key([]byte(pw), salt, pbkdf2Iter, 32, sha256.New)
	return fmt.Sprintf("pbkdf2-sha256$%d$%x$%x", pbkdf2Iter, salt, dk), nil
}

func verifyPassword(pw, stored string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter <= 0 {
		return false
	}
	salt, err := hex.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := hex.DecodeString(parts[3])
	if err != nil {
		return false
	}
	dk := pbkdf2.Key([]byte(pw), salt, iter, len(want), sha256.New)
	return subtle.ConstantTimeCompare(dk, want) == 1
}
