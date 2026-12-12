// bench 是 searchd 的写入/查询压测客户端。
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type envelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

func main() {
	mode := flag.String("mode", "write", "write|search")
	base := flag.String("base", "http://127.0.0.1:18888", "服务地址")
	index := flag.String("index", "news", "索引名")
	file := flag.String("file", "bench/docs.ndjson", "写入文件")
	batch := flag.Int("batch", 1000, "批量大小")
	queries := flag.String("queries", "中国,北京,新闻,福彩,中国 北京", "查询词（逗号分隔）")
	n := flag.Int("n", 2000, "查询总次数")
	concurrency := flag.Int("c", 8, "查询并发")
	seed := flag.Int64("seed", 7, "查询随机种子")
	flag.Parse()

	switch *mode {
	case "write":
		if err := runWrite(*base, *index, *file, *batch); err != nil {
			fmt.Fprintln(os.Stderr, "write 失败:", err)
			os.Exit(1)
		}
	case "search":
		if err := runSearch(*base, *index, strings.Split(*queries, ","), *n, *concurrency, *seed); err != nil {
			fmt.Fprintln(os.Stderr, "search 失败:", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintln(os.Stderr, "未知 mode:", *mode)
		os.Exit(1)
	}
}

func client() *http.Client {
	return &http.Client{
		Timeout: 60 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        64,
			MaxIdleConnsPerHost: 64,
		},
	}
}

func runWrite(base, index, file string, batch int) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	c := client()
	endpoint := fmt.Sprintf("%s/v1/indices/%s/docs/bulk", base, index)

	var lines []string
	var received, indexed, updated, failed int
	var batchDur []time.Duration
	start := time.Now()
	flush := func() error {
		if len(lines) == 0 {
			return nil
		}
		body := strings.Join(lines, "\n") + "\n"
		lines = lines[:0]
		t0 := time.Now()
		resp, err := c.Post(endpoint, "application/x-ndjson", bytes.NewReader([]byte(body)))
		if err != nil {
			return err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != 200 {
			return fmt.Errorf("bulk 状态码 %d", resp.StatusCode)
		}
		var env envelope
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			return err
		}
		if env.Code != 0 {
			return fmt.Errorf("bulk code=%d msg=%s", env.Code, env.Msg)
		}
		var data struct {
			Received int `json:"received"`
			Indexed  int `json:"indexed"`
			Updated  int `json:"updated"`
			Failed   int `json:"failed"`
		}
		if err := json.Unmarshal(env.Data, &data); err != nil {
			return err
		}
		received += data.Received
		indexed += data.Indexed
		updated += data.Updated
		failed += data.Failed
		batchDur = append(batchDur, time.Since(t0))
		return nil
	}

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		lines = append(lines, line)
		if len(lines) >= batch {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if err := flush(); err != nil {
		return err
	}

	total := time.Since(start)
	fmt.Printf("write: docs=%d received=%d indexed=%d updated=%d failed=%d\n",
		received, received, indexed, updated, failed)
	fmt.Printf("write: elapsed=%.3fs throughput=%.1f docs/s\n", total.Seconds(), float64(received)/total.Seconds())
	printPercentiles("write batch", batchDur)
	return nil
}

func runSearch(base, index string, queries []string, n, concurrency int, seed int64) error {
	if len(queries) == 0 {
		return fmt.Errorf("queries 为空")
	}
	c := client()
	var lat []time.Duration
	var mu sync.Mutex
	var wg sync.WaitGroup
	var counter int64
	var errCount int64
	var rndMu sync.Mutex
	rnd := rand.New(rand.NewSource(seed))

	start := time.Now()
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				idx := atomic.AddInt64(&counter, 1)
				if int(idx) > n {
					return
				}
				rndMu.Lock()
				q := queries[rnd.Intn(len(queries))]
				rndMu.Unlock()
				u := fmt.Sprintf("%s/v1/indices/%s/search?q=%s&size=10", base, index, url.QueryEscape(q))
				t0 := time.Now()
				resp, err := c.Get(u)
				if err != nil {
					atomic.AddInt64(&errCount, 1)
					continue
				}
				var env envelope
				raw, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				_ = json.Unmarshal(raw, &env)
				if resp.StatusCode != 200 || env.Code != 0 {
					atomic.AddInt64(&errCount, 1)
					continue
				}
				d := time.Since(t0)
				mu.Lock()
				lat = append(lat, d)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	total := time.Since(start)
	if len(lat) == 0 {
		return fmt.Errorf("没有成功查询")
	}
	fmt.Printf("search: n=%d success=%d errors=%d concurrency=%d elapsed=%.3fs rps=%.1f\n",
		n, len(lat), atomic.LoadInt64(&errCount), concurrency, total.Seconds(), float64(len(lat))/total.Seconds())
	printPercentiles("search", lat)
	return nil
}

func printPercentiles(name string, lat []time.Duration) {
	if len(lat) == 0 {
		return
	}
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	p := func(q float64) float64 {
		idx := int(float64(len(lat)-1) * q)
		return float64(lat[idx].Microseconds()) / 1000
	}
	fmt.Printf("%s: p50=%.2fms p95=%.2fms p99=%.2fms max=%.2fms\n",
		name, p(0.50), p(0.95), p(0.99), float64(lat[len(lat)-1].Microseconds())/1000)
}
