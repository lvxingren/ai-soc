// Package verdict 五档判定：消费清洗入库后的真实日志（内存派生案件，证据 ID 指向 CH）。
// 档位：已拦截 / 试探扫描 / 尝试未落地 / 疑似成功 / 确认成功；确认需 ≥2 层独立证据闭环。
package verdict

import (
	"strings"
	"sync"
	"time"

	"ai-soc/internal/model"
)

// Sink 告警出口（engine 接 store.InsertAlert + 内存环）。
type Sink func(model.Alert)

type Engine struct {
	mu      sync.Mutex
	cases   map[string]*model.Case
	byID    map[uint64]*model.Case
	flags   map[uint64]*caseFlags
	sink    Sink
	ruleVer int
	idSeq   uint64
	now     func() time.Time
}

// caseFlags 案件内跨层证据累积（只来自真实入库事件）。
type caseFlags struct {
	wafInject bool
	wafBlock  bool
}

func New(ruleVer int, sink Sink) *Engine {
	return &Engine{cases: map[string]*model.Case{}, byID: map[uint64]*model.Case{}, flags: map[uint64]*caseFlags{}, sink: sink, ruleVer: ruleVer, now: time.Now}
}

func (e *Engine) Cases() []*model.Case {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]*model.Case, 0, len(e.cases))
	for _, c := range e.cases {
		out = append(out, c)
	}
	return out
}

func (e *Engine) Case(id uint64) *model.Case {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.byID[id]
}

// tuple5 "src:port>dst:port/proto" → srcIP, dstHost（缺项 ? 原样保留，事实不补造）。
func splitTuple(t string) (string, string) {
	half := strings.SplitN(t, ">", 2)
	src := strings.SplitN(half[0], ":", 2)[0]
	dst := "?"
	if len(half) == 2 {
		dst = strings.SplitN(half[1], ":", 2)[0]
	}
	return src, dst
}

// OnEvent 每条真实入库事件驱动一次判定。
func (e *Engine) OnEvent(ev model.Event) {
	src, dst := splitTuple(ev.Tuple5)
	key := src + "|" + dst + "|" + ev.URI
	e.mu.Lock()
	defer e.mu.Unlock()
	c := e.cases[key]
	if c == nil {
		e.idSeq++
		c = &model.Case{ID: e.idSeq, SrcIP: src, DstHost: dst, URI: ev.URI, OpenedAt: ev.Ts, Status: "open"}
		e.cases[key] = c
		e.byID[c.ID] = c
	}
	c.EventIDs = append(c.EventIDs, ev.EventID)
	if len(c.EventIDs) > 500 {
		c.EventIDs = c.EventIDs[len(c.EventIDs)-500:]
	}
	c.UpdatedAt = ev.Ts
	f := e.flags[c.ID]
	if f == nil {
		f = &caseFlags{}
		e.flags[c.ID] = f
	}
	if ev.Layer == "waf" && ev.Class == "injection" {
		f.wafInject = true
	}
	if ev.Layer == "waf" && ev.Action == "block" {
		f.wafBlock = true
	}
	score, tier, reasons := e.score(ev, f)
	e.idSeq++
	v := &model.Verdict{ID: e.idSeq, CaseID: c.ID, Tier: tier, Score: score, Reasons: reasons,
		EvidenceIDs: []uint64{ev.EventID}, RuleVer: e.ruleVer, Ts: ev.Ts}
	c.VerdictIDs = append(c.VerdictIDs, v.ID)
	if len(c.VerdictIDs) > 200 {
		c.VerdictIDs = c.VerdictIDs[len(c.VerdictIDs)-200:]
	}
	c.Current = v
	if tier == "疑似成功" || tier == "确认成功" {
		e.sink(model.Alert{ID: e.idSeq, Signal: "V-" + tier, Source: ev.Source, Level: "critical",
			Message: strings.Join(reasons, "；"), EvidenceIDs: v.EvidenceIDs, Ts: ev.Ts})
	}
}

// score 事实打分：只用清洗字段与案件内已入库的跨层证据，不引入模拟状态。
func (e *Engine) score(ev model.Event, f *caseFlags) (int, string, []string) {
	l2ok := ev.Layer == "app" || ev.Layer == "host"
	bulk := ev.Bytes > 100*1024
	injection := ev.Class == "injection"
	scan := ev.Class == "scan"
	brute := ev.Class == "brute"
	blocked := ev.Action == "block"
	ok2xx := ev.Status >= 200 && ev.Status < 300
	switch {
	case f.wafInject && l2ok && ok2xx && bulk:
		return 92, "确认成功", []string{"WAF 层注入特征命中", "后端层 2xx 且大响应（≥2 层独立证据闭环）"}
	case (f.wafInject || injection) && l2ok && ok2xx:
		return 75, "疑似成功", []string{"注入特征命中", "后端 2xx（响应体量待核）"}
	case injection && blocked:
		return 5, "已拦截", []string{"注入特征命中但 WAF action=block"}
	case injection:
		return 40, "尝试未落地", []string{"注入特征命中，无后端成功证据"}
	case brute && ok2xx && l2ok:
		return 65, "疑似成功", []string{"登录爆破特征且出现 200（弱口令可能命中）"}
	case brute:
		return 25, "试探扫描", []string{"登录失败聚集（401）"}
	case scan:
		if blocked {
			return 5, "已拦截", []string{"探测路径命中且被拦截"}
		}
		return 20, "试探扫描", []string{"敏感路径探测"}
	case blocked:
		return 5, "已拦截", []string{"设备 action=block"}
	case l2ok && ev.Status >= 500:
		return 40, "尝试未落地", []string{"后端 5xx（攻击可能触发异常但未成功）"}
	default:
		return 10, "试探扫描", []string{"常规流量基线"}
	}
}