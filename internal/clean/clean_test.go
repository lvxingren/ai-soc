package clean

import (
	"strings"
	"testing"
)

func meta() Meta { return Meta{AgentID: "a1", Source: "waf", Layer: "waf", File: "/var/log/x.log", Offset: 0, RuleVer: 1} }

func TestJSONFullTuple(t *testing.T) {
	c := New()
	line := `{"timestamp":"2026-12-28T10:00:00Z","src_ip":"10.1.2.3","src_port":52344,"dst_ip":"10.0.0.8","dst_port":443,"protocol":"tcp","uri":"/index","method":"GET","status":200,"bytes":120,"action":"pass"}`
	ev, fail := c.Clean(line, meta())
	if fail != nil {
		t.Fatalf("clean fail: %+v", fail)
	}
	if ev.Tuple5 != "10.1.2.3:52344>10.0.0.8:443/tcp" {
		t.Fatalf("tuple5=%s", ev.Tuple5)
	}
	if ev.Tuple5Hint != "五元组完整" {
		t.Fatalf("hint=%s", ev.Tuple5Hint)
	}
	if ev.Format != "json" || ev.Status != 200 || ev.Action != "pass" {
		t.Fatalf("ev=%+v", ev)
	}
}

func TestNginxMissingSrcPortHint(t *testing.T) {
	c := New()
	line := `10.1.2.3 - - [28/Dec/2026:10:00:00 +0800] "GET /a HTTP/1.1" 200 512 "-" "curl/8.0"`
	ev, fail := c.Clean(line, meta())
	if fail != nil {
		t.Fatalf("fail %+v", fail)
	}
	if ev.Format != "nginx" {
		t.Fatalf("format=%s", ev.Format)
	}
	if !strings.Contains(ev.Tuple5, "10.1.2.3:?>") {
		t.Fatalf("tuple5=%s", ev.Tuple5)
	}
	if !strings.Contains(ev.Tuple5Hint, "缺src_port") {
		t.Fatalf("hint=%s", ev.Tuple5Hint)
	}
}

func TestSyslogYearAndMask(t *testing.T) {
	c := New()
	line := `<134>Dec 28 10:00:00 host01 app: user phone=13812345678 id=110101199001011234 login ok`
	ev, fail := c.Clean(line, meta())
	if fail != nil {
		t.Fatalf("fail %+v", fail)
	}
	if ev.Ts.Year() != 2026 {
		t.Fatalf("year=%d", ev.Ts.Year())
	}
	if ev.MaskHits < 2 {
		t.Fatalf("maskHits=%d raw=%s", ev.MaskHits, ev.Raw)
	}
	if strings.Contains(ev.Raw, "13812345678") || strings.Contains(ev.Raw, "110101199001011234") {
		t.Fatalf("未脱敏: %s", ev.Raw)
	}
}

func TestKVAndCSV(t *testing.T) {
	c := New()
	ev, fail := c.Clean(`time=2026-12-28T10:00:00Z src_ip=1.2.3.4 dst_ip=5.6.7.8 dst_port=80 proto=tcp status=404`, meta())
	if fail != nil || ev.Format != "kv" || ev.Tuple5 != "1.2.3.4:?>5.6.7.8:80/tcp" {
		t.Fatalf("kv: %+v fail=%+v", ev, fail)
	}
	m2 := Meta{AgentID: "a1", Source: "cfw", Layer: "net", File: "/var/log/f.csv", RuleVer: 1}
	if _, fail := c.Clean("src_ip,src_port,dst_ip,dst_port,protocol,timestamp", m2); fail != nil {
		t.Fatalf("header fail %+v", fail)
	}
	ev2, fail := c.Clean("1.2.3.4,1000,5.6.7.8,443,tcp,2026-12-28T10:00:00Z", m2)
	if fail != nil || ev2.Format != "csv" || ev2.Tuple5 != "1.2.3.4:1000>5.6.7.8:443/tcp" {
		t.Fatalf("csv: %+v fail=%+v", ev2, fail)
	}
}

func TestFailStages(t *testing.T) {
	c := New()
	if _, fail := c.Clean("hello world no structure", meta()); fail == nil || fail.Stage != "format" {
		t.Fatalf("format fail=%+v", fail)
	}
	if _, fail := c.Clean(`{"src_ip":"999.1.1.1","timestamp":"2026-12-28T10:00:00Z"}`, meta()); fail == nil || fail.Stage != "validate" {
		t.Fatalf("validate fail=%+v", fail)
	}
	if _, fail := c.Clean(`{"timestamp":"not-a-time"}`, meta()); fail == nil || fail.Stage != "time" {
		t.Fatalf("time fail=%+v", fail)
	}
}

func TestClassify(t *testing.T) {
	c := New()
	ev, _ := c.Clean(`{"timestamp":"2026-12-28T10:00:00Z","uri":"/a?id=1 union select 1","status":200}`, meta())
	if ev.Class != "injection" {
		t.Fatalf("class=%s", ev.Class)
	}
	ev2, _ := c.Clean(`{"timestamp":"2026-12-28T10:00:00Z","uri":"/.env","status":404}`, meta())
	if ev2.Class != "scan" {
		t.Fatalf("class=%s", ev2.Class)
	}
}