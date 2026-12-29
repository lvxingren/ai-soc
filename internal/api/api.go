// Package api HTTP 路由：事实口径 —— 存储不可用一律 503/降级标注，不返回伪造数据。
package api

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"ai-soc/internal/config"
	"ai-soc/internal/engine"
	"ai-soc/internal/ingest"
	"ai-soc/internal/model"
	"ai-soc/internal/store"
)

type API struct {
	p *engine.Platform
}

func New(p *engine.Platform) *API { return &API{p: p} }

func (a *API) Routes(mux *http.ServeMux) {
	// agent 通道：X-Agent-Token 共享令牌（不走控制台会话）。
	mux.HandleFunc("POST /api/ingest", a.ingest)
	mux.HandleFunc("POST /api/agent/heartbeat", a.heartbeat)
	mux.HandleFunc("GET /api/agent/config", a.agentConfigGet)
	// 公开面：探活（install.sh 依赖）+ 认证三件。
	mux.HandleFunc("GET /api/health", a.health)
	mux.HandleFunc("POST /api/login", a.login)
	mux.HandleFunc("POST /api/logout", a.logout)
	mux.HandleFunc("GET /api/session", a.session)
	// 控制台面：会话守卫（认证启用时）。
	mux.HandleFunc("GET /api/settings", a.guard(a.settingsGet))
	mux.HandleFunc("POST /api/settings", a.guard(a.settingsPost))
	mux.HandleFunc("GET /api/agent/configs", a.guard(a.agentConfigsList))
	mux.HandleFunc("POST /api/agent/config", a.guard(a.agentConfigPost))
	mux.HandleFunc("GET /api/agents", a.guard(a.agents))
	mux.HandleFunc("GET /api/events", a.guard(a.events))
	mux.HandleFunc("GET /api/event/", a.guard(a.eventByID))
	mux.HandleFunc("GET /api/stats", a.guard(a.stats))
	mux.HandleFunc("GET /api/signals", a.guard(a.signals))
	mux.HandleFunc("GET /api/alerts", a.guard(a.alerts))
	mux.HandleFunc("GET /api/dlq", a.guard(a.dlq))
	mux.HandleFunc("POST /api/dlq/", a.guard(a.dlqReplay))
	mux.HandleFunc("GET /api/audit", a.guard(a.audit))
	mux.HandleFunc("GET /api/cases", a.guard(a.cases))
	mux.HandleFunc("GET /api/users", a.admin(a.usersList))
	mux.HandleFunc("POST /api/users", a.admin(a.usersSave))
	mux.HandleFunc("DELETE /api/users/", a.admin(a.usersDelete))
}

// guard 控制台会话守卫：认证未启用=放行（内网演示口径）；启用则需有效会话。
func (a *API) guard(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.p.Auth.Enabled() {
			if _, ok := a.p.Auth.Session(r); !ok {
				fail(w, 401, "未登录或会话过期")
				return
			}
		}
		h(w, r)
	}
}

// admin 账号管理仅 admin 角色。
func (a *API) admin(h http.HandlerFunc) http.HandlerFunc {
	return a.guard(func(w http.ResponseWriter, r *http.Request) {
		if a.p.Auth.Enabled() {
			sess, _ := a.p.Auth.Session(r)
			if sess.Role != "admin" {
				fail(w, 403, "仅 admin 可管理账号")
				return
			}
		}
		h(w, r)
	})
}

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	var b struct {
		User string `json:"user"`
		Pass string `json:"pass"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		fail(w, 400, "body 解析失败")
		return
	}
	u, err := a.p.Auth.Authenticate(b.User, b.Pass)
	if err != nil {
		// 登录失败留痕（不记口令）。
		a.p.Audit(b.User, "登录失败", err.Error()+" from "+r.RemoteAddr)
		fail(w, 401, err.Error())
		return
	}
	a.p.Auth.NewSession(w, u)
	a.p.Audit(u.Username, "登录", "from "+r.RemoteAddr)
	writeJSON(w, 200, map[string]any{"username": u.Username, "role": u.Role})
}

func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	if sess, ok := a.p.Auth.Session(r); ok {
		a.p.Audit(sess.Username, "登出", "")
	}
	a.p.Auth.Logout(w, r)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) session(w http.ResponseWriter, r *http.Request) {
	c := a.p.C()
	if !a.p.Auth.Enabled() {
		writeJSON(w, 200, map[string]any{"username": "anonymous", "role": "admin",
			"auth_enabled": false, "appearance": c.Appearance})
		return
	}
	sess, ok := a.p.Auth.Session(r)
	if !ok {
		fail(w, 401, "未登录或会话过期")
		return
	}
	writeJSON(w, 200, map[string]any{"username": sess.Username, "role": sess.Role,
		"auth_enabled": true, "appearance": c.Appearance})
}

func (a *API) usersList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"users": a.p.Auth.Users()})
}

func (a *API) usersSave(w http.ResponseWriter, r *http.Request) {
	var b struct{ Username, Password, Role string }
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		fail(w, 400, "body 解析失败")
		return
	}
	if err := a.p.Auth.SaveUser(b.Username, b.Password, b.Role); err != nil {
		fail(w, 400, err.Error())
		return
	}
	sess, _ := a.p.Auth.Session(r)
	a.p.Audit(sess.Username, "账号保存", b.Username+" role="+b.Role)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) usersDelete(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/api/users/")
	if err := a.p.Auth.DeleteUser(name); err != nil {
		fail(w, 400, err.Error())
		return
	}
	sess, _ := a.p.Auth.Session(r)
	a.p.Audit(sess.Username, "账号删除", name)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func (a *API) auth(r *http.Request) bool {
	tok := a.p.C().Ingest.Token
	return tok == "" || r.Header.Get("X-Agent-Token") == tok
}

func (a *API) ingest(w http.ResponseWriter, r *http.Request) {
	if !a.auth(r) {
		fail(w, 401, "agent token 无效")
		return
	}
	var b struct {
		AgentID  string          `json:"agent_id"`
		Hostname string          `json:"hostname"`
		Records  []ingest.Record `json:"records"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		fail(w, 400, "批次解析失败: "+err.Error())
		return
	}
	res, err := a.p.Ingest.Handle(b.AgentID, b.Records)
	if err != nil {
		fail(w, 503, err.Error())
		return
	}
	writeJSON(w, 200, res)
}

func (a *API) heartbeat(w http.ResponseWriter, r *http.Request) {
	if !a.auth(r) {
		fail(w, 401, "agent token 无效")
		return
	}
	var st model.AgentState
	if err := json.NewDecoder(r.Body).Decode(&st); err != nil {
		fail(w, 400, "心跳解析失败: "+err.Error())
		return
	}
	a.p.Heartbeat(st)
	writeJSON(w, 200, map[string]string{"ok": "true"})
}

func (a *API) health(w http.ResponseWriter, r *http.Request) {
	ok, serr := a.p.StoreStatus()
	deg, derr := a.p.Detect.Degraded()
	writeJSON(w, 200, map[string]any{
		"store_ok": ok, "store_err": serr, "store_enabled": a.p.Store.Enabled(),
		"detectdegraded": deg, "detect_err": derr,
		"agents":         len(a.p.Agents()),
		"clean_rule_ver": a.p.C().CleanRuleVer, "detect_rule_ver": a.p.C().DetectRuleVer,
		"server_time":  time.Now(),
		"kafka":        a.p.Kafka.Status(),
		"auth_enabled": a.p.Auth.Enabled(),
	})
}

// ---- 设置页：分面板保存、热应用、落盘（easm 惯例） ----

func (a *API) settingsGet(w http.ResponseWriter, r *http.Request) {
	c := *a.p.C()
	passSet := c.ClickHouse.Password != ""
	c.ClickHouse.Password = ""
	writeJSON(w, 200, map[string]any{
		"config": c, "password_set": passSet,
		"config_path": a.p.ConfigPath(), "kafka": a.p.Kafka.Status(),
	})
}

type settingsBody struct {
	ClickHouse    *config.ClickHouse `json:"clickhouse"`
	Kafka         *config.Kafka      `json:"kafka"`
	Detect        *config.Detect     `json:"detect"`
	Query         *config.Query      `json:"query"`
	Ingest        *config.Ingest     `json:"ingest"`
	Auth          *config.Auth       `json:"auth"`
	Appearance    *config.Appearance `json:"appearance"`
	RetentionDays *int               `json:"retention_days"`
}

func (a *API) settingsPost(w http.ResponseWriter, r *http.Request) {
	var b settingsBody
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		fail(w, 400, "body 解析失败")
		return
	}
	old := a.p.C()
	nc := *old
	if b.ClickHouse != nil {
		nc.ClickHouse = *b.ClickHouse
		if nc.ClickHouse.Password == "" {
			nc.ClickHouse.Password = old.ClickHouse.Password // 留空=保留原密码
		}
	}
	if b.Kafka != nil {
		nc.Kafka = *b.Kafka
	}
	if b.Detect != nil {
		nc.Detect = *b.Detect
	}
	if b.Query != nil {
		nc.Query = *b.Query
	}
	if b.Ingest != nil {
		nc.Ingest = *b.Ingest
	}
	if b.Auth != nil {
		nc.Auth = *b.Auth
	}
	if b.Appearance != nil {
		nc.Appearance = *b.Appearance
	}
	if b.RetentionDays != nil {
		nc.RetentionDays = *b.RetentionDays
	}
	if err := config.Normalize(&nc); err != nil {
		fail(w, 400, err.Error())
		return
	}
	if err := a.p.Reload(&nc); err != nil {
		fail(w, 500, err.Error())
		return
	}
	saved := ""
	if a.p.ConfigPath() != "" {
		if err := nc.Save(a.p.ConfigPath()); err != nil {
			fail(w, 500, "配置落盘失败: "+err.Error())
			return
		}
		saved = a.p.ConfigPath()
	}
	a.p.Audit("console", "settings_save", saved)
	writeJSON(w, 200, map[string]any{"ok": true, "saved_to": saved})
}

// ---- agent 配置中心 ----

func (a *API) agentConfigGet(w http.ResponseWriter, r *http.Request) {
	if tok := a.p.C().Ingest.Token; tok != "" && r.Header.Get("X-Agent-Token") != tok {
		fail(w, 401, "agent token 无效")
		return
	}
	ac, ok := a.p.AgentConfig(r.URL.Query().Get("agent_id"))
	if !ok {
		fail(w, 404, "该 agent 无平台配置，沿用本地配置")
		return
	}
	writeJSON(w, 200, ac)
}

func (a *API) agentConfigsList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"configs": a.p.AgentConfigs(), "agents": a.p.Agents()})
}

func (a *API) agentConfigPost(w http.ResponseWriter, r *http.Request) {
	var ac model.AgentConfig
	if err := json.NewDecoder(r.Body).Decode(&ac); err != nil {
		fail(w, 400, "body 解析失败")
		return
	}
	if err := a.p.SaveAgentConfig(ac); err != nil {
		fail(w, 400, err.Error())
		return
	}
	saved, _ := a.p.AgentConfig(ac.AgentID)
	a.p.Audit("console", "agent_config_save", ac.AgentID)
	writeJSON(w, 200, map[string]any{"ok": true, "updated_at": saved.UpdatedAt})
}

func (a *API) agents(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, a.p.Agents())
}

// rangeLimit 查询纪律：默认窗 + 最大窗 + 上限强制。
func (a *API) rangeLimit(r *http.Request) (time.Time, time.Time, int) {
	now := time.Now()
	from, to := now.Add(-a.p.C().DefaultRangeD), now
	if v := r.URL.Query().Get("from"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			from = t
		}
	}
	if v := r.URL.Query().Get("to"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			to = t
		}
	}
	if to.Sub(from) > a.p.C().MaxRangeD {
		from = to.Add(-a.p.C().MaxRangeD)
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > a.p.C().Query.MaxLimit {
		limit = a.p.C().Query.MaxLimit
	}
	return from, to, limit
}

func (a *API) events(w http.ResponseWriter, r *http.Request) {
	from, to, limit := a.rangeLimit(r)
	q := r.URL.Query()
	f := store.Filter{Source: q.Get("source"), Layer: q.Get("layer"), Tuple5: q.Get("tuple5"), Class: q.Get("class"), From: from, To: to, Limit: limit}
	evs, err := a.p.Store.QueryEvents(f)
	if err != nil {
		fail(w, 503, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"events": evs, "from": from, "to": to, "limit": limit})
}

func (a *API) eventByID(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseUint(strings.TrimPrefix(r.URL.Path, "/api/event/"), 10, 64)
	if err != nil {
		fail(w, 400, "event_id 非法")
		return
	}
	ev, err := a.p.Store.EventByID(id)
	if err != nil {
		if strings.Contains(err.Error(), "不存在") {
			fail(w, 404, err.Error())
		} else {
			fail(w, 503, err.Error())
		}
		return
	}
	writeJSON(w, 200, ev)
}

func (a *API) stats(w http.ResponseWriter, r *http.Request) {
	from, to, _ := a.rangeLimit(r)
	mem := a.p.Ingest.Stats()
	ok, serr := a.p.StoreStatus()
	out := map[string]any{"store_ok": ok, "store_err": serr, "clean_memory": mem, "from": from, "to": to}
	if ok {
		byFormat, tupleOK, total, maskHits, err := a.p.Store.CleanStats(from, to)
		if err == nil {
			out["clean"] = map[string]any{"by_format": byFormat, "tuple_ok": tupleOK, "total": total, "mask_hits": maskHits}
		}
		if rates, err := a.p.Store.SourceRates(from, to); err == nil {
			out["sources"] = rates
		}
		if n, err := a.p.Store.CountEvents(from, to); err == nil {
			out["total"] = n
		}
	}
	writeJSON(w, 200, out)
}

func (a *API) signals(w http.ResponseWriter, r *http.Request) {
	deg, derr := a.p.Detect.Degraded()
	as := append(a.p.Detect.Alerts(), a.p.Alerts()...)
	sort.Slice(as, func(i, j int) bool { return as[i].Ts.After(as[j].Ts) })
	writeJSON(w, 200, map[string]any{
		"degraded": deg, "err": derr,
		"signals": a.p.Detect.Signals(), "alerts": as,
	})
}

func (a *API) alerts(w http.ResponseWriter, r *http.Request) {
	_, _, limit := a.rangeLimit(r)
	if as, err := a.p.Store.ListAlerts(limit); err == nil {
		writeJSON(w, 200, map[string]any{"store_ok": true, "alerts": as})
		return
	}
	as := append(a.p.Detect.Alerts(), a.p.Alerts()...)
	sort.Slice(as, func(i, j int) bool { return as[i].Ts.After(as[j].Ts) })
	if len(as) > limit {
		as = as[:limit]
	}
	writeJSON(w, 200, map[string]any{"store_ok": false, "alerts": as})
}

func (a *API) dlq(w http.ResponseWriter, r *http.Request) {
	_, _, limit := a.rangeLimit(r)
	items, err := a.p.Store.ListDLQ(limit)
	if err != nil {
		fail(w, 503, err.Error())
		return
	}
	writeJSON(w, 200, items)
}

func (a *API) dlqReplay(w http.ResponseWriter, r *http.Request) {
	if !strings.HasSuffix(r.URL.Path, "/replay") {
		fail(w, 404, "not found")
		return
	}
	idStr := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/dlq/"), "/replay")
	id, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil {
		fail(w, 400, "dlq id 非法")
		return
	}
	items, err := a.p.Store.ListDLQ(500)
	if err != nil {
		fail(w, 503, err.Error())
		return
	}
	var item *model.DLQItem
	for i := range items {
		if items[i].ID == id {
			item = &items[i]
			break
		}
	}
	if item == nil {
		fail(w, 404, "dlq 不存在")
		return
	}
	if err := a.p.Ingest.Replay(*item); err != nil {
		fail(w, 422, err.Error())
		return
	}
	a.p.Audit("console", "dlq_replay", strconv.FormatUint(id, 10))
	writeJSON(w, 200, map[string]string{"ok": "true"})
}

func (a *API) audit(w http.ResponseWriter, r *http.Request) {
	_, _, limit := a.rangeLimit(r)
	es, err := a.p.Store.ListAudit(limit)
	if err != nil {
		// 存储不可用：内存审计环兑底（登录/设置等操作不丢痕）。
		as := a.p.AuditRecent()
		if len(as) > limit {
			as = as[:limit]
		}
		writeJSON(w, 200, map[string]any{"store_ok": false, "entries": as})
		return
	}
	writeJSON(w, 200, map[string]any{"store_ok": true, "entries": es})
}

func (a *API) cases(w http.ResponseWriter, r *http.Request) {
	cs := a.p.Verdict.Cases()
	sort.Slice(cs, func(i, j int) bool { return cs[i].UpdatedAt.After(cs[j].UpdatedAt) })
	writeJSON(w, 200, cs)
}
