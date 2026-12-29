// AI-SOC 平台入口：采集接收 → 清洗 → ClickHouse 入库 → 实时设备失效检测。
// 全事实口径：无模拟数据；存储未配置/不可用时控制台诚实降级。
package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"ai-soc/internal/api"
	"ai-soc/internal/config"
	"ai-soc/internal/engine"
	"ai-soc/internal/web"
)

func main() {
	addr := flag.String("addr", ":8090", "监听地址")
	cfgPath := flag.String("config", "", "配置文件路径（留空=默认值，ClickHouse 未配置）")
	flag.Parse()
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("配置错误: %v", err)
	}
	p := engine.New(cfg, *cfgPath)
	p.Start()
	defer p.Stop()

	mux := http.NewServeMux()
	api.New(p).Routes(mux)
	// Next.js 静态 SPA 内嵌（easm 惯例）：/next/ 前缀，根路径重定向。
	mux.Handle("/next/", web.Handler())
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/next/", http.StatusFound)
	})

	if cfg.ClickHouse.URL == "" {
		log.Printf("警告: clickhouse.url 未配置 —— 日志将不入库，agent 批次会落 spool 等待联调")
	}
	log.Printf("AI-SOC 平台启动 %s（clean_rule_ver=%d detect_rule_ver=%d）", *addr, cfg.CleanRuleVer, cfg.DetectRuleVer)
	go func() {
		if err := http.ListenAndServe(*addr, mux); err != nil {
			log.Fatal(err)
		}
	}()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	log.Printf("收到退出信号，停止巡检")
}