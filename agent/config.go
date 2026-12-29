// agent 配置：采集目录/路径/层位 全部配置驱动（惯例照 safeline-event-collector / arl-whitelist-watch）。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"ai-soc/internal/model"
)

type Source struct {
	Name          string   `json:"name"`           // 源名（入库 source 字段）
	Layer         string   `json:"layer"`          // waf | host | net | app
	Paths         []string `json:"paths"`          // 文件路径，支持 glob
	Dirs          []string `json:"dirs"`           // 目录，递归监听其中所有文件
	FromBeginning bool     `json:"from_beginning"` // 首次发现是否从头读（默认只追新增）
}

type Config struct {
	AgentID         string   `json:"agent_id"`
	Platform        string   `json:"platform"` // 平台 base url
	Token           string   `json:"token"`
	Sources         []Source `json:"sources"`
	BatchSize       int      `json:"batch_size"`
	FlushInterval   string   `json:"flush_interval"`
	PollInterval    string   `json:"poll_interval"`
	HeartbeatInterval string `json:"heartbeat_interval"`
	SpoolDir        string   `json:"spool_dir"`
	StateFile       string   `json:"state_file"`

	FlushD     time.Duration `json:"-"`
	PollD      time.Duration `json:"-"`
	HeartbeatD time.Duration `json:"-"`
}

func loadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读配置: %w", err)
	}
	cfg := &Config{BatchSize: 500, SpoolDir: "./spool", StateFile: "./agent-state.json"}
	if err := json.Unmarshal(b, cfg); err != nil {
		return nil, fmt.Errorf("解析配置: %w", err)
	}
	if cfg.AgentID == "" {
		h, _ := os.Hostname()
		cfg.AgentID = h
	}
	if cfg.Platform == "" {
		return nil, fmt.Errorf("platform 必填")
	}
	if len(cfg.Sources) == 0 {
		// 允许空：采集源由平台配置中心下发（设置页可编辑）
		cfg.Sources = nil
	}
	for i, s := range cfg.Sources {
		if s.Name == "" || s.Layer == "" {
			return nil, fmt.Errorf("sources[%d] name/layer 必填", i)
		}
		if len(s.Paths) == 0 && len(s.Dirs) == 0 {
			return nil, fmt.Errorf("sources[%d] paths/dirs 至少一项", i)
		}
	}
	if err := cfg.normDurations(); err != nil {
		return nil, err
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 500
	}
	return cfg, nil
}

func (c *Config) normDurations() error {
	durs := []struct {
		s   string
		d   *time.Duration
		def time.Duration
	}{
		{c.FlushInterval, &c.FlushD, 2 * time.Second},
		{c.PollInterval, &c.PollD, time.Second},
		{c.HeartbeatInterval, &c.HeartbeatD, 10 * time.Second},
	}
	for _, e := range durs {
		if e.s == "" {
			*e.d = e.def
			continue
		}
		d, err := time.ParseDuration(e.s)
		if err != nil {
			return fmt.Errorf("时长字段 %q: %w", e.s, err)
		}
		*e.d = d
	}
	return nil
}

// applyRemote 平台配置中心下发 → 热应用（采集源/批量/间隔）；本地 platform/token/spool/state 不变。
func (c *Config) applyRemote(ac model.AgentConfig) error {
	if len(ac.Sources) > 0 {
		srcs := make([]Source, 0, len(ac.Sources))
		for _, s := range ac.Sources {
			srcs = append(srcs, Source{Name: s.Name, Layer: s.Layer, Paths: s.Paths, Dirs: s.Dirs, FromBeginning: s.FromBeginning})
		}
		c.Sources = srcs
	}
	if ac.BatchSize > 0 {
		c.BatchSize = ac.BatchSize
	}
	if ac.FlushInterval != "" {
		c.FlushInterval = ac.FlushInterval
	}
	if ac.PollInterval != "" {
		c.PollInterval = ac.PollInterval
	}
	if ac.HeartbeatInterval != "" {
		c.HeartbeatInterval = ac.HeartbeatInterval
	}
	return c.normDurations()
}

// discover 展开 paths glob + dirs 递归，返回 文件→源 映射。
func (c *Config) discover() map[string]Source {
	out := map[string]Source{}
	for _, s := range c.Sources {
		for _, p := range s.Paths {
			ms, err := filepath.Glob(p)
			if err != nil {
				continue
			}
			for _, m := range ms {
				if fi, err := os.Stat(m); err == nil && !fi.IsDir() {
					out[m] = s
				}
			}
		}
		for _, d := range s.Dirs {
			filepath.WalkDir(d, func(p string, de os.DirEntry, err error) error {
				if err != nil || de.IsDir() {
					return nil
				}
				out[p] = s
				return nil
			})
		}
	}
	return out
}