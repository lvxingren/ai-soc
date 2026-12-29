// Package config 平台配置：JSON 文件驱动，时长用字符串（"5m"），未给出字段取默认。
package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"time"
)

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

type ClickHouse struct {
	URL        string `json:"url"`      // 如 http://127.0.0.1:8123；留空=未配置（平台诚实降级）
	Database   string `json:"database"` // 默认 aisoc
	Username   string `json:"username"`
	Password   string `json:"password"`
	TimeoutSec int    `json:"timeout_sec"`
}

type Ingest struct {
	Token    string `json:"token"`     // agent 上报鉴权（留空=不校验，内网演示）
	MaxBatch int    `json:"max_batch"` // 单批上限，默认 2000
}

// Kafka 消费通道：既有日志管道（filebeat 等）→ topic → 平台清洗入库。
type Kafka struct {
	Enabled     bool     `json:"enabled"`
	Brokers     []string `json:"brokers"`      // 如 ["127.0.0.1:9092"]
	Topic       string   `json:"topic"`        // 默认 logs
	GroupID     string   `json:"group_id"`     // 默认 aisoc
	StartOffset string   `json:"start_offset"` // newest | oldest，默认 newest
}

// Auth 控制台认证（easm 惯例：PBKDF2 口令 + 服务端会话 cookie）。
// 启用且无账号时引导 admin/admin123，登录后应立即改密。
type Auth struct {
	Enabled    bool   `json:"enabled"`
	SessionTTL string `json:"session_ttl"`
}

// Appearance 控制台外观：黑/白主题与强调色，页面可配置。
type Appearance struct {
	Theme  string `json:"theme"`  // dark | light
	Accent string `json:"accent"` // #rrggbb
}

type Detect struct {
	SilenceWindow   string  `json:"silence_window"`    // S1 断流窗口，默认 5m
	ParseDropPP     float64 `json:"parse_drop_pp"`     // S2 解析成功率降幅阈值(pp)，默认 20
	BlockDropPP     float64 `json:"block_drop_pp"`     // S3 block 占比降幅阈值(pp)，默认 30
	CrossWindow     string  `json:"cross_window"`      // S4 双源对齐窗口，默认 60s
	ErrorSpikeRatio float64 `json:"error_spike_ratio"` // S5 错误日志倍率，默认 5
	TickPeriod      string  `json:"tick_period"`       // 巡检周期，默认 10s
	BaselineWindow  string  `json:"baseline_window"`   // 基线滑窗，默认 30m
}

type Query struct {
	DefaultRange string `json:"default_range"` // 默认 24h
	MaxRange     string `json:"max_range"`     // 默认 720h
	MaxLimit     int    `json:"max_limit"`     // 默认 500
}

type Config struct {
	ClickHouse    ClickHouse `json:"clickhouse"`
	Kafka         Kafka      `json:"kafka"`
	Auth          Auth       `json:"auth"`
	Appearance    Appearance `json:"appearance"`
	Ingest        Ingest     `json:"ingest"`
	Detect        Detect     `json:"detect"`
	Query         Query      `json:"query"`
	RetentionDays int        `json:"retention_days"`  // events TTL，默认 90
	CleanRuleVer  int        `json:"clean_rule_ver"`  // 默认 1
	DetectRuleVer int        `json:"detect_rule_ver"` // 默认 1

	SilenceWindowD  time.Duration `json:"-"`
	CrossWindowD    time.Duration `json:"-"`
	TickPeriodD     time.Duration `json:"-"`
	BaselineWindowD time.Duration `json:"-"`
	DefaultRangeD   time.Duration `json:"-"`
	MaxRangeD       time.Duration `json:"-"`
}

func DefaultConfig() *Config {
	return &Config{
		ClickHouse:      ClickHouse{Database: "aisoc", TimeoutSec: 10},
		Kafka:           Kafka{Topic: "logs", GroupID: "aisoc", StartOffset: "newest"},
		Auth:            Auth{Enabled: true, SessionTTL: "12h"},
		Appearance:      Appearance{Theme: "dark", Accent: "#35c28f"},
		Ingest:          Ingest{MaxBatch: 2000},
		Detect:          Detect{SilenceWindow: "5m", ParseDropPP: 20, BlockDropPP: 30, CrossWindow: "60s", ErrorSpikeRatio: 5, TickPeriod: "10s", BaselineWindow: "30m"},
		Query:           Query{DefaultRange: "24h", MaxRange: "720h", MaxLimit: 500},
		RetentionDays:   90,
		CleanRuleVer:    1,
		DetectRuleVer:   1,
		SilenceWindowD:  5 * time.Minute,
		CrossWindowD:    time.Minute,
		TickPeriodD:     10 * time.Second,
		BaselineWindowD: 30 * time.Minute,
		DefaultRangeD:   24 * time.Hour,
		MaxRangeD:       720 * time.Hour,
	}
}

// Load 读 JSON 配置；未知字段报错（防拼写错误静默失效）。
func Load(path string) (*Config, error) {
	cfg := DefaultConfig()
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("读配置: %w", err)
		}
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(cfg); err != nil {
			return nil, fmt.Errorf("解析配置: %w", err)
		}
	}
	if err := Normalize(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Normalize 默认值与时长解析（Load 与设置页保存共用）。
func Normalize(cfg *Config) error {
	durs := []struct {
		s   string
		d   *time.Duration
		def time.Duration
	}{
		{cfg.Detect.SilenceWindow, &cfg.SilenceWindowD, 5 * time.Minute},
		{cfg.Detect.CrossWindow, &cfg.CrossWindowD, time.Minute},
		{cfg.Detect.TickPeriod, &cfg.TickPeriodD, 10 * time.Second},
		{cfg.Detect.BaselineWindow, &cfg.BaselineWindowD, 30 * time.Minute},
		{cfg.Query.DefaultRange, &cfg.DefaultRangeD, 24 * time.Hour},
		{cfg.Query.MaxRange, &cfg.MaxRangeD, 720 * time.Hour},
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
	if cfg.ClickHouse.Database == "" {
		cfg.ClickHouse.Database = "aisoc"
	}
	if cfg.ClickHouse.TimeoutSec <= 0 {
		cfg.ClickHouse.TimeoutSec = 10
	}
	if cfg.Ingest.MaxBatch <= 0 {
		cfg.Ingest.MaxBatch = 2000
	}
	if cfg.Query.MaxLimit <= 0 {
		cfg.Query.MaxLimit = 500
	}
	if cfg.RetentionDays <= 0 {
		cfg.RetentionDays = 90
	}
	if cfg.CleanRuleVer <= 0 {
		cfg.CleanRuleVer = 1
	}
	if cfg.DetectRuleVer <= 0 {
		cfg.DetectRuleVer = 1
	}
	if cfg.Kafka.Topic == "" {
		cfg.Kafka.Topic = "logs"
	}
	if cfg.Kafka.GroupID == "" {
		cfg.Kafka.GroupID = "aisoc"
	}
	if cfg.Kafka.StartOffset != "oldest" {
		cfg.Kafka.StartOffset = "newest"
	}
	if cfg.Auth.SessionTTL == "" {
		cfg.Auth.SessionTTL = "12h"
	}
	if _, err := time.ParseDuration(cfg.Auth.SessionTTL); err != nil {
		return fmt.Errorf("auth.session_ttl 非法: %s", cfg.Auth.SessionTTL)
	}
	if cfg.Appearance.Theme == "" {
		cfg.Appearance.Theme = "dark"
	}
	if cfg.Appearance.Theme != "dark" && cfg.Appearance.Theme != "light" {
		return fmt.Errorf("appearance.theme 仅 dark/light: %s", cfg.Appearance.Theme)
	}
	if cfg.Appearance.Accent == "" {
		cfg.Appearance.Accent = "#35c28f"
	}
	if !hexColor.MatchString(cfg.Appearance.Accent) {
		return fmt.Errorf("appearance.accent 需 #rrggbb: %s", cfg.Appearance.Accent)
	}
	return nil
}

// Save 设置页落盘（tmp+rename 原子写，照 lts-portal/easm 惯例）。
func (c *Config) Save(path string) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
