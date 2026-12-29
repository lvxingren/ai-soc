package engine

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"ai-soc/internal/config"
	"ai-soc/internal/ingest"
	"ai-soc/internal/model"
	"ai-soc/internal/testutil"
)

// 设置热重载：CH 从留空到指向 mock → store 由未配置变可用，无需重启进程。
func TestReloadStore(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	p := New(cfg, filepath.Join(dir, "config.json"))
	defer p.Stop()
	if p.Store.Enabled() {
		t.Fatal("初始应未配置")
	}
	ch := testutil.NewCH()
	defer ch.Close()
	nc := *cfg
	nc.ClickHouse.URL = ch.URL()
	if err := p.Reload(&nc); err != nil {
		t.Fatal(err)
	}
	if !p.Store.Enabled() || p.Store.Health() != nil {
		t.Fatal("热重载后存储应可用")
	}
	// 设置落盘
	if err := nc.Save(filepath.Join(dir, "config.json")); err != nil {
		t.Fatal(err)
	}
	back, err := config.Load(filepath.Join(dir, "config.json"))
	if err != nil || back.ClickHouse.URL != ch.URL() {
		t.Fatalf("落盘回读不一致: %v", err)
	}
}

// agent 配置中心：保存→落盘→新实例加载→下发内容一致。
func TestAgentConfigCenter(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	p := New(cfg, filepath.Join(dir, "config.json"))
	defer p.Stop()
	ac := model.AgentConfig{AgentID: "host-1", Sources: []model.AgentSource{
		{Name: "nginx", Layer: "host", Paths: []string{"/var/log/nginx/access.log"}},
	}, BatchSize: 300, FlushInterval: "1s"}
	if err := p.SaveAgentConfig(ac); err != nil {
		t.Fatal(err)
	}
	got, ok := p.AgentConfig("host-1")
	if !ok || got.BatchSize != 300 || len(got.Sources) != 1 {
		t.Fatalf("下发内容不符: %+v", got)
	}
	// 校验：缺 paths/dirs 拒绝
	bad := model.AgentConfig{AgentID: "x", Sources: []model.AgentSource{{Name: "a", Layer: "waf"}}}
	if err := p.SaveAgentConfig(bad); err == nil {
		t.Fatal("空采集路径应拒绝")
	}
	// 新进程实例从磁盘恢复
	p2 := New(cfg, filepath.Join(dir, "config.json"))
	defer p2.Stop()
	if g2, ok := p2.AgentConfig("host-1"); !ok || g2.BatchSize != 300 {
		t.Fatal("agent 配置未落盘恢复")
	}
}

// kafka 消息解码 → 直接清洗入库（与 HTTP 通道同链路）。
func TestKafkaHandleToStore(t *testing.T) {
	ch := testutil.NewCH()
	defer ch.Close()
	cfg := config.DefaultConfig()
	cfg.ClickHouse.URL = ch.URL()
	p := New(cfg, "")
	defer p.Stop()
	msg := `{"agent_id":"pipe-1","records":[{"source":"waf-k","layer":"waf","file":"topic","offset":1,"raw":"{\"ts\":\"2026-12-28T10:00:00Z\",\"src_ip\":\"9.9.9.9\",\"src_port\":1,\"dst_ip\":\"10.0.0.9\",\"dst_port\":443,\"protocol\":\"tcp\",\"action\":\"block\",\"uri\":\"/x\"}"}]}`
	// 直接调 consumer.handle 等价路径：ingest.Handle
	var b struct {
		AgentID string          `json:"agent_id"`
		Records []ingest.Record `json:"records"`
	}
	if err := json.Unmarshal([]byte(msg), &b); err != nil {
		t.Fatal(err)
	}
	res, err := p.Ingest.Handle(b.AgentID, b.Records)
	if err != nil || res.Accepted != 1 {
		t.Fatalf("kafka 链路入库失败: %+v %v", res, err)
	}
	if len(ch.Rows("events")) != 1 {
		t.Fatal("kafka 消息未入 events 表")
	}
}

// 心跳→注册表→API 列表事实一致。
func TestHeartbeatRegistry(t *testing.T) {
	cfg := config.DefaultConfig()
	p := New(cfg, "")
	defer p.Stop()
	p.Heartbeat(model.AgentState{AgentID: "a1", Hostname: "h1", Spool: 2})
	p.Heartbeat(model.AgentState{AgentID: "a2", Hostname: "h2"})
	as := p.Agents()
	if len(as) != 2 || as[0].AgentID != "a1" || as[0].Spool != 2 {
		t.Fatalf("注册表不符: %+v", as)
	}
}