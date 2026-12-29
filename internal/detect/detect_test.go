package detect

import (
	"testing"
	"time"

	"ai-soc/internal/config"
	"ai-soc/internal/model"
	"ai-soc/internal/store"
	"ai-soc/internal/testutil"
)

func setup(t *testing.T) (*Detector, *store.Store, *testutil.CH) {
	t.Helper()
	ch := testutil.NewCH()
	cfg := config.DefaultConfig()
	cfg.ClickHouse.URL = ch.URL()
	cfg.Detect.BaselineWindow = "1m"
	cfg.BaselineWindowD = time.Minute
	cfg.Detect.SilenceWindow = "5m"
	cfg.SilenceWindowD = 5 * time.Minute
	st := store.New(cfg)
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	return New(cfg, st), st, ch
}

func ev(id uint64, ts time.Time, src, layer, action string, status int, tuple string) model.Event {
	return model.Event{EventID: id, Ts: ts, RecvTs: ts, Source: src, Layer: layer, Action: action, Status: status, Tuple5: tuple, Class: "normal", Format: "json"}
}

func TestS1Silence(t *testing.T) {
	d, st, ch := setup(t)
	defer ch.Close()
	now := time.Now()
	old := ev(1, now.Add(-10*time.Minute), "waf", "waf", "pass", 200, "t1")
	if err := st.InsertEvents([]model.Event{old}); err != nil {
		t.Fatal(err)
	}
	d.Observe([]model.Event{old})
	d.Tick(now)
	sigs := d.Signals()
	if len(sigs) == 0 || sigs[0].Code != "S1" {
		t.Fatalf("sigs=%+v", sigs)
	}
}

func TestS3BlockDrop(t *testing.T) {
	d, st, ch := setup(t)
	defer ch.Close()
	now := time.Now()
	var evs []model.Event
	id := uint64(1)
	for i := 0; i < 30; i++ { // 基线窗 block 20/30
		a := "pass"
		if i < 20 {
			a = "block"
		}
		evs = append(evs, ev(id, now.Add(-90*time.Second), "waf", "waf", a, 200, "t"))
		id++
	}
	for i := 0; i < 30; i++ { // 当前窗 block 2/30
		a := "pass"
		if i < 2 {
			a = "block"
		}
		evs = append(evs, ev(id, now.Add(-10*time.Second), "waf", "waf", a, 200, "t"))
		id++
	}
	if err := st.InsertEvents(evs); err != nil {
		t.Fatal(err)
	}
	d.Observe(evs)
	d.Tick(now)
	found := false
	for _, s := range d.Signals() {
		if s.Code == "S3" {
			found = true
		}
	}
	if !found {
		t.Fatalf("应触发 S3: %+v", d.Signals())
	}
}

func TestS4CrossContradiction(t *testing.T) {
	d, st, ch := setup(t)
	defer ch.Close()
	now := time.Now()
	tuple := "1.2.3.4:1000>5.6.7.8:443/tcp"
	waf := ev(1, now.Add(-30*time.Second), "waf", "waf", "block", 403, tuple)
	app := ev(2, now.Add(-20*time.Second), "nginx", "app", "pass", 200, tuple)
	if err := st.InsertEvents([]model.Event{waf, app}); err != nil {
		t.Fatal(err)
	}
	d.Observe([]model.Event{waf, app})
	d.Tick(now)
	found := false
	for _, s := range d.Signals() {
		if s.Code == "S4" && len(s.Evidence) == 2 {
			found = true
		}
	}
	if !found {
		t.Fatalf("应触发 S4 带双证据: %+v", d.Signals())
	}
}

func TestDegradedWhenStoreDown(t *testing.T) {
	cfg := config.DefaultConfig() // url 空
	st := store.New(cfg)
	d := New(cfg, st)
	d.Tick(time.Now())
	deg, err := d.Degraded()
	if !deg || err == "" {
		t.Fatalf("应降级: deg=%v err=%s", deg, err)
	}
}