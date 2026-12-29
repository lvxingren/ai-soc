// Package engine 平台装配：store/detect/verdict/ingest/kafka 接线 + agent 注册表/配置中心 + 巡检 + 设置热重载。
package engine

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"ai-soc/internal/auth"
	"ai-soc/internal/config"
	"ai-soc/internal/detect"
	"ai-soc/internal/ingest"
	"ai-soc/internal/kafka"
	"ai-soc/internal/model"
	"ai-soc/internal/store"
	"ai-soc/internal/verdict"
)

type Platform struct {
	cfgPath string
	Store   *store.Store
	Detect  *detect.Detector
	Verdict *verdict.Engine
	Ingest  *ingest.Service
	Kafka   *kafka.Consumer
	Auth    *auth.Service

	mu        sync.Mutex
	cfg       *config.Config
	agents    map[string]model.AgentState
	agentCfgs map[string]model.AgentConfig
	alerts    []model.Alert
	audit     []model.AuditEntry
	storeErr  string
	stop      chan struct{}
	wg        sync.WaitGroup
}

func New(cfg *config.Config, cfgPath string) *Platform {
	p := &Platform{
		cfgPath: cfgPath, cfg: cfg, Store: store.New(cfg),
		agents: map[string]model.AgentState{}, agentCfgs: map[string]model.AgentConfig{},
		stop: make(chan struct{}),
	}
	p.Detect = detect.New(cfg, p.Store)
	p.Verdict = verdict.New(cfg.DetectRuleVer, p.emitAlert)
	p.Ingest = ingest.New(cfg, p.Store, p.Detect, p.Verdict)
	p.Kafka = kafka.New(p.Ingest)
	p.loadAgentCfgs()
	asvc, err := auth.New(cfg.Auth, filepath.Join(p.cfgDir(), "auth-users.json"))
	if err != nil {
		// 用户库损坏/不可写：降级为内存态引导（认证仍生效，持久化丢失如实日志）。
		log.Printf("auth 用户库初始化失败，降级内存态: %v", err)
		asvc, _ = auth.New(cfg.Auth, "")
	}
	p.Auth = asvc
	return p
}

// C 配置快照读（设置热重载时指针替换）。
func (p *Platform) C() *config.Config {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

func (p *Platform) ConfigPath() string { return p.cfgPath }

// Reload 设置页保存后热应用：存储重连、检测/接收参数更新、kafka 重启。
func (p *Platform) Reload(nc *config.Config) error {
	p.mu.Lock()
	p.cfg = nc
	p.mu.Unlock()
	p.Store.Reconfigure(nc.ClickHouse, nc.RetentionDays)
	if err := p.Store.Init(); err != nil {
		p.mu.Lock()
		p.storeErr = err.Error()
		p.mu.Unlock()
	}
	p.Detect.Reconfigure(nc)
	p.Ingest.Reconfigure(nc)
	p.Auth.Reconfigure(nc.Auth)
	p.Kafka.Start(nc.Kafka)
	return nil
}

func (p *Platform) emitAlert(a model.Alert) {
	p.mu.Lock()
	p.alerts = append(p.alerts, a)
	if len(p.alerts) > 500 {
		p.alerts = p.alerts[len(p.alerts)-500:]
	}
	p.mu.Unlock()
	go p.Store.InsertAlert(a)
}

func (p *Platform) Alerts() []model.Alert {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]model.Alert, len(p.alerts))
	copy(out, p.alerts)
	return out
}

// Heartbeat agent 心跳事实登记（内存即时可见 + CH 持久化尽力而为）。
func (p *Platform) Heartbeat(a model.AgentState) {
	a.LastBeat = time.Now()
	p.mu.Lock()
	p.agents[a.AgentID] = a
	p.mu.Unlock()
	go p.Store.UpsertAgent(a)
}

func (p *Platform) Agents() []model.AgentState {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]model.AgentState, 0, len(p.agents))
	for _, a := range p.agents {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AgentID < out[j].AgentID })
	return out
}

// ---- agent 配置中心（agent-configs.json 落盘，CH 未连接时也可用） ----

func (p *Platform) agentCfgPath() string {
	return filepath.Join(p.cfgDir(), "agent-configs.json")
}

func (p *Platform) cfgDir() string {
	if p.cfgPath == "" {
		return "."
	}
	return filepath.Dir(p.cfgPath)
}

// Audit 操作留痕：内存环（存储未配置时不丢）+ 异步写 ClickHouse（配置后）。
func (p *Platform) Audit(actor, action, detail string) {
	p.mu.Lock()
	p.audit = append(p.audit, model.AuditEntry{Ts: time.Now(), Actor: actor, Action: action, Detail: detail})
	if len(p.audit) > 200 {
		p.audit = p.audit[len(p.audit)-200:]
	}
	p.mu.Unlock()
	go func() { _ = p.Store.InsertAudit(actor, action, detail) }()
}

// AuditRecent 内存审计环倒序（存储不可用时的兑底展示）。
func (p *Platform) AuditRecent() []model.AuditEntry {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := append([]model.AuditEntry(nil), p.audit...)
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func (p *Platform) loadAgentCfgs() {
	b, err := os.ReadFile(p.agentCfgPath())
	if err != nil {
		return
	}
	var m map[string]model.AgentConfig
	if json.Unmarshal(b, &m) == nil {
		p.agentCfgs = m
	}
}

func (p *Platform) SaveAgentConfig(ac model.AgentConfig) error {
	if ac.AgentID == "" {
		return fmt.Errorf("agent_id 必填")
	}
	for i, s := range ac.Sources {
		if s.Name == "" || s.Layer == "" {
			return fmt.Errorf("sources[%d] name/layer 必填", i)
		}
		if len(s.Paths) == 0 && len(s.Dirs) == 0 {
			return fmt.Errorf("sources[%d] paths/dirs 至少一项", i)
		}
	}
	ac.UpdatedAt = time.Now()
	p.mu.Lock()
	p.agentCfgs[ac.AgentID] = ac
	b, _ := json.MarshalIndent(p.agentCfgs, "", "  ")
	p.mu.Unlock()
	tmp := p.agentCfgPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p.agentCfgPath())
}

func (p *Platform) AgentConfig(id string) (model.AgentConfig, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ac, ok := p.agentCfgs[id]
	return ac, ok
}

func (p *Platform) AgentConfigs() []model.AgentConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]model.AgentConfig, 0, len(p.agentCfgs))
	for _, ac := range p.agentCfgs {
		out = append(out, ac)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AgentID < out[j].AgentID })
	return out
}

func (p *Platform) StoreStatus() (bool, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.storeErr == "", p.storeErr
}

// Start 建表（失败不致命：诚实降级）+ kafka 消费 + 巡检循环。
func (p *Platform) Start() {
	if err := p.Store.Init(); err != nil {
		p.mu.Lock()
		p.storeErr = err.Error()
		p.mu.Unlock()
	}
	p.Kafka.Start(p.C().Kafka)
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		t := time.NewTicker(p.C().TickPeriodD)
		defer t.Stop()
		for {
			select {
			case <-p.stop:
				return
			case now := <-t.C:
				err := p.Store.Health()
				p.mu.Lock()
				if err != nil {
					p.storeErr = err.Error()
				} else {
					p.storeErr = ""
				}
				p.mu.Unlock()
				p.Detect.Tick(now)
			}
		}
	}()
}

func (p *Platform) Stop() {
	p.Kafka.Stop()
	close(p.stop)
	p.wg.Wait()
}
