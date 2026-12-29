// agent 主循环：发现文件 → tail 增量 → 批量上报 → 失败落 spool 补传 → 心跳上报断点/滞后。
// 全事实：只读真实文件、只报真实计数；平台断联时日志留本地 spool，不丢不造。
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"time"

	"ai-soc/internal/model"
)

const version = "1.0.0"

type batch struct {
	AgentID  string   `json:"agent_id"`
	Hostname string   `json:"hostname"`
	Records  []Record `json:"records"`
}

type agent struct {
	cfg     *Config
	host    string
	client  *http.Client
	tailers map[string]*tailer
	state   stateFile
	sent    uint64
	dropped uint64
	lastErr string
}

func main() {
	cfgPath := flag.String("c", "agent.json", "配置文件路径")
	once := flag.Bool("once", false, "只跑一轮后退出（调试用）")
	flag.Parse()
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		log.Fatalf("agent 配置错误: %v", err)
	}
	host, _ := os.Hostname()
	a := &agent{
		cfg: cfg, host: host,
		client:  &http.Client{Timeout: 15 * time.Second},
		tailers: map[string]*tailer{},
		state:   loadState(cfg.StateFile),
	}
	if err := os.MkdirAll(cfg.SpoolDir, 0o755); err != nil {
		log.Fatalf("创建 spool 目录失败: %v", err)
	}
	log.Printf("agent %s 启动: platform=%s 源=%d spool=%s", cfg.AgentID, cfg.Platform, len(cfg.Sources), cfg.SpoolDir)
	a.cycle()
	a.heartbeat()
	if *once {
		return
	}
	poll := time.NewTicker(cfg.PollD)
	flush := time.NewTicker(cfg.FlushD)
	hb := time.NewTicker(cfg.HeartbeatD)
	cfgT := time.NewTicker(15 * time.Second) // 平台配置中心拉取
	defer poll.Stop()
	defer flush.Stop()
	defer hb.Stop()
	defer cfgT.Stop()
	var lastCfg time.Time
	for {
		select {
		case <-poll.C:
			a.cycle()
		case <-flush.C:
			a.drainSpool()
		case <-hb.C:
			a.heartbeat()
		case <-cfgT.C:
			ac, ok := a.pullConfig()
			if !ok || !ac.UpdatedAt.After(lastCfg) {
				continue
			}
			if err := a.cfg.applyRemote(ac); err != nil {
				log.Printf("平台配置应用失败: %v", err)
				continue
			}
			lastCfg = ac.UpdatedAt
			live := a.cfg.discover()
			for p := range a.tailers {
				if _, ok := live[p]; !ok {
					delete(a.tailers, p) // 移除已删采集源；offset 状态保留可恢复
				}
			}
			poll.Reset(a.cfg.PollD)
			flush.Reset(a.cfg.FlushD)
			hb.Reset(a.cfg.HeartbeatD)
			log.Printf("平台配置已热应用: sources=%d batch=%d flush=%s", len(a.cfg.Sources), a.cfg.BatchSize, a.cfg.FlushD)
		}
	}
}

// pullConfig 拉取平台配置中心下发的运行配置（404=无下发，沿用本地）。
func (a *agent) pullConfig() (model.AgentConfig, bool) {
	req, err := http.NewRequest("GET", a.cfg.Platform+"/api/agent/config?agent_id="+url.QueryEscape(a.cfg.AgentID), nil)
	if err != nil {
		return model.AgentConfig{}, false
	}
	if a.cfg.Token != "" {
		req.Header.Set("X-Agent-Token", a.cfg.Token)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return model.AgentConfig{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return model.AgentConfig{}, false
	}
	var ac model.AgentConfig
	if json.NewDecoder(resp.Body).Decode(&ac) != nil {
		return model.AgentConfig{}, false
	}
	return ac, true
}

// cycle 一轮：发现→读→攒批→发送（失败落 spool）→推进断点。
func (a *agent) cycle() {
	files := a.cfg.discover()
	var pending []Record
	for path, src := range files {
		t := a.tailers[path]
		if t == nil {
			t = &tailer{path: path, src: src, st: a.state.Files[path]}
			a.tailers[path] = t
		}
		if err := t.open(src.FromBeginning); err != nil {
			a.lastErr = fmt.Sprintf("open %s: %v", path, err)
			continue
		}
		recs, err := t.readLines()
		if err != nil {
			a.lastErr = fmt.Sprintf("read %s: %v", path, err)
		}
		pending = append(pending, recs...)
	}
	// 分批发送
	for len(pending) > 0 {
		n := a.cfg.BatchSize
		if n > len(pending) {
			n = len(pending)
		}
		chunk := pending[:n]
		pending = pending[n:]
		if err := a.send(chunk); err != nil {
			a.lastErr = err.Error()
			a.spool(chunk)
		} else {
			a.sent += uint64(len(chunk))
		}
	}
	// 断点推进：发送成功或已落 spool 才持久化（崩溃窗口不丢已读数据）
	for path, t := range a.tailers {
		a.state.Files[path] = t.pos()
	}
	if err := saveState(a.cfg.StateFile, a.state); err != nil {
		a.lastErr = "save state: " + err.Error()
	}
}

func (a *agent) send(recs []Record) error {
	b, _ := json.Marshal(batch{AgentID: a.cfg.AgentID, Hostname: a.host, Records: recs})
	req, err := http.NewRequest("POST", a.cfg.Platform+"/api/ingest", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if a.cfg.Token != "" {
		req.Header.Set("X-Agent-Token", a.cfg.Token)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		var e struct {
			Error string `json:"error"`
		}
		json.NewDecoder(resp.Body).Decode(&e)
		return fmt.Errorf("ingest HTTP %d: %s", resp.StatusCode, e.Error)
	}
	return nil
}

// spool 失败批次落盘（按时间命名，补传按名排序=按时间序）。
func (a *agent) spool(recs []Record) {
	b, _ := json.Marshal(batch{AgentID: a.cfg.AgentID, Hostname: a.host, Records: recs})
	name := filepath.Join(a.cfg.SpoolDir, fmt.Sprintf("spool-%d.json", time.Now().UnixNano()))
	if err := os.WriteFile(name, b, 0o644); err != nil {
		a.dropped += uint64(len(recs))
		a.lastErr = "spool write: " + err.Error()
	}
}

func (a *agent) spoolFiles() []string {
	ms, _ := filepath.Glob(filepath.Join(a.cfg.SpoolDir, "spool-*.json"))
	sort.Strings(ms)
	return ms
}

// drainSpool 平台恢复后按序补传。
func (a *agent) drainSpool() {
	for _, f := range a.spoolFiles() {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var bt batch
		if err := json.Unmarshal(b, &bt); err != nil {
			os.Remove(f) // 坏文件不阻塞补传
			continue
		}
		if err := a.send(bt.Records); err != nil {
			a.lastErr = "spool resend: " + err.Error()
			return // 平台仍不可用，下轮再试
		}
		a.sent += uint64(len(bt.Records))
		os.Remove(f)
	}
}

// heartbeat 上报真实断点/滞后/spool 积压。
func (a *agent) heartbeat() {
	files := map[string]any{}
	for path, t := range a.tailers {
		entry := map[string]any{"inode": t.inode, "offset": t.offset}
		if fi, err := os.Stat(path); err == nil {
			entry["lag_sec"] = lagSec(fi)
		}
		files[path] = entry
	}
	hb := map[string]any{
		"agent_id": a.cfg.AgentID, "hostname": a.host, "version": version,
		"last_beat": time.Now(), "spool": len(a.spoolFiles()), "files": files,
		"sent": a.sent, "dropped": a.dropped, "last_error": a.lastErr,
	}
	b, _ := json.Marshal(hb)
	req, err := http.NewRequest("POST", a.cfg.Platform+"/api/agent/heartbeat", bytes.NewReader(b))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if a.cfg.Token != "" {
		req.Header.Set("X-Agent-Token", a.cfg.Token)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		a.lastErr = "heartbeat: " + err.Error()
		return
	}
	resp.Body.Close()
}