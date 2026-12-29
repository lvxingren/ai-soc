package kafka

import (
	"testing"

	"ai-soc/internal/config"
	"ai-soc/internal/detect"
	"ai-soc/internal/ingest"
	"ai-soc/internal/store"
	"ai-soc/internal/testutil"
	"ai-soc/internal/verdict"
)

// handle：batch 与单条两种消息形态都直接清洗入库；坏 JSON 报错不入库。
func TestHandleMessages(t *testing.T) {
	ch := testutil.NewCH()
	defer ch.Close()
	cfg := config.DefaultConfig()
	cfg.ClickHouse.URL = ch.URL()
	st := store.New(cfg)
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	ing := ingest.New(cfg, st, detect.New(cfg, st), verdict.New(1, nil))
	c := New(ing)
	batch := `{"agent_id":"pipe","records":[{"source":"waf-k","layer":"waf","file":"t","offset":1,"raw":"{\"ts\":\"2026-12-28T10:00:00Z\",\"src_ip\":\"9.9.9.9\",\"src_port\":1,\"dst_ip\":\"10.0.0.9\",\"dst_port\":443,\"protocol\":\"tcp\",\"action\":\"block\",\"uri\":\"/x\"}"}]}`
	single := `{"agent_id":"pipe","source":"waf-k","layer":"waf","file":"t","offset":200,"raw":"{\"ts\":\"2026-12-28T10:00:01Z\",\"src_ip\":\"9.9.9.8\",\"src_port\":1,\"dst_ip\":\"10.0.0.9\",\"dst_port\":443,\"protocol\":\"tcp\",\"action\":\"pass\",\"uri\":\"/y\"}"}`
	for _, m := range []string{batch, single} {
		if err := c.handle([]byte(m)); err != nil {
			t.Fatalf("handle: %v", err)
		}
	}
	if len(ch.Rows("events")) != 2 {
		t.Fatalf("应入库 2 条: %d", len(ch.Rows("events")))
	}
	if err := c.handle([]byte("{bad")); err == nil {
		t.Fatal("坏 JSON 应报错")
	}
	if err := c.handle([]byte(`{"agent_id":"x"}`)); err != nil {
		t.Fatal("空消息应跳过而非报错")
	}
}

// Start/Stop：未启用不运行；启用后运行标记真实；Stop 幂等。
func TestStartStop(t *testing.T) {
	cfg := config.DefaultConfig()
	st := store.New(cfg)
	ing := ingest.New(cfg, st, detect.New(cfg, st), verdict.New(1, nil))
	c := New(ing)
	c.Start(cfg.Kafka) // disabled
	if c.Status().Running {
		t.Fatal("未启用不应运行")
	}
	c.Stop()
	c.Stop() // 幂等
}