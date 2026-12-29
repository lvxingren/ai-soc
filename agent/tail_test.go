package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestTailOffsetsAndPartialLine(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.log")
	os.WriteFile(p, []byte("line1\nline2\n"), 0o644)
	tl := &tailer{path: p, src: Source{Name: "s", Layer: "app"}}
	if err := tl.open(true); err != nil {
		t.Fatal(err)
	}
	recs, err := tl.readLines()
	if err != nil || len(recs) != 2 {
		t.Fatalf("recs=%d err=%v", len(recs), err)
	}
	if recs[0].Offset != 0 || recs[1].Offset != 6 {
		t.Fatalf("offsets=%d,%d", recs[0].Offset, recs[1].Offset)
	}
	// 半行：不发
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o644)
	f.WriteString("par")
	f.Close()
	recs, _ = tl.readLines()
	if len(recs) != 0 {
		t.Fatalf("半行不应发: %d", len(recs))
	}
	// 补齐：发一条，offset 接续
	f, _ = os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o644)
	f.WriteString("tial\n")
	f.Close()
	recs, _ = tl.readLines()
	if len(recs) != 1 || recs[0].Offset != 12 || recs[0].Raw != "partial\n" {
		t.Fatalf("recs=%+v", recs)
	}
}

func TestRotationReadsNewFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.log")
	os.WriteFile(p, []byte("old\n"), 0o644)
	tl := &tailer{path: p, src: Source{Name: "s", Layer: "app"}}
	tl.open(true)
	tl.readLines()
	os.Rename(p, p+".1")
	os.WriteFile(p, []byte("new1\nnew2\n"), 0o644)
	if err := tl.open(false); err != nil {
		t.Fatal(err)
	}
	recs, _ := tl.readLines()
	if len(recs) != 2 || recs[0].Raw != "new1\n" {
		t.Fatalf("轮转后应从头读新文件: %+v", recs)
	}
}

func TestStateRoundTrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "state.json")
	st := stateFile{Files: map[string]fileState{"/x.log": {Inode: 7, Offset: 99}}}
	if err := saveState(p, st); err != nil {
		t.Fatal(err)
	}
	got := loadState(p)
	if got.Files["/x.log"].Offset != 99 || got.Files["/x.log"].Inode != 7 {
		t.Fatalf("state=%+v", got)
	}
}

func TestSpoolAndDrain(t *testing.T) {
	dir := t.TempDir()
	logp := filepath.Join(dir, "a.log")
	os.WriteFile(logp, []byte(`{"timestamp":"2026-12-28T10:00:00Z","src_ip":"1.2.3.4","dst_ip":"5.6.7.8","dst_port":80,"protocol":"tcp","status":200}`+"\n"), 0o644)
	var fail atomic.Bool
	fail.Store(true)
	var got atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			http.Error(w, `{"error":"store down"}`, 503)
			return
		}
		var b batch
		json.NewDecoder(r.Body).Decode(&b)
		got.Add(int64(len(b.Records)))
		w.Write([]byte(`{"accepted":1}`))
	}))
	defer srv.Close()
	cfg := &Config{AgentID: "t1", Platform: srv.URL, BatchSize: 100, SpoolDir: filepath.Join(dir, "spool"), StateFile: filepath.Join(dir, "state.json"), Sources: []Source{{Name: "s", Layer: "app", Paths: []string{logp}, FromBeginning: true}}}
	a := &agent{cfg: cfg, host: "h", client: srv.Client(), tailers: map[string]*tailer{}, state: loadState(cfg.StateFile)}
	os.MkdirAll(cfg.SpoolDir, 0o755)
	a.cycle()
	if n := len(a.spoolFiles()); n != 1 {
		t.Fatalf("平台 503 应落 spool: %d", n)
	}
	if got.Load() != 0 {
		t.Fatal("失败时不应计数 sent")
	}
	fail.Store(false)
	a.drainSpool()
	if n := len(a.spoolFiles()); n != 0 {
		t.Fatalf("恢复后应补传清空: %d", n)
	}
	if got.Load() != 1 || a.sent != 1 {
		t.Fatalf("补传计数: got=%d sent=%d", got.Load(), a.sent)
	}
	// 断点已持久化：重启不重发
	st := loadState(cfg.StateFile)
	if st.Files[logp].Offset == 0 {
		t.Fatal("断点未持久化")
	}
}