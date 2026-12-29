// Package detect 安全设备失效实时检测：只由真实入库日志驱动。
// S1 断流 / S2 清洗突变 / S3 拦截失效 / S4 双源矛盾 / S5 设备自报异常。
// 存储不可用时整体暂停并置 Degraded —— 不把"存储断了"误报成"设备失效"。
package detect

import (
	"fmt"
	"sync"
	"time"

	"ai-soc/internal/config"
	"ai-soc/internal/model"
	"ai-soc/internal/store"
)

// Signal 一条实时信号状态（控制台展示用）。
type Signal struct {
	Code    string    `json:"code"`
	Source  string    `json:"source"`
	Level   string    `json:"level"`
	Message string    `json:"message"`
	Evidence []uint64 `json:"evidence"`
	Ts      time.Time `json:"ts"`
}

type srcState struct {
	lastSeen   time.Time
	blockTuples []string // 近期 block 的五元组（S4 交叉用，环形上限 200）
}

type Detector struct {
	cfgMu sync.Mutex
	cfg   *config.Config
	store *store.Store
	mu    sync.Mutex
	srcs  map[string]*srcState
	alerts []model.Alert // 内存环（控制台即时可见；CH 另有持久化）
	signals []Signal
	degraded bool
	lastErr  string
	cooldown map[string]time.Time
	idSeq    uint64
}

func New(cfg *config.Config, st *store.Store) *Detector {
	return &Detector{cfg: cfg, store: st, srcs: map[string]*srcState{}, cooldown: map[string]time.Time{}}
}

// Reconfigure 设置热更新。
func (d *Detector) Reconfigure(cfg *config.Config) {
	d.cfgMu.Lock()
	d.cfg = cfg
	d.cfgMu.Unlock()
}

func (d *Detector) conf() *config.Config {
	d.cfgMu.Lock()
	defer d.cfgMu.Unlock()
	return d.cfg
}

// Observe ingest 成功后喂入真实事件（内存计数=事实）。
func (d *Detector) Observe(evs []model.Event) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, e := range evs {
		s := d.srcs[e.Source]
		if s == nil {
			s = &srcState{}
			d.srcs[e.Source] = s
		}
		if e.Ts.After(s.lastSeen) {
			s.lastSeen = e.Ts
		}
		if e.Action == "block" && e.Layer == "waf" {
			s.blockTuples = append(s.blockTuples, e.Tuple5)
			if len(s.blockTuples) > 200 {
				s.blockTuples = s.blockTuples[len(s.blockTuples)-200:]
			}
		}
	}
}

func (d *Detector) Degraded() (bool, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.degraded, d.lastErr
}

func (d *Detector) Signals() []Signal {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]Signal, len(d.signals))
	copy(out, d.signals)
	return out
}

func (d *Detector) Alerts() []model.Alert {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]model.Alert, len(d.alerts))
	copy(out, d.alerts)
	return out
}

// Tick 周期巡检：S1 用内存 lastSeen；S2/S3/S5 用 CH 窗口实查；S4 用 CH 交叉查询。
func (d *Detector) Tick(now time.Time) {
	if err := d.store.Health(); err != nil {
		d.mu.Lock()
		d.degraded, d.lastErr = true, err.Error()
		d.mu.Unlock()
		return
	}
	d.mu.Lock()
	d.degraded, d.lastErr = false, ""
	srcs := make([]string, 0, len(d.srcs))
	last := map[string]time.Time{}
	tuples := map[string][]string{}
	for name, s := range d.srcs {
		srcs = append(srcs, name)
		last[name] = s.lastSeen
		tuples[name] = append([]string{}, s.blockTuples...)
	}
	d.mu.Unlock()

	win := d.conf().BaselineWindowD
	rates, err := d.store.SourceRates(now.Add(-win), now)
	if err != nil {
		d.mu.Lock()
		d.degraded, d.lastErr = true, err.Error()
		d.mu.Unlock()
		return
	}
	base, err := d.store.SourceRates(now.Add(-2*win), now.Add(-win))
	if err != nil {
		base = map[string]store.SourceRate{}
	}
	var sigs []Signal
	for _, name := range srcs {
		// S1 断流
		if now.Sub(last[name]) > d.conf().SilenceWindowD {
			sigs = append(sigs, Signal{Code: "S1", Source: name, Level: "critical",
				Message: fmt.Sprintf("断流：%.0fs 无新日志（阈值 %s）", now.Sub(last[name]).Seconds(), d.conf().Detect.SilenceWindow), Ts: now})
		}
		cur, bas := rates[name], base[name]
		// S2 清洗突变（解析成功率 = 入库/(入库+DLQ)）
		curOK, basOK := parseRate(cur), parseRate(bas)
		if bas.Total+bas.DLQ > 20 && curOK-basOK < -d.conf().Detect.ParseDropPP {
			sigs = append(sigs, Signal{Code: "S2", Source: name, Level: "critical",
				Message: fmt.Sprintf("清洗突变：解析成功率 %.1f%% → %.1f%%（降 %.1fpp）", basOK, curOK, basOK-curOK), Ts: now})
		}
		// S3 拦截失效（block 占比突降）
		curB, basB := blockRate(cur), blockRate(bas)
		if bas.Total > 20 && curB-basB < -d.conf().Detect.BlockDropPP {
			sigs = append(sigs, Signal{Code: "S3", Source: name, Level: "critical",
				Message: fmt.Sprintf("拦截失效：block 占比 %.1f%% → %.1f%%（降 %.1fpp）", basB, curB, basB-curB), Ts: now})
		}
		// S5 设备自报异常（device_error 倍率）
		if bas.Total > 0 && cur.Total > 10 {
			curE, basE := float64(cur.Err)/float64(cur.Total), float64(bas.Err)/float64(bas.Total+1)
			if basE > 0 && curE/basE >= d.conf().Detect.ErrorSpikeRatio {
				sigs = append(sigs, Signal{Code: "S5", Source: name, Level: "warn",
					Message: fmt.Sprintf("设备自报异常：error 占比 %.2f%% → %.2f%%（%.1f 倍）", basE*100, curE*100, curE/basE), Ts: now})
			}
		}
		// S4 双源矛盾（同五元组 WAF block 而后端 2xx）
		seen := map[string]bool{}
		for _, tp := range tuples[name] {
			if seen[tp] {
				continue
			}
			seen[tp] = true
			waf, backend, err := d.store.CrossCheck(tp, now.Add(-d.conf().CrossWindowD), now)
			if err != nil || len(waf) == 0 || len(backend) == 0 {
				continue
			}
			ids := []uint64{waf[0].EventID, backend[0].EventID}
			sigs = append(sigs, Signal{Code: "S4", Source: name, Level: "critical",
				Message: fmt.Sprintf("双源矛盾：五元组 %s WAF=block 但后端存在 2xx（拦截未生效）", tp),
				Evidence: ids, Ts: now})
		}
	}
	d.mu.Lock()
	d.signals = sigs
	for _, s := range sigs {
		key := s.Code + "|" + s.Source
		if t, ok := d.cooldown[key]; ok && now.Sub(t) < d.conf().SilenceWindowD {
			continue
		}
		d.cooldown[key] = now
		d.idSeq++
		a := model.Alert{ID: d.idSeq, Signal: s.Code, Source: s.Source, Level: s.Level, Message: s.Message, EvidenceIDs: s.Evidence, Ts: now}
		d.alerts = append(d.alerts, a)
		if len(d.alerts) > 500 {
			d.alerts = d.alerts[len(d.alerts)-500:]
		}
		go d.store.InsertAlert(a) // 持久化失败不影响实时信号（CH 恢复后审计可查心跳缺口）
	}
	d.mu.Unlock()
}

func parseRate(r store.SourceRate) float64 {
	t := r.Total + r.DLQ
	if t == 0 {
		return 100
	}
	return float64(r.Total) / float64(t) * 100
}

func blockRate(r store.SourceRate) float64 {
	if r.Total == 0 {
		return 0
	}
	return float64(r.Block) / float64(r.Total) * 100
}