// Package store ClickHouse 存储后端：走 HTTP 接口（8123）+ JSONEachRow，零驱动依赖。
// 未配置 url 时所有操作返回 ErrNotConfigured —— 平台诚实降级，不伪造数据。
package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"ai-soc/internal/config"
	"ai-soc/internal/model"
)

var ErrNotConfigured = errors.New("clickhouse 未配置（config.clickhouse.url 为空），日志未入库")

const tsLayout = "2006-01-02 15:04:05.000"

type conn struct {
	base    string
	db      string
	user    string
	pass    string
	client  *http.Client
	enabled bool
	retain  int
}

type Store struct {
	mu sync.Mutex
	c  conn
}

func New(cfg *config.Config) *Store {
	return &Store{c: connOf(cfg.ClickHouse, cfg.RetentionDays)}
}

func connOf(ch config.ClickHouse, retain int) conn {
	return conn{
		base: strings.TrimRight(ch.URL, "/"), db: ch.Database,
		user: ch.Username, pass: ch.Password,
		client:  &http.Client{Timeout: time.Duration(ch.TimeoutSec) * time.Second},
		enabled: ch.URL != "", retain: retain,
	}
}

// Reconfigure 设置页热重连：持有 *Store 指针的组件无需重建。
func (s *Store) Reconfigure(ch config.ClickHouse, retain int) {
	s.mu.Lock()
	s.c = connOf(ch, retain)
	s.mu.Unlock()
}

func (s *Store) snap() conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.c
}

func (s *Store) dbName() string { return s.snap().db }

func (s *Store) Enabled() bool { return s.snap().enabled }

func (s *Store) exec(query string, body []byte) ([]byte, error) {
	c := s.snap()
	if !c.enabled {
		return nil, ErrNotConfigured
	}
	u := c.base + "/?query=" + url.QueryEscape(query)
	req, err := http.NewRequest("POST", u, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if c.user != "" {
		req.Header.Set("X-ClickHouse-User", c.user)
		req.Header.Set("X-ClickHouse-Key", c.pass)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("clickhouse 连接失败: %w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("clickhouse HTTP %d: %.300s", resp.StatusCode, string(b))
	}
	return b, nil
}

// Init 建库建表（幂等）。
func (s *Store) Init() error {
	c := s.snap()
	if !c.enabled {
		return ErrNotConfigured
	}
	ddls := []string{
		"CREATE DATABASE IF NOT EXISTS " + s.dbName(),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s.events (
event_id UInt64, ts DateTime64(3), recv_ts DateTime64(3), ts_source String, agent_id String,
source LowCardinality(String), layer LowCardinality(String), file String, offset Int64,
tuple5 String, tuple5_hint String, uri String, method LowCardinality(String), status UInt16,
bytes Int64, action LowCardinality(String), user_id String, class LowCardinality(String),
format LowCardinality(String), mask_hits UInt16, raw String, rule_ver UInt16
) ENGINE=MergeTree PARTITION BY toYYYYMMDD(ts) ORDER BY (source, ts, event_id)
TTL toDateTime(ts) + INTERVAL %d DAY DELETE`, c.db, c.retain),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s.dlq (
id UInt64, agent_id String, source String, file String, offset Int64, raw String,
stage String, err String, ts DateTime64(3), replayed UInt8
) ENGINE=MergeTree ORDER BY ts`, s.dbName()),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s.agents (
agent_id String, hostname String, version String, last_beat DateTime64(3), spool UInt32,
sent UInt64, dropped UInt64, last_error String, files String, updated DateTime64(3)
) ENGINE=ReplacingMergeTree(updated) ORDER BY agent_id`, s.dbName()),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s.alerts (
id UInt64, signal String, source String, level String, message String, evidence_ids String, ts DateTime64(3)
) ENGINE=MergeTree ORDER BY ts`, s.dbName()),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s.audit (
ts DateTime64(3), actor String, action String, detail String
) ENGINE=MergeTree ORDER BY ts`, s.dbName()),
	}
	for _, q := range ddls {
		if _, err := s.exec(q, nil); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Health() error {
	_, err := s.exec("SELECT 1", nil)
	return err
}

func fmtTs(t time.Time) string { return t.Format(tsLayout) }

func parseTs(v any) time.Time {
	str, _ := v.(string)
	t, err := time.ParseInLocation(tsLayout, str, time.Local)
	if err != nil {
		t, _ = time.Parse(time.RFC3339, str)
	}
	return t
}

// InsertEvents 批量入库（JSONEachRow）。
func (s *Store) InsertEvents(evs []model.Event) error {
	if len(evs) == 0 {
		return nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, e := range evs {
		row := map[string]any{
			"event_id": e.EventID, "ts": fmtTs(e.Ts), "recv_ts": fmtTs(e.RecvTs), "ts_source": e.TsSource,
			"agent_id": e.AgentID, "source": e.Source, "layer": e.Layer, "file": e.File, "offset": e.Offset,
			"tuple5": e.Tuple5, "tuple5_hint": e.Tuple5Hint, "uri": e.URI, "method": e.Method,
			"status": e.Status, "bytes": e.Bytes, "action": e.Action, "user_id": e.UserID,
			"class": e.Class, "format": e.Format, "mask_hits": e.MaskHits, "raw": e.Raw, "rule_ver": e.RuleVer,
		}
		if err := enc.Encode(row); err != nil {
			return err
		}
	}
	_, err := s.exec("INSERT INTO "+s.dbName()+".events FORMAT JSONEachRow", buf.Bytes())
	return err
}

// Filter 查询条件（查询纪律：时间窗+上限由 api 层强制）。
type Filter struct {
	Source string
	Layer  string
	Tuple5 string // 子串匹配
	Class  string
	From   time.Time
	To     time.Time
	Limit  int
}

func (f Filter) where() string {
	var w []string
	if f.Source != "" {
		w = append(w, "source='"+esc(f.Source)+"'")
	}
	if f.Layer != "" {
		w = append(w, "layer='"+esc(f.Layer)+"'")
	}
	if f.Class != "" {
		w = append(w, "class='"+esc(f.Class)+"'")
	}
	if f.Tuple5 != "" {
		w = append(w, "position(tuple5,'"+esc(f.Tuple5)+"')>0")
	}
	w = append(w, "ts>=toDateTime64('"+fmtTs(f.From)+"',3)", "ts<=toDateTime64('"+fmtTs(f.To)+"',3)")
	return strings.Join(w, " AND ")
}

func esc(s string) string { return strings.ReplaceAll(s, "'", "\\'") }

func (s *Store) QueryEvents(f Filter) ([]model.Event, error) {
	q := fmt.Sprintf("SELECT * FROM %s.events WHERE %s ORDER BY ts DESC LIMIT %d FORMAT JSONEachRow", s.dbName(), f.where(), f.Limit)
	b, err := s.exec(q, nil)
	if err != nil {
		return nil, err
	}
	var out []model.Event
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var r map[string]any
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return nil, err
		}
		out = append(out, rowToEvent(r))
	}
	return out, nil
}

func rowToEvent(r map[string]any) model.Event {
	num := func(k string) float64 { v, _ := r[k].(float64); return v }
	str := func(k string) string { v, _ := r[k].(string); return v }
	return model.Event{
		EventID: uint64(num("event_id")), Ts: parseTs(r["ts"]), RecvTs: parseTs(r["recv_ts"]),
		TsSource: str("ts_source"), AgentID: str("agent_id"), Source: str("source"), Layer: str("layer"),
		File: str("file"), Offset: int64(num("offset")), Tuple5: str("tuple5"), Tuple5Hint: str("tuple5_hint"),
		URI: str("uri"), Method: str("method"), Status: int(num("status")), Bytes: int64(num("bytes")),
		Action: str("action"), UserID: str("user_id"), Class: str("class"), Format: str("format"),
		MaskHits: int(num("mask_hits")), Raw: str("raw"), RuleVer: int(num("rule_ver")),
	}
}

func (s *Store) EventByID(id uint64) (*model.Event, error) {
	q := fmt.Sprintf("SELECT * FROM %s.events WHERE event_id=%d LIMIT 1 FORMAT JSONEachRow", s.dbName(), id)
	b, err := s.exec(q, nil)
	if err != nil {
		return nil, err
	}
	line := strings.TrimSpace(string(b))
	if line == "" {
		return nil, fmt.Errorf("event %d 不存在", id)
	}
	var r map[string]any
	if err := json.Unmarshal([]byte(line), &r); err != nil {
		return nil, err
	}
	e := rowToEvent(r)
	return &e, nil
}

// InsertDLQ 死信入库。
func (s *Store) InsertDLQ(d model.DLQItem) error {
	row := map[string]any{
		"id": d.ID, "agent_id": d.AgentID, "source": d.Source, "file": d.File, "offset": d.Offset,
		"raw": d.Raw, "stage": d.Stage, "err": d.Err, "ts": fmtTs(d.Ts), "replayed": b2i(d.Replayed),
	}
	b, _ := json.Marshal(row)
	_, err := s.exec("INSERT INTO "+s.dbName()+".dlq FORMAT JSONEachRow", append(b, '\n'))
	return err
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Store) ListDLQ(limit int) ([]model.DLQItem, error) {
	b, err := s.exec(fmt.Sprintf("SELECT * FROM %s.dlq ORDER BY ts DESC LIMIT %d FORMAT JSONEachRow", s.dbName(), limit), nil)
	if err != nil {
		return nil, err
	}
	var out []model.DLQItem
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var r map[string]any
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return nil, err
		}
		num := func(k string) float64 { v, _ := r[k].(float64); return v }
		str := func(k string) string { v, _ := r[k].(string); return v }
		out = append(out, model.DLQItem{
			ID: uint64(num("id")), AgentID: str("agent_id"), Source: str("source"), File: str("file"),
			Offset: int64(num("offset")), Raw: str("raw"), Stage: str("stage"), Err: str("err"),
			Ts: parseTs(r["ts"]), Replayed: num("replayed") == 1,
		})
	}
	return out, nil
}

func (s *Store) MarkReplayed(id uint64) error {
	_, err := s.exec(fmt.Sprintf("ALTER TABLE %s.dlq UPDATE replayed=1 WHERE id=%d", s.dbName(), id), nil)
	return err
}

// UpsertAgent 心跳落盘（ReplacingMergeTree 按 updated 去重）。
func (s *Store) UpsertAgent(a model.AgentState) error {
	files, _ := json.Marshal(a.Files)
	row := map[string]any{
		"agent_id": a.AgentID, "hostname": a.Hostname, "version": a.Version, "last_beat": fmtTs(a.LastBeat),
		"spool": a.Spool, "sent": a.Sent, "dropped": a.Dropped, "last_error": a.LastError,
		"files": string(files), "updated": fmtTs(a.LastBeat),
	}
	b, _ := json.Marshal(row)
	_, err := s.exec("INSERT INTO "+s.dbName()+".agents FORMAT JSONEachRow", append(b, '\n'))
	return err
}

func (s *Store) InsertAlert(a model.Alert) error {
	ids, _ := json.Marshal(a.EvidenceIDs)
	row := map[string]any{
		"id": a.ID, "signal": a.Signal, "source": a.Source, "level": a.Level,
		"message": a.Message, "evidence_ids": string(ids), "ts": fmtTs(a.Ts),
	}
	b, _ := json.Marshal(row)
	_, err := s.exec("INSERT INTO "+s.dbName()+".alerts FORMAT JSONEachRow", append(b, '\n'))
	return err
}

func (s *Store) ListAlerts(limit int) ([]model.Alert, error) {
	b, err := s.exec(fmt.Sprintf("SELECT * FROM %s.alerts ORDER BY ts DESC LIMIT %d FORMAT JSONEachRow", s.dbName(), limit), nil)
	if err != nil {
		return nil, err
	}
	var out []model.Alert
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var r map[string]any
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return nil, err
		}
		num := func(k string) float64 { v, _ := r[k].(float64); return v }
		str := func(k string) string { v, _ := r[k].(string); return v }
		var ids []uint64
		json.Unmarshal([]byte(str("evidence_ids")), &ids)
		out = append(out, model.Alert{
			ID: uint64(num("id")), Signal: str("signal"), Source: str("source"), Level: str("level"),
			Message: str("message"), EvidenceIDs: ids, Ts: parseTs(r["ts"]),
		})
	}
	return out, nil
}

func (s *Store) InsertAudit(actor, action, detail string) error {
	row := map[string]any{"ts": fmtTs(time.Now()), "actor": actor, "action": action, "detail": detail}
	b, _ := json.Marshal(row)
	_, err := s.exec("INSERT INTO "+s.dbName()+".audit FORMAT JSONEachRow", append(b, '\n'))
	return err
}

func (s *Store) ListAudit(limit int) ([]model.AuditEntry, error) {
	b, err := s.exec(fmt.Sprintf("SELECT * FROM %s.audit ORDER BY ts DESC LIMIT %d FORMAT JSONEachRow", s.dbName(), limit), nil)
	if err != nil {
		return nil, err
	}
	var out []model.AuditEntry
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var r map[string]any
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return nil, err
		}
		str := func(k string) string { v, _ := r[k].(string); return v }
		out = append(out, model.AuditEntry{Ts: parseTs(r["ts"]), Actor: str("actor"), Action: str("action"), Detail: str("detail")})
	}
	return out, nil
}

// CleanStats 清洗质量聚合（SQL 实查）。
func (s *Store) CleanStats(from, to time.Time) (byFormat map[string]int, tupleOK, total, maskHits int, err error) {
	byFormat = map[string]int{}
	w := "ts>=toDateTime64('" + fmtTs(from) + "',3) AND ts<=toDateTime64('" + fmtTs(to) + "',3)"
	b, err := s.exec(fmt.Sprintf("SELECT format, count() c, countIf(tuple5_hint='五元组完整') ok, sum(mask_hits) mh FROM %s.events WHERE %s GROUP BY format FORMAT JSONEachRow", s.dbName(), w), nil)
	if err != nil {
		return nil, 0, 0, 0, err
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var r struct {
			Format string  `json:"format"`
			C      float64 `json:"c"`
			OK     float64 `json:"ok"`
			MH     float64 `json:"mh"`
		}
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return nil, 0, 0, 0, err
		}
		byFormat[r.Format] = int(r.C)
		total += int(r.C)
		tupleOK += int(r.OK)
		maskHits += int(r.MH)
	}
	return byFormat, tupleOK, total, maskHits, nil
}

// SourceRate 单源窗口速率事实（S2/S3/S5 用）。
type SourceRate struct {
	Total, Block, Err, DLQ int
}

func (s *Store) SourceRates(from, to time.Time) (map[string]SourceRate, error) {
	w := "ts>=toDateTime64('" + fmtTs(from) + "',3) AND ts<=toDateTime64('" + fmtTs(to) + "',3)"
	out := map[string]SourceRate{}
	b, err := s.exec(fmt.Sprintf("SELECT source, count() t, countIf(action='block') b, countIf(class='device_error') e FROM %s.events WHERE %s GROUP BY source FORMAT JSONEachRow", s.dbName(), w), nil)
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var r struct {
			Source string  `json:"source"`
			T      float64 `json:"t"`
			B      float64 `json:"b"`
			E      float64 `json:"e"`
		}
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return nil, err
		}
		out[r.Source] = SourceRate{Total: int(r.T), Block: int(r.B), Err: int(r.E)}
	}
	b, err = s.exec(fmt.Sprintf("SELECT source, count() c FROM %s.dlq WHERE %s GROUP BY source FORMAT JSONEachRow", s.dbName(), w), nil)
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var r struct {
			Source string  `json:"source"`
			C      float64 `json:"c"`
		}
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return nil, err
		}
		sr := out[r.Source]
		sr.DLQ = int(r.C)
		out[r.Source] = sr
	}
	return out, nil
}

// CrossCheck S4 双源矛盾：同 tuple5 窗口内 WAF block 与 后端/主机 2xx 并存。
func (s *Store) CrossCheck(tuple5 string, from, to time.Time) (waf, backend []model.Event, err error) {
	evs, err := s.QueryEvents(Filter{Tuple5: tuple5, From: from, To: to, Limit: 200})
	if err != nil {
		return nil, nil, err
	}
	for _, e := range evs {
		if e.Layer == "waf" && e.Action == "block" {
			waf = append(waf, e)
		}
		if (e.Layer == "app" || e.Layer == "host") && e.Status >= 200 && e.Status < 300 {
			backend = append(backend, e)
		}
	}
	return waf, backend, nil
}

// CountEvents 窗口计数（控制台漏斗事实）。
func (s *Store) CountEvents(from, to time.Time) (int, error) {
	b, err := s.exec(fmt.Sprintf("SELECT count() c FROM %s.events WHERE ts>=toDateTime64('%s',3) AND ts<=toDateTime64('%s',3) FORMAT JSONEachRow", s.dbName(), fmtTs(from), fmtTs(to)), nil)
	if err != nil {
		return 0, err
	}
	var r struct {
		C float64 `json:"c"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(b), &r); err != nil {
		return 0, err
	}
	return int(r.C), nil
}