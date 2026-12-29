package store

import (
	"testing"
	"time"

	"ai-soc/internal/config"
	"ai-soc/internal/model"
	"ai-soc/internal/testutil"
)

func newStore(t *testing.T, url string) (*Store, *testutil.CH) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.ClickHouse.URL = url
	if url != "" {
		ch := testutil.NewCH()
		cfg.ClickHouse.URL = ch.URL()
		s := New(cfg)
		if err := s.Init(); err != nil {
			t.Fatalf("init: %v", err)
		}
		return s, ch
	}
	return New(cfg), nil
}

func TestNotConfiguredHonest(t *testing.T) {
	s, _ := newStore(t, "")
	if err := s.Health(); err != ErrNotConfigured {
		t.Fatalf("health=%v", err)
	}
	if err := s.InsertEvents([]model.Event{{EventID: 1}}); err != ErrNotConfigured {
		t.Fatalf("insert=%v", err)
	}
	if _, err := s.QueryEvents(Filter{From: time.Now().Add(-time.Hour), To: time.Now(), Limit: 10}); err != ErrNotConfigured {
		t.Fatalf("query=%v", err)
	}
}

func TestInsertQueryRoundTrip(t *testing.T) {
	s, ch := newStore(t, "mock")
	defer ch.Close()
	now := time.Now().Truncate(time.Millisecond)
	ev := model.Event{EventID: 42, Ts: now, RecvTs: now, Source: "waf", Layer: "waf",
		Tuple5: "1.2.3.4:1000>5.6.7.8:443/tcp", Tuple5Hint: "五元组完整", Status: 200, Action: "pass",
		Class: "normal", Format: "json", Raw: "raw-line", RuleVer: 1}
	if err := s.InsertEvents([]model.Event{ev}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	got, err := s.QueryEvents(Filter{From: now.Add(-time.Minute), To: now.Add(time.Minute), Limit: 10})
	if err != nil || len(got) != 1 {
		t.Fatalf("query: %v n=%d", err, len(got))
	}
	if got[0].EventID != 42 || got[0].Tuple5 != ev.Tuple5 || got[0].Tuple5Hint != ev.Tuple5Hint {
		t.Fatalf("roundtrip: %+v", got[0])
	}
	one, err := s.EventByID(42)
	if err != nil || one.Raw != "raw-line" {
		t.Fatalf("byid: %v %+v", err, one)
	}
	if _, err := s.EventByID(43); err == nil {
		t.Fatal("43 应不存在")
	}
}

func TestCleanStatsAndDLQ(t *testing.T) {
	s, ch := newStore(t, "mock")
	defer ch.Close()
	now := time.Now()
	evs := []model.Event{
		{EventID: 1, Ts: now, Source: "waf", Format: "json", Tuple5Hint: "五元组完整", MaskHits: 2},
		{EventID: 2, Ts: now, Source: "waf", Format: "nginx", Tuple5Hint: "缺src_port：源日志无该字段"},
	}
	if err := s.InsertEvents(evs); err != nil {
		t.Fatal(err)
	}
	bf, ok, total, mh, err := s.CleanStats(now.Add(-time.Minute), now.Add(time.Minute))
	if err != nil || total != 2 || ok != 1 || mh != 2 || bf["json"] != 1 || bf["nginx"] != 1 {
		t.Fatalf("stats: %v bf=%v ok=%d total=%d mh=%d", err, bf, ok, total, mh)
	}
	d := model.DLQItem{ID: 7, Source: "waf", Raw: "bad", Stage: "format", Err: "x", Ts: now}
	if err := s.InsertDLQ(d); err != nil {
		t.Fatal(err)
	}
	items, err := s.ListDLQ(10)
	if err != nil || len(items) != 1 || items[0].ID != 7 {
		t.Fatalf("dlq: %v %+v", err, items)
	}
	if err := s.MarkReplayed(7); err != nil {
		t.Fatal(err)
	}
	items, _ = s.ListDLQ(10)
	if !items[0].Replayed {
		t.Fatal("replayed 未标记")
	}
}