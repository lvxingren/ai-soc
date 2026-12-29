// Package clean 日志清洗流水线：格式识别 → 别名提取 → 时间归一 → 校验 → 脱敏 → 五元组组装。
// 字段别名表沿用 easm-platform/internal/logparse 的归一惯例并补齐 src_port；
// 脱敏规则沿用 lts-portal/mask.go 的正则口径。
// 五元组保持单字段 tuple5="src:port>dst:port/proto"，缺项 ? 占位并产出 tuple5_hint 提示。
package clean

import (
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"ai-soc/internal/model"
)

// Meta 一条日志的来源事实（agent 上报）。
type Meta struct {
	AgentID string
	Source  string
	Layer   string
	File    string
	Offset  int64
	RuleVer int
}

// Fail 清洗失败死信信息。
type Fail struct {
	Stage string // format | fields | time | validate
	Err   string
}

// 规范字段 → 常见列头/键别名（小写比较）。
var fieldAliases = map[string][]string{
	"src_ip":    {"src_ip", "source_ip", "srcip", "client_ip", "clientip", "remote_addr", "remote_ip", "sip", "src", "client"},
	"src_port":  {"src_port", "source_port", "srcport", "client_port", "remote_port", "sport"},
	"dst_ip":    {"dst_ip", "dest_ip", "destination_ip", "dstip", "server_addr", "server_ip", "dip", "dst", "dest"},
	"dst_port":  {"dst_port", "dest_port", "destination_port", "dstport", "server_port", "dport"},
	"protocol":  {"protocol", "proto", "prot", "l4_proto"},
	"timestamp": {"timestamp", "time", "ts", "@timestamp", "datetime", "date", "event_time", "log_time"},
	"uri":       {"uri", "url", "path", "request_uri", "request", "request_path"},
	"method":    {"method", "request_method", "http_method", "verb"},
	"status":    {"status", "status_code", "http_status", "response_code", "code"},
	"bytes":     {"bytes", "body_bytes_sent", "bytes_sent", "response_size", "size", "resp_bytes"},
	"action":    {"action", "act", "disposition", "block_action"},
	"user_id":   {"user_id", "userid", "uid", "user", "username", "account"},
	"host":      {"host", "hostname", "server_name", "http_host", "domain"},
	"level":     {"level", "severity", "log_level", "loglevel"},
}

var aliasToField = func() map[string]string {
	m := map[string]string{}
	for f, as := range fieldAliases {
		for _, a := range as {
			m[a] = f
		}
	}
	return m
}()

var (
	reNginx = regexp.MustCompile(`^(\S+) (\S+) (\S+) \[([^\]]+)\] "(\S+) (\S+) (\S+)" (\d{3}) (\d+|-) "([^"]*)" "([^"]*)"`)
	reSyslog = regexp.MustCompile(`^<(\d{1,3})>(\w{3} [ \d]\d \d{2}:\d{2}:\d{2}) (\S+) (.*)$`)
	reKV     = regexp.MustCompile(`(\w+)=("[^"]*"|\S+)`)
	reEmail  = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	reCNPh   = regexp.MustCompile(`\b1[3-9]\d{9}\b`)
	reIntlPh = regexp.MustCompile(`\+\d{8,15}\b`)
	reIDCard = regexp.MustCompile(`\b\d{17}[\dXx]\b`)
	reBank   = regexp.MustCompile(`\b\d{16,19}\b`)
	reInject = regexp.MustCompile(`(?i)(union\s+select|<script|\.\./\.\.|\\x27|or\s+1=1|\$\{jndi|sleep\(|benchmark\()`)
	reScan   = regexp.MustCompile(`(?i)(/\.env|/wp-admin|/wp-login|/phpmyadmin|/\.git/|/actuator|/console/|/owa/|/solr/)`)
)

// Cleaner 持有每文件 CSV 表头缓存（跨行状态）。
type Cleaner struct {
	headers map[string][]string
}

func New() *Cleaner { return &Cleaner{headers: map[string][]string{}} }

// Clean 清洗单行；失败返回 Fail（进 DLQ），不产出半成品事件。
func (c *Cleaner) Clean(line string, m Meta) (*model.Event, *Fail) {
	line = strings.TrimRight(line, "\r\n")
	if strings.TrimSpace(line) == "" {
		return nil, &Fail{Stage: "format", Err: "空行"}
	}
	fields, format, tsRaw, tsField := map[string]string{}, "", "", ""
	switch {
	case strings.HasPrefix(strings.TrimSpace(line), "{"):
		var obj map[string]any
		if err := jsonUnmarshal(line, &obj); err != nil {
			return nil, &Fail{Stage: "format", Err: "JSON 解析失败: " + err.Error()}
		}
		format = "json"
		for k, v := range obj {
			fields[normKey(k)] = scalar(v)
		}
	case reSyslog.MatchString(line):
		g := reSyslog.FindStringSubmatch(line)
		format = "syslog"
		fields["timestamp"], fields["host"], fields["msg"] = g[2], g[3], g[4]
		if pri, err := strconv.Atoi(g[1]); err == nil {
			fields["level"] = strconv.Itoa(pri % 8)
		}
	case reNginx.MatchString(line):
		g := reNginx.FindStringSubmatch(line)
		format = "nginx"
		fields["src_ip"], fields["timestamp"], fields["method"], fields["uri"], fields["status"], fields["bytes"] = g[1], g[4], g[5], g[6], g[8], g[9]
		fields["proto"] = "tcp"
		fields["src_port"] = "-" // nginx combined 无源端口，显式缺失
	default:
		if kvs := reKV.FindAllStringSubmatch(line, -1); len(kvs) >= 3 {
			format = "kv"
			for _, kv := range kvs {
				fields[normKey(kv[1])] = strings.Trim(kv[2], `"`)
			}
		} else if idx, isHeader := c.csvIndex(m.File, line); isHeader {
			return nil, nil // 表头行：非事件，调用方跳过
		} else if idx != nil {
			format = "csv"
			vals := splitCSV(line)
			for f, i := range idx {
				if i < len(vals) {
					fields[f] = vals[i]
				}
			}
		} else {
			return nil, &Fail{Stage: "format", Err: "无法识别格式（非 json/syslog/nginx/kv/csv）"}
		}
	}
	// 别名归一
	norm := map[string]string{}
	for k, v := range fields {
		if f, ok := aliasToField[normKey(k)]; ok {
			if _, dup := norm[f]; !dup {
				norm[f] = v
			}
		} else {
			norm[k] = v
		}
	}
	if t, ok := norm["timestamp"]; ok {
		tsRaw, tsField = t, "timestamp"
	}
	// 时间归一
	ts, tsSrc, terr := parseTime(tsRaw)
	if terr != nil {
		return nil, &Fail{Stage: "time", Err: terr.Error()}
	}
	if tsSrc == "recv" {
		tsSrc = "recv(源日志无时间字段)"
	} else {
		tsSrc = tsField + ":" + tsSrc
	}
	// 校验
	srcIP, srcPort := norm["src_ip"], norm["src_port"]
	dstIP, dstPort := norm["dst_ip"], norm["dst_port"]
	proto := norm["protocol"]
	for name, ip := range map[string]string{"src_ip": srcIP, "dst_ip": dstIP} {
		if ip != "" && ip != "-" && net.ParseIP(ip) == nil {
			return nil, &Fail{Stage: "validate", Err: name + " 非法: " + ip}
		}
	}
	status := atoiDefault(norm["status"], 0)
	if status < 0 || status > 599 {
		return nil, &Fail{Stage: "validate", Err: "status 越界: " + norm["status"]}
	}
	// 脱敏（原文与提取字段同口径）
	raw, hits := mask(line)
	for k, v := range norm {
		mv, h := mask(v)
		norm[k], hits = mv, hits+h
	}
	// 五元组组装 + 提示
	hints := []string{}
	pick := func(v, name string) string {
		if v == "" || v == "-" {
			hints = append(hints, "缺"+name+"：源日志无该字段")
			return "?"
		}
		return v
	}
	sIP, sPt := pick(srcIP, "src_ip"), pick(srcPort, "src_port")
	dIP, dPt := pick(dstIP, "dst_ip"), pick(dstPort, "dst_port")
	pr := pick(proto, "protocol")
	if pr == "?" {
		pr = "tcp"
		hints = append(hints, "protocol 缺省推断为 tcp（标记 inferred）")
	}
	if dPt == "?" && (strings.HasPrefix(norm["uri"], "https") || norm["scheme"] == "https") {
		dPt, pr = "443", "tcp"
		hints = append(hints, "dst_port 由 https scheme 推断 443（标记 inferred）")
	}
	tuple5 := sIP + ":" + sPt + ">" + dIP + ":" + dPt + "/" + pr
	hint := strings.Join(hints, "；")
	if hint == "" {
		hint = "五元组完整"
	}
	uri := norm["uri"]
	if req := norm["request"]; req != "" && uri == "" {
		uri = req
	}
	class := classify(uri, raw, norm["level"], status)
	return &model.Event{
		Ts: ts, RecvTs: time.Now(), TsSource: tsSrc,
		AgentID: m.AgentID, Source: m.Source, Layer: m.Layer, File: m.File, Offset: m.Offset,
		Tuple5: tuple5, Tuple5Hint: hint,
		URI: uri, Method: strings.ToUpper(norm["method"]), Status: status,
		Bytes: int64(atoiDefault(norm["bytes"], 0)), Action: actionOf(norm["action"]),
		UserID: norm["user_id"], Class: class, Format: format, MaskHits: hits,
		Raw: raw, RuleVer: m.RuleVer,
	}, nil
}

// csvIndex 首行作表头缓存；返回 (规范字段→列号, 是否表头行)。
func (c *Cleaner) csvIndex(file, line string) (map[string]int, bool) {
	if h, ok := c.headers[file]; ok {
		return indexHeader(h), false
	}
	if strings.Contains(line, ",") && !strings.Contains(line, "=") {
		h := splitCSV(line)
		if idx := indexHeader(h); len(idx) >= 2 {
			c.headers[file] = h
			return nil, true // 表头行本身不入事件
		}
	}
	return nil, false
}

func indexHeader(h []string) map[string]int {
	idx := map[string]int{}
	for i, col := range h {
		if f, ok := aliasToField[normKey(col)]; ok {
			idx[f] = i
		}
	}
	return idx
}

func splitCSV(line string) []string {
	var out []string
	var cur strings.Builder
	inQ := false
	for _, r := range line {
		switch {
		case r == '"':
			inQ = !inQ
		case r == ',' && !inQ:
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	return append(out, cur.String())
}

func jsonUnmarshal(s string, v any) error { return json.Unmarshal([]byte(s), v) }

func normKey(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func scalar(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	case nil:
		return ""
	default:
		return fmt.Sprint(t)
	}
}

func atoiDefault(s string, def int) int {
	if s == "" || s == "-" {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return def
	}
	return n
}

func actionOf(s string) string {
	switch strings.ToLower(s) {
	case "block", "deny", "drop", "reject", "拦截":
		return "block"
	case "pass", "allow", "accept", "放行":
		return "pass"
	case "":
		return "-"
	default:
		return strings.ToLower(s)
	}
}

var timeLayouts = []string{
	time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05.999", "2006-01-02 15:04:05",
	"2006/01/02 15:04:05", "02/Jan/2006:15:04:05 -0700", "Jan _2 15:04:05", "2006-01-02T15:04:05",
}

// parseTime 多格式归一；unix 秒/毫秒自适应；无时间字段用接收时间并标注。
func parseTime(s string) (time.Time, string, error) {
	if s == "" || s == "-" {
		return time.Now(), "recv", nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 1e9 {
		if n > 1e12 {
			return time.UnixMilli(n), "unix_ms", nil
		}
		return time.Unix(n, 0), "unix_s", nil
	}
	for _, l := range timeLayouts {
		if t, err := time.Parse(l, s); err == nil {
			if l == "Jan _2 15:04:05" {
				t = t.AddDate(time.Now().Year(), 0, 0) // syslog 无年份：补当前年（事实标注）
				return t, "rfc3164(年补当前)", nil
			}
			return t, l, nil
		}
	}
	return time.Time{}, "", fmt.Errorf("时间无法归一: %q", s)
}

// mask 脱敏：证件号→银行卡→手机号→国际电话→邮箱 顺序，返回命中处数。
func mask(s string) (string, int) {
	hits := 0
	sub := func(re *regexp.Regexp, f func(string) string) {
		s = re.ReplaceAllStringFunc(s, func(m string) string { hits++; return f(m) })
	}
	sub(reIDCard, func(m string) string { return m[:6] + "********" + m[14:] })
	sub(reBank, func(m string) string { return m[:4] + "********" + m[len(m)-4:] })
	sub(reCNPh, func(m string) string { return m[:3] + "****" + m[7:] })
	sub(reIntlPh, func(m string) string { return m[:3] + "****" + m[len(m)-2:] })
	sub(reEmail, func(m string) string {
		at := strings.Index(m, "@")
		if at <= 1 {
			return "***" + m[at:]
		}
		return m[:1] + "***" + m[at:]
	})
	return s, hits
}

func classify(uri, raw, level string, status int) string {
	switch {
	case reInject.MatchString(uri) || reInject.MatchString(raw):
		return "injection"
	case reScan.MatchString(uri):
		return "scan"
	case strings.Contains(uri, "login") && status == 401:
		return "brute"
	case level != "" && atoiDefault(level, 9) <= 3:
		return "device_error"
	default:
		return "normal"
	}
}