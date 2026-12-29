// Package ingest 接收 agent 批次：幂等去重 → 清洗 → 入库 → 喂检测/判定。
// 入库失败整批返回错误（agent 落 spool 补传），水位不推进 —— 不丢不重。
package ingest

import (
	"fmt"
	"sync"
	"time"

	"ai-soc/internal/clean"
	"ai-soc/internal/config"
	"ai-soc/internal/detect"
	"ai-soc/internal/model"
	"ai-soc/internal/store"
	"ai-soc/internal/verdict"
)

// Record agent 上报的单条原始记录。
type Record struct {
	Source string `json:"source"`
	Layer  string `json:"layer"`
	File   string `json:"file"`
	Inode  uint64 `json:"inode"`
	Offset int64  `json:"offset"`
	Raw    string `json:"raw"`
}

// Result 一批的处理事实计数。
type Result struct {
	Accepted int `json:"accepted"`
	Dup      int `json:"dup"`
	DLQ      int `json:"dlq"`
	Skipped  int `json:"skipped"` // CSV 表头等非事件行
}

// CleanStats 清洗质量内存计数（CH 恢复后以 SQL 实查为准）。
type CleanStats struct {
	Total    int            `json:"total"`
	TupleOK  int            `json:"tuple_ok"`
	MaskHits int            `json:"mask_hits"`
	DLQ      int            `json:"dlq"`
	ByFormat map[string]int `json:"by_format"`
}

type Service struct {
	cfgMu   sync.Mutex
	cfg     *config.Config
	store   *store.Store
	cleaner *clean.Cleaner
	detect  *detect.Detector
	verdict *verdict.Engine
	mu      sync.Mutex
	wm      map[string]int64 // agent|file|inode → 已处理到的字节水位
	dlqWM   map[string]int64 // DLQ 独立水位：入库失败回退时不重复产死信
	stats   CleanStats
	idBase  uint64
	idSeq   uint64
	dlqSeq  uint64
}

func New(cfg *config.Config, st *store.Store, d *detect.Detector, v *verdict.Engine) *Service {
	return &Service{
		cfg: cfg, store: st, cleaner: clean.New(), detect: d, verdict: v,
		wm: map[string]int64{}, dlqWM: map[string]int64{}, stats: CleanStats{ByFormat: map[string]int{}},
		idBase: uint64(time.Now().UnixNano()),
	}
}

// Store 暴露存储供回放/死信查询。
func (s *Service) Store() *store.Store { return s.store }

// Reconfigure 设置热更新。
func (s *Service) Reconfigure(cfg *config.Config) {
	s.cfgMu.Lock()
	s.cfg = cfg
	s.cfgMu.Unlock()
}

func (s *Service) conf() *config.Config {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	return s.cfg
}

func (s *Service) Stats() CleanStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := s.stats
	cp.ByFormat = map[string]int{}
	for k, v := range s.stats.ByFormat {
		cp.ByFormat[k] = v
	}
	return cp
}

// Handle 处理一批；存储不可用/入库失败返回 error（HTTP 503，agent spool）。
func (s *Service) Handle(agentID string, recs []Record) (Result, error) {
	var res Result
	if len(recs) > s.conf().Ingest.MaxBatch {
		return res, fmt.Errorf("单批 %d 超上限 %d", len(recs), s.conf().Ingest.MaxBatch)
	}
	if err := s.store.Health(); err != nil {
		return res, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// 水位快照：入库失败时回退，agent 补传不丢
	old := map[string]int64{}
	for _, r := range recs {
		key := agentID + "|" + r.File + "|" + fmt.Sprint(r.Inode)
		if _, ok := old[key]; !ok {
			old[key] = s.wm[key]
		}
	}
	rollback := func() {
		for k, v := range old {
			s.wm[k] = v
		}
	}
	var evs []model.Event
	for _, r := range recs {
		key := agentID + "|" + r.File + "|" + fmt.Sprint(r.Inode)
		end := r.Offset + int64(len(r.Raw))
		if end <= s.wm[key] {
			res.Dup++
			continue
		}
		meta := clean.Meta{AgentID: agentID, Source: r.Source, Layer: r.Layer, File: r.File, Offset: r.Offset, RuleVer: s.conf().CleanRuleVer}
		ev, fail := s.cleaner.Clean(r.Raw, meta)
		if ev == nil && fail == nil {
			res.Skipped++ // 表头行：推进水位但不入事件
			s.wm[key] = end
			continue
		}
		if fail != nil {
			if end <= s.dlqWM[key] {
				res.Dup++
				s.wm[key] = end
				continue
			}
			res.DLQ++
			s.stats.DLQ++
			s.dlqSeq++
			item := model.DLQItem{ID: s.idBase + s.dlqSeq, AgentID: agentID, Source: r.Source, File: r.File,
				Offset: r.Offset, Raw: r.Raw, Stage: fail.Stage, Err: fail.Err, Ts: time.Now()}
			if err := s.store.InsertDLQ(item); err != nil {
				rollback()
				return res, err // 死信也入不了库 → 整批退回，agent 补传
			}
			s.dlqWM[key] = end
			s.wm[key] = end
			continue
		}
		s.idSeq++
		ev.EventID = s.idBase + s.idSeq
		evs = append(evs, *ev)
		s.wm[key] = end
	}
	if len(evs) > 0 {
		if err := s.store.InsertEvents(evs); err != nil {
			rollback()
			return res, err
		}
	}
	for _, ev := range evs {
		res.Accepted++
		s.stats.Total++
		s.stats.ByFormat[ev.Format]++
		s.stats.MaskHits += ev.MaskHits
		if ev.Tuple5Hint == "五元组完整" {
			s.stats.TupleOK++
		}
	}
	// 入库成功后才喂检测/判定（保证信号与案件都基于已持久化事实）
	s.detect.Observe(evs)
	for _, ev := range evs {
		s.verdict.OnEvent(ev)
	}
	return res, nil
}

// Replay 死信回放：用当前清洗规则重清原文，成功则入库并标记 replayed。
func (s *Service) Replay(d model.DLQItem) error {
	if d.Replayed {
		return fmt.Errorf("dlq %d 已回放过", d.ID)
	}
	meta := clean.Meta{AgentID: d.AgentID, Source: d.Source, Layer: "replay", File: d.File, Offset: d.Offset, RuleVer: s.conf().CleanRuleVer}
	ev, fail := s.cleaner.Clean(d.Raw, meta)
	if ev == nil {
		return fmt.Errorf("非事件行（表头等），不可回放")
	}
	if fail != nil {
		return fmt.Errorf("回放仍失败(%s): %s", fail.Stage, fail.Err)
	}
	s.mu.Lock()
	s.idSeq++
	ev.EventID = s.idBase + s.idSeq
	s.mu.Unlock()
	if err := s.store.InsertEvents([]model.Event{*ev}); err != nil {
		return err
	}
	if err := s.store.MarkReplayed(d.ID); err != nil {
		return err
	}
	s.detect.Observe([]model.Event{*ev})
	s.verdict.OnEvent(*ev)
	return nil
}