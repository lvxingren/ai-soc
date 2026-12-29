// Package model 全平台数据模型。
// 事实口径：Event 只来自 agent 上报的真实日志经清洗后的产物；
// 五元组保持单字段 Tuple5（不拆散），缺项以 ? 占位并附 Tuple5Hint 提示。
package model

import (
	"encoding/json"
	"strconv"
	"time"
)

// Event 一条清洗入库后的日志。
type Event struct {
	EventID    uint64    `json:"event_id,string"` // 超 JS 安全整数，JSON 一律字符串
	Ts         time.Time `json:"ts"`              // 日志自身时间（归一后）
	RecvTs     time.Time `json:"recv_ts"`         // 平台接收时间
	TsSource   string    `json:"ts_source"`       // 时间取自哪个字段/推断方式
	AgentID    string    `json:"agent_id"`
	Source     string    `json:"source"` // agent 配置的源名
	Layer      string    `json:"layer"`  // waf | host | net | app
	File       string    `json:"file"`   // 来源文件绝对路径
	Offset     int64     `json:"offset"` // 该行在文件中的起始字节偏移（幂等水位）
	Tuple5     string    `json:"tuple5"` // "src:port>dst:port/proto" 单字段保持
	Tuple5Hint string    `json:"tuple5_hint"`
	URI        string    `json:"uri"`
	Method     string    `json:"method"`
	Status     int       `json:"status"`
	Bytes      int64     `json:"bytes"`
	Action     string    `json:"action"` // pass | block | -（设备动作，无则 -）
	UserID     string    `json:"user_id"`
	Class      string    `json:"class"` // 清洗期攻击特征分类：injection/scan/brute/beacon/normal…
	Format     string    `json:"format"` // 识别出的日志格式
	MaskHits   int       `json:"mask_hits"` // 脱敏命中处数
	Raw        string    `json:"raw"`       // 原文（脱敏后）
	RuleVer    int       `json:"rule_ver"`
}

// AgentState agent 心跳事实：每文件断点与滞后。
type AgentState struct {
	AgentID   string             `json:"agent_id"`
	Hostname  string             `json:"hostname"`
	Version   string             `json:"version"`
	LastBeat  time.Time          `json:"last_beat"`
	Spool     int                `json:"spool"` // 本地积压批次数
	Files     map[string]FilePos `json:"files"`
	Sent      uint64             `json:"sent"`
	Dropped   uint64             `json:"dropped"`
	LastError string             `json:"last_error"`
}

// FilePos 单文件采集断点（inode 防轮转误续）。
type FilePos struct {
	Inode   uint64    `json:"inode"`
	Offset  int64     `json:"offset"`
	LagSec  float64   `json:"lag_sec"` // 文件末次修改距今
	ReadErr string    `json:"read_err,omitempty"`
	Updated time.Time `json:"updated"`
}

// AgentSource agent 采集源规格（设置页可编辑，agent 拉取热应用）。
type AgentSource struct {
	Name          string   `json:"name"`
	Layer         string   `json:"layer"`
	Paths         []string `json:"paths"`
	Dirs          []string `json:"dirs"`
	FromBeginning bool     `json:"from_beginning"`
}

// AgentConfig 平台下发的 agent 运行配置（agent-configs.json 落盘）。
type AgentConfig struct {
	AgentID           string        `json:"agent_id"`
	Sources           []AgentSource `json:"sources"`
	BatchSize         int           `json:"batch_size"`
	FlushInterval     string        `json:"flush_interval"`
	PollInterval      string        `json:"poll_interval"`
	HeartbeatInterval string        `json:"heartbeat_interval"`
	UpdatedAt         time.Time     `json:"updated_at"`
}

// Alert 告警/信号（带证据）。
type Alert struct {
	ID         uint64    `json:"id,string"`
	Signal     string    `json:"signal"` // S1..S5 / V-*
	Source     string    `json:"source"`
	Level      string    `json:"level"` // info | warn | critical
	Message    string    `json:"message"`
	EvidenceIDs []uint64 `json:"evidence_ids"`
	Ts         time.Time `json:"ts"`
}

// DLQItem 清洗失败死信：原文+原因，可回放。
type DLQItem struct {
	ID      uint64    `json:"id,string"`
	AgentID string    `json:"agent_id"`
	Source  string    `json:"source"`
	File    string    `json:"file"`
	Offset  int64     `json:"offset"`
	Raw     string    `json:"raw"`
	Stage   string    `json:"stage"` // format | fields | time | validate
	Err     string    `json:"err"`
	Ts      time.Time `json:"ts"`
	Replayed bool     `json:"replayed"`
}

// AuditEntry 操作审计。
type AuditEntry struct {
	Ts     time.Time `json:"ts"`
	Actor  string    `json:"actor"`
	Action string    `json:"action"`
	Detail string    `json:"detail"`
}

// Verdict 五档判定（消费清洗后的真实日志，内存派生）。
type Verdict struct {
	ID          uint64    `json:"id,string"`
	CaseID      uint64    `json:"case_id,string"`
	Tier        string    `json:"tier"`
	Score       int       `json:"score"`
	Reasons     []string  `json:"reasons"`
	EvidenceIDs []uint64  `json:"evidence_ids"`
	RuleVer     int       `json:"rule_ver"`
	Ts          time.Time `json:"ts"`
}

// Case 同源同目标聚合案件（内存派生，证据指向 CH 中的真实事件）。
type Case struct {
	ID         uint64    `json:"id,string"`
	SrcIP      string    `json:"src_ip"`
	DstHost    string    `json:"dst_host"`
	URI        string    `json:"uri"`
	OpenedAt   time.Time `json:"opened_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	EventIDs   []uint64  `json:"event_ids"`
	VerdictIDs []uint64  `json:"verdict_ids"`
	Current    *Verdict  `json:"current"`
	Status     string    `json:"status"` // open | closed
}

// 五元组/证据 ID 切片字符串化（encoding/json 的 ,string 对切片无效，须自定义）。
func uidStrings(ids []uint64) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = strconv.FormatUint(id, 10)
	}
	return out
}

func (a Alert) MarshalJSON() ([]byte, error) {
	type alias Alert
	return json.Marshal(struct {
		alias
		EvidenceIDs []string `json:"evidence_ids"`
	}{alias(a), uidStrings(a.EvidenceIDs)})
}

func (v Verdict) MarshalJSON() ([]byte, error) {
	type alias Verdict
	return json.Marshal(struct {
		alias
		EvidenceIDs []string `json:"evidence_ids"`
	}{alias(v), uidStrings(v.EvidenceIDs)})
}

func (c Case) MarshalJSON() ([]byte, error) {
	type alias Case
	return json.Marshal(struct {
		alias
		EventIDs   []string `json:"event_ids"`
		VerdictIDs []string `json:"verdict_ids"`
	}{alias(c), uidStrings(c.EventIDs), uidStrings(c.VerdictIDs)})
}