package ingest

import (
	"testing"

	"ai-soc/internal/config"
	"ai-soc/internal/detect"
	"ai-soc/internal/model"
	"ai-soc/internal/store"
	"ai-soc/internal/testutil"
	"ai-soc/internal/verdict"
)

func setup(t *testing.T) (*Service, *testutil.CH, *verdict.Engine) {
	t.Helper()
	ch := testutil.NewCH()
	cfg := config.DefaultConfig()
	cfg.ClickHouse.URL = ch.URL()
	st := store.New(cfg)
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	v := verdict.New(1, func(model.Alert) {})
	s := New(cfg, st, detect.New(cfg, st), v)
	return s, ch, v
}

func rec(offset int64, raw string) Record {
	return Record{Source: "waf", Layer: "waf", File: "/var/log/a.log", Inode: 99, Offset: offset, Raw: raw}
}

const jsonLine = `{"timestamp":"2026-12-28T10:00:00Z","src_ip":"1.2.3.4","src_port":1000,"dst_ip":"5.6.7.8","dst_port":443,"protocol":"tcp","uri":"/a","status":200,"action":"pass"}`

func TestIdempotentWatermark(t *testing.T) {
	s, ch, _ := setup(t)
	defer ch.Close()
	r1, err := s.Handle("a1", []Record{rec(0, jsonLine+"\n")})
	if err != nil || r1.Accepted != 1 {
		t.Fatalf("r1=%+v err=%v", r1, err)
	}
	r2, err := s.Handle("a1", []Record{rec(0, jsonLine+"\n")})
	if err != nil || r2.Dup != 1 || r2.Accepted != 0 {
		t.Fatalf("重复批应去重: %+v err=%v", r2, err)
	}
	if n := len(ch.Rows("events")); n != 1 {
		t.Fatalf("events=%d", n)
	}
}

func TestDLQAndReplay(t *testing.T) {
	s, ch, _ := setup(t)
	defer ch.Close()
	r, err := s.Handle("a1", []Record{rec(0, "garbage line\n")})
	if err != nil || r.DLQ != 1 {
		t.Fatalf("r=%+v err=%v", r, err)
	}
	items, _ := s.Store().ListDLQ(10)
	if len(items) != 1 {
		t.Fatalf("dlq=%d", len(items))
	}
	if err := s.Replay(items[0]); err == nil {
		t.Fatal("垃圾行回放应失败")
	}
}

func TestRollbackOnInsertFail(t *testing.T) {
	s, ch, _ := setup(t)
	defer ch.Close()
	ch.FailInsert = true
	_, err := s.Handle("a1", []Record{rec(0, jsonLine+"\n")})
	if err == nil {
		t.Fatal("入库失败应返回错误")
	}
	ch.FailInsert = false
	r, err := s.Handle("a1", []Record{rec(0, jsonLine+"\n")})
	if err != nil || r.Accepted != 1 {
		t.Fatalf("补传应成功（水位已回退）: %+v err=%v", r, err)
	}
}

func TestVerdictCrossLayer(t *testing.T) {
	s, ch, v := setup(t)
	defer ch.Close()
	waf := `{"timestamp":"2026-12-28T10:00:00Z","src_ip":"1.2.3.4","src_port":1000,"dst_ip":"5.6.7.8","dst_port":443,"protocol":"tcp","uri":"/a?id=1 union select 1","status":200,"action":"pass"}` + "\n"
	app := `{"timestamp":"2026-12-28T10:00:01Z","src_ip":"1.2.3.4","src_port":1000,"dst_ip":"5.6.7.8","dst_port":443,"protocol":"tcp","uri":"/a?id=1 union select 1","status":200,"bytes":204800}` + "\n"
	if _, err := s.Handle("a1", []Record{rec(0, waf)}); err != nil {
		t.Fatal(err)
	}
	// app 层同五元组同 URI：层位改为 app
	r2 := rec(int64(len(waf)), app)
	r2.Layer = "app"
	r2.Source = "nginx"
	if _, err := s.Handle("a1", []Record{r2}); err != nil {
		t.Fatal(err)
	}
	cs := v.Cases()
	if len(cs) != 1 {
		t.Fatalf("cases=%d", len(cs))
	}
	if cs[0].Current.Tier != "确认成功" {
		t.Fatalf("tier=%s reasons=%v", cs[0].Current.Tier, cs[0].Current.Reasons)
	}
}

func TestStoreDownHonest503(t *testing.T) {
	cfg := config.DefaultConfig() // url 空
	st := store.New(cfg)
	v := verdict.New(1, func(model.Alert) {})
	s := New(cfg, st, detect.New(cfg, st), v)
	_, err := s.Handle("a1", []Record{rec(0, jsonLine)})
	if err != store.ErrNotConfigured {
		t.Fatalf("err=%v", err)
	}
}