// datagen 生成用于压测的 NDJSON 文档。
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"math/rand"
	"os"
	"strings"
)

var vocab = buildVocab()

// buildVocab 用字表组合出约 1600 个词，使 df 分布接近真实语料
// （60 词的小词表会让每个词出现在 50% 以上文档，压测会失真）。
func buildVocab() []string {
	chars := []rune("国安民生经济发展城市乡村科技教育文化卫生体育金融贸易工业农业生产生活服务消费市场投资环境能源交通旅游信息网络数据智能创新改革政策法律社会治理家庭健康医药食品安全住房汽车电影音乐游戏教育资源就业创业养老儿童青年妇女农村农民工人教师医生工程师艺术设计传媒广告品牌管理营销财务税务会计审计银行保险证券基金股票投资理财财富资产配置")
	words := make([]string, 0, len(chars)*len(chars))
	for i := 0; i < len(chars); i++ {
		for j := 0; j < len(chars); j++ {
			if i == j {
				continue
			}
			words = append(words, string([]rune{chars[i], chars[j]}))
		}
	}
	return words
}

var surnames = []string{"王", "李", "张", "刘", "陈", "杨", "赵", "黄", "周", "吴"}
var givens = []string{"伟", "芳", "娜", "敏", "静", "丽", "强", "磊", "军", "洋", "勇", "艳", "杰", "娟", "涛", "明"}

type docLine struct {
	Key       string         `json:"key"`
	URL       string         `json:"url"`
	OrderInt  float64        `json:"order_int"`
	Timestamp int64          `json:"timestamp"`
	Fields    map[string]any `json:"fields"`
}

func main() {
	out := flag.String("out", "bench/docs.ndjson", "输出文件")
	docs := flag.Int("docs", 100000, "文档数")
	seed := flag.Int64("seed", 42, "随机种子")
	words := flag.Int("words", 40, "正文词数")
	tags := flag.Bool("tags", true, "是否生成多值 tags")
	zipf := flag.Float64("zipf", 0, "词频分布参数（>0 时按 Zipf 采样，更接近真实语料）")
	flag.Parse()

	if err := os.MkdirAll("bench", 0o755); err != nil {
		panic(err)
	}
	f, err := os.Create(*out)
	if err != nil {
		panic(err)
	}
	defer func() { _ = f.Close() }()
	w := bufio.NewWriterSize(f, 1<<20)
	defer func() { _ = w.Flush() }()

	rnd := rand.New(rand.NewSource(*seed))
	pickWord := func(r *rand.Rand) string {
		if *zipf <= 0 {
			return vocab[r.Intn(len(vocab))]
		}
		// 逆变换采样：P(k) ∝ 1/(k+1)^s，单词表按「高频词在前」使用。
		u := r.Float64()
		n := float64(len(vocab))
		// 简化实现：按 u^(1/(1-s)) 映射到序号，s 越大头部越集中。
		idx := int(float64(len(vocab)) * math.Pow(u, *zipf))
		if idx >= len(vocab) {
			idx = len(vocab) - 1
		}
		_ = n
		return vocab[idx]
	}
	for i := 0; i < *docs; i++ {
		fields := map[string]any{
			"title":   randomWords(rnd, 2+rnd.Intn(3), pickWord),
			"author":  surnames[rnd.Intn(len(surnames))] + givens[rnd.Intn(len(givens))],
			"content": randomWords(rnd, *words, pickWord),
		}
		if *tags && i%3 == 0 {
			tagsVal := []string{pickWord(rnd), pickWord(rnd)}
			if i%6 == 0 {
				tagsVal = append(tagsVal, pickWord(rnd))
			}
			fields["tags"] = tagsVal
		}
		line := docLine{
			Key:       fmt.Sprintf("doc-%06d", i),
			URL:       fmt.Sprintf("https://example.com/a/%d", i),
			OrderInt:  float64(rnd.Intn(100)) / 100,
			Timestamp: int64(1700000000 + rnd.Intn(30000000)),
			Fields:    fields,
		}
		buf, err := json.Marshal(line)
		if err != nil {
			panic(err)
		}
		if _, err := w.Write(buf); err != nil {
			panic(err)
		}
		if err := w.WriteByte('\n'); err != nil {
			panic(err)
		}
	}
	fmt.Printf("generated %d docs -> %s\n", *docs, *out)
}

func randomWord(rnd *rand.Rand) string { return vocab[rnd.Intn(len(vocab))] }

func randomWords(rnd *rand.Rand, n int, pick func(*rand.Rand) string) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = pick(rnd)
	}
	return strings.Join(parts, " ")
}
