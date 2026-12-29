// Package testutil 测试用 ClickHouse HTTP 模拟服务：按 JSONEachRow 协议存取内存表。
// 仅测试使用；生产路径永远连真实 ClickHouse。
package testutil

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
)

type CH struct {
	Server     *httptest.Server
	mu         sync.Mutex
	Tables     map[string][]map[string]any
	Queries    []string
	FailInsert bool
}

var reInsert = regexp.MustCompile(`INSERT INTO \w+\.(\w+)`)
var reSelect = regexp.MustCompile(`SELECT \* FROM \w+\.(\w+)`)
var reCount = regexp.MustCompile(`SELECT count\(\) c FROM \w+\.(\w+)`)
var reAlter = regexp.MustCompile(`ALTER TABLE \w+\.(\w+) UPDATE replayed=1 WHERE id=(\d+)`)
var reWin = regexp.MustCompile(`toDateTime64\('([^']+)',3\)`)

// windowOf 提取查询时间窗（ts 字符串字典序可比）。
func windowOf(q string) (string, string, bool) {
	g := reWin.FindAllStringSubmatch(q, -1)
	if len(g) < 2 {
		return "", "", false
	}
	return g[0][1], g[1][1], true
}

func inWin(row map[string]any, from, to string, ok bool) bool {
	if !ok {
		return true
	}
	ts, _ := row["ts"].(string)
	return ts >= from && ts <= to
}

func NewCH() *CH {
	c := &CH{Tables: map[string][]map[string]any{}}
	c.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		body, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		defer c.mu.Unlock()
		c.Queries = append(c.Queries, q)
		switch {
		case strings.HasPrefix(q, "CREATE"):
			w.Write([]byte(""))
		case q == "SELECT 1":
			w.Write([]byte("1\n"))
		case reInsert.MatchString(q):
			if c.FailInsert {
				http.Error(w, "mock insert fail", 500)
				return
			}
			t := reInsert.FindStringSubmatch(q)[1]
			for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
				if line == "" {
					continue
				}
				var row map[string]any
				if err := json.Unmarshal([]byte(line), &row); err != nil {
					http.Error(w, err.Error(), 400)
					return
				}
				c.Tables[t] = append(c.Tables[t], row)
			}
			w.Write([]byte(""))
		case reAlter.MatchString(q):
			g := reAlter.FindStringSubmatch(q)
			for _, row := range c.Tables[g[1]] {
				if fmt.Sprint(row["id"]) == g[2] {
					row["replayed"] = float64(1)
				}
			}
			w.Write([]byte(""))
		case reCount.MatchString(q):
			t := reCount.FindStringSubmatch(q)[1]
			from, to, ok := windowOf(q)
			n := 0
			for _, row := range c.Tables[t] {
				if inWin(row, from, to, ok) {
					n++
				}
			}
			fmt.Fprintf(w, "{\"c\":%d}\n", n)
		case strings.Contains(q, "GROUP BY format"):
			from, to, ok := windowOf(q)
			agg := map[string][3]float64{}
			for _, row := range c.Tables["events"] {
				if !inWin(row, from, to, ok) {
					continue
				}
				f, _ := row["format"].(string)
				a := agg[f]
				a[0]++
				if row["tuple5_hint"] == "五元组完整" {
					a[1]++
				}
				mh, _ := row["mask_hits"].(float64)
				a[2] += mh
				agg[f] = a
			}
			for f, a := range agg {
				fmt.Fprintf(w, "{\"format\":%q,\"c\":%d,\"ok\":%d,\"mh\":%d}\n", f, int(a[0]), int(a[1]), int(a[2]))
			}
		case strings.Contains(q, "GROUP BY source"):
			tbl := "events"
			if strings.Contains(q, ".dlq") {
				tbl = "dlq"
			}
			from, to, ok := windowOf(q)
			agg := map[string][3]float64{}
			for _, row := range c.Tables[tbl] {
				if !inWin(row, from, to, ok) {
					continue
				}
				s, _ := row["source"].(string)
				a := agg[s]
				a[0]++
				if row["action"] == "block" {
					a[1]++
				}
				if row["class"] == "device_error" {
					a[2]++
				}
				agg[s] = a
			}
			for s, a := range agg {
				if tbl == "dlq" {
					fmt.Fprintf(w, "{\"source\":%q,\"c\":%d}\n", s, int(a[0]))
				} else {
					fmt.Fprintf(w, "{\"source\":%q,\"t\":%d,\"b\":%d,\"e\":%d}\n", s, int(a[0]), int(a[1]), int(a[2]))
				}
			}
		case strings.Contains(q, "WHERE event_id="):
			id := q[strings.Index(q, "event_id=")+9:]
			id = strings.SplitN(id, " ", 2)[0]
			for _, row := range c.Tables["events"] {
				if fmt.Sprint(row["event_id"]) == id {
					b, _ := json.Marshal(row)
					w.Write(append(b, '\n'))
				}
			}
		case reSelect.MatchString(q):
			t := reSelect.FindStringSubmatch(q)[1]
			from, to, ok := windowOf(q)
			for _, row := range c.Tables[t] {
				if !inWin(row, from, to, ok) {
					continue
				}
				b, _ := json.Marshal(row)
				w.Write(append(b, '\n'))
			}
		default:
			http.Error(w, "mock: unsupported query: "+q, 400)
		}
	}))
	return c
}

func (c *CH) URL() string { return c.Server.URL }
func (c *CH) Close()      { c.Server.Close() }
func (c *CH) Rows(table string) []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]map[string]any{}, c.Tables[table]...)
}