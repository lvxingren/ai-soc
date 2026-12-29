// Package kafka Kafka 消费通道：既有日志管道（filebeat/自产者）→ topic → 直接清洗入库。
// 消息协议与 agent HTTP 上报同构：{"agent_id","records":[{source,layer,file,inode,offset,raw}]}
// 或单条 {"agent_id","source","layer","file","offset","raw"}。
package kafka

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	kafkago "github.com/segmentio/kafka-go"

	"ai-soc/internal/config"
	"ai-soc/internal/ingest"
)

type Status struct {
	Running   bool      `json:"running"`
	Consumed  uint64    `json:"consumed"`
	LastError string    `json:"last_error"`
	LastMsg   time.Time `json:"last_msg"`
	Brokers   []string  `json:"brokers"`
	Topic     string    `json:"topic"`
	GroupID   string    `json:"group_id"`
}

type Consumer struct {
	ingest *ingest.Service
	mu     sync.Mutex
	st     Status
	cancel context.CancelFunc
	done   chan struct{}
}

func New(ing *ingest.Service) *Consumer { return &Consumer{ingest: ing} }

func (c *Consumer) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.st
}

// Start 按配置启动消费；未启用/参数不全时停止并如实标注。
func (c *Consumer) Start(cfg config.Kafka) {
	c.Stop()
	c.mu.Lock()
	c.st.Brokers, c.st.Topic, c.st.GroupID = cfg.Brokers, cfg.Topic, cfg.GroupID
	if !cfg.Enabled || len(cfg.Brokers) == 0 || cfg.Topic == "" {
		c.st.Running, c.st.LastError = false, ""
		c.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel, c.done = cancel, make(chan struct{})
	c.st.Running, c.st.LastError = true, ""
	c.mu.Unlock()
	go c.run(ctx, cfg)
}

func (c *Consumer) Stop() {
	c.mu.Lock()
	cancel, done := c.cancel, c.done
	c.cancel, c.done = nil, nil
	c.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (c *Consumer) run(ctx context.Context, cfg config.Kafka) {
	defer close(c.done)
	start := kafkago.LastOffset
	if cfg.StartOffset == "oldest" {
		start = kafkago.FirstOffset
	}
	r := kafkago.NewReader(kafkago.ReaderConfig{
		Brokers:     cfg.Brokers,
		Topic:       cfg.Topic,
		GroupID:     cfg.GroupID,
		StartOffset: start,
		MinBytes:    1,
		MaxBytes:    10 << 20,
		MaxWait:     500 * time.Millisecond,
	})
	defer r.Close()
	for {
		m, err := r.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			c.mu.Lock()
			c.st.LastError = err.Error()
			c.mu.Unlock()
			time.Sleep(time.Second) // broker 不可达：退避重试，状态如实可见
			continue
		}
		if err := c.handle(m.Value); err != nil {
			c.mu.Lock()
			c.st.LastError = err.Error()
			c.mu.Unlock()
			// 入库失败不 commit：kafka 保留 offset，恢复后重投（与 agent spool 同语义）
			continue
		}
		if err := r.CommitMessages(ctx, m); err != nil && ctx.Err() == nil {
			c.mu.Lock()
			c.st.LastError = "commit: " + err.Error()
			c.mu.Unlock()
		}
		c.mu.Lock()
		c.st.Consumed++
		c.st.LastMsg = time.Now()
		c.st.LastError = ""
		c.mu.Unlock()
	}
}

// handle 解码 → 直接走 ingest（清洗→入库→检测/判定），与 HTTP 通道同链路。
func (c *Consumer) handle(val []byte) error {
	var b struct {
		AgentID string          `json:"agent_id"`
		Records []ingest.Record `json:"records"`
		ingest.Record
	}
	if err := json.Unmarshal(val, &b); err != nil {
		return err
	}
	recs := b.Records
	if len(recs) == 0 && b.Raw != "" {
		recs = []ingest.Record{b.Record}
	}
	if len(recs) == 0 {
		return nil // 空消息跳过
	}
	agentID := b.AgentID
	if agentID == "" {
		agentID = "kafka"
	}
	_, err := c.ingest.Handle(agentID, recs)
	return err
}