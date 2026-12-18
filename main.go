// entroscope 把任意文件画成"熵条码"：一眼看出哪一段是文本、哪一段是
// 压缩或加密数据。纯标准库，无第三方依赖。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const usage = `entroscope —— 把文件画成"熵条码"

用法:
  entroscope [选项] <文件>...

选项:
  -w, --width N      条码宽度（字符），默认 72
  -c, --chunk N      每块字节数，默认 4096
  -t, --threshold F  高熵判定阈值（0..8），默认 7.2
  -n, --top N        最多列出几段高熵区间，默认 3（0 = 全部）
      --no-color     关闭颜色（重定向到文件时会自动关闭）
      --json         输出 JSON，便于脚本处理
  -h, --help         显示这段帮助

例子:
  entroscope disk.img
  entroscope --chunk 65536 --width 100 photo.jpg backup.zip
  entroscope --json app.bin | jq '.regions[]'

看懂输出:
  条码越靠右（红/黄）说明该段字节越"随机"，通常是压缩、加密或已经是
  图片/视频；越靠左（蓝/·）说明重复度高，通常是文本、代码或零填充。
  整文件都是红色但开头写着 ZIP，说明它本来就是个压缩包，不是藏了东西。
`

type jsonChunk struct {
	Offset  int64   `json:"offset"`
	Length  int     `json:"length"`
	Entropy float64 `json:"entropy"`
	Ratio   float64 `json:"ratio"`
}

type jsonRegion struct {
	Start     int64   `json:"start"`
	End       int64   `json:"end"`
	Chunks    int     `json:"chunks"`
	PeakRatio float64 `json:"peak_ratio"`
}

type jsonReport struct {
	File      string       `json:"file"`
	Bytes     int64        `json:"bytes"`
	Container string       `json:"container,omitempty"`
	ChunkSize int          `json:"chunk_size"`
	Threshold float64      `json:"threshold"`
	Mean      float64      `json:"mean_entropy"`
	HighRatio float64      `json:"high_entropy_ratio"`
	Undecided int64        `json:"undecided_bytes"`
	Chunks    []jsonChunk  `json:"chunks"`
	Regions   []jsonRegion `json:"regions"`
	Error     string       `json:"error,omitempty"`
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(argv []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("entroscope", flag.ContinueOnError)
	fs.SetOutput(stderr)
	width := fs.Int("w", 72, "条码宽度")
	fs.IntVar(width, "width", 72, "条码宽度")
	chunk := fs.Int("c", 4096, "每块字节数")
	fs.IntVar(chunk, "chunk", 4096, "每块字节数")
	threshold := fs.Float64("t", 7.2, "高熵阈值")
	fs.Float64Var(threshold, "threshold", 7.2, "高熵阈值")
	top := fs.Int("n", 3, "列出几段高熵区间")
	fs.IntVar(top, "top", 3, "列出几段高熵区间")
	noColor := fs.Bool("no-color", false, "关闭颜色")
	asJSON := fs.Bool("json", false, "输出 JSON")
	help := fs.Bool("h", false, "帮助")
	fs.BoolVar(help, "help", false, "帮助")

	if err := fs.Parse(argv); err != nil {
		return 2
	}
	if *help || fs.NArg() == 0 {
		fmt.Fprint(stdout, usage)
		if *help {
			return 0
		}
		return 2
	}
	if *chunk <= 0 {
		fmt.Fprintln(stderr, "entroscope: --chunk 必须大于 0")
		return 2
	}
	if *chunk > MaxChunkSize {
		fmt.Fprintf(stderr, "entroscope: --chunk 最大 %d（%d MiB），给 %d 只会白吃内存\n",
			MaxChunkSize, MaxChunkSize>>20, *chunk)
		return 2
	}
	if *threshold <= 0 || *threshold > 8 {
		fmt.Fprintln(stderr, "entroscope: --threshold 应在 (0, 8] 之间")
		return 2
	}
	if *width < 8 {
		fmt.Fprintln(stderr, "entroscope: --width 至少 8")
		return 2
	}
	if *width > MaxWidth {
		fmt.Fprintf(stderr, "entroscope: --width 最大 %d（条码每个字符都要拼进输出，再宽没有意义）\n", MaxWidth)
		return 2
	}

	opts := Options{Width: *width, Threshold: *threshold, TopN: *top, Color: !*noColor}
	color := !*noColor && isTerminal(os.Stdout)

	reports := make([]jsonReport, 0, fs.NArg())
	failed := false
	for _, path := range fs.Args() {
		rep, chunks, err := analyzeFile(path, *chunk, *threshold)
		if err != nil {
			failed = true
			if *asJSON {
				reports = append(reports, jsonReport{File: path, Error: err.Error()})
			} else {
				fmt.Fprintf(stderr, "%s: %v\n", path, err)
			}
			continue
		}
		if *asJSON {
			reports = append(reports, rep)
			continue
		}
		_ = chunks
		if fs.NArg() > 1 {
			fmt.Fprintf(stdout, "── %s ──\n", filepath.Base(path))
		}
		Render(stdout, path, rep.Container, rep.ChunksList(), opts, color)
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(reports); err != nil {
			fmt.Fprintf(stderr, "entroscope: 输出 JSON 失败：%v\n", err)
			return 1
		}
	}
	if failed {
		return 1
	}
	return 0
}

// ChunksList 把 JSON 结构还原成渲染用的 Chunk 列表。
func (r jsonReport) ChunksList() []Chunk {
	out := make([]Chunk, 0, len(r.Chunks))
	for _, c := range r.Chunks {
		out = append(out, Chunk{Offset: c.Offset, Length: c.Length, Entropy: c.Entropy, Ratio: c.Ratio})
	}
	return out
}

func analyzeFile(path string, chunkSize int, threshold float64) (jsonReport, []Chunk, error) {
	var rep jsonReport
	f, err := os.Open(path)
	if err != nil {
		return rep, nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return rep, nil, err
	}
	if info.IsDir() {
		return rep, nil, fmt.Errorf("是目录，不是文件")
	}

	// 小文件用固定块只能得到 1 个字符，看不出任何结构。这里把块调小到
	// 至少能画出 16 格，代价只是分辨率变高，不影响熵本身的定义。
	effChunk := chunkSize
	if info.Size() > 0 && info.Size() < int64(chunkSize)*16 {
		effChunk = int(info.Size() / 16)
		if effChunk < 1 {
			effChunk = 1
		}
	}

	head := make([]byte, sniffLen)
	n, _ := io.ReadFull(f, head)
	container := Detect(head[:n])
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return rep, nil, err
	}

	// 块数是内存的主要开销（每块一个 Chunk 结构体 + 块缓冲）：
	// 先按文件大小估上界，超了直接报错，别等到 OOM 才死（50 MB + --chunk 1 实测直接 fatal）。
	if est := (info.Size() + int64(effChunk) - 1) / int64(effChunk); est > MaxChunks {
		return rep, nil, fmt.Errorf("块数约 %d 超过上限 %d（文件 %d 字节，当前块长 %d）：把 --chunk 调到 %d 以上",
			est, MaxChunks, info.Size(), effChunk, SuggestChunk(info.Size()))
	}

	chunks, err := Analyze(f, effChunk)
	if err != nil {
		return rep, chunks, err
	}
	st := Summarize(chunks, threshold)

	rep = jsonReport{
		File:      path,
		Bytes:     st.Bytes,
		Container: container,
		ChunkSize: effChunk,
		Threshold: threshold,
		Mean:      st.MeanEntropy,
		HighRatio: st.HighRatio(),
		Undecided: st.UndecidedBytes,
	}
	for _, c := range chunks {
		rep.Chunks = append(rep.Chunks, jsonChunk{Offset: c.Offset, Length: c.Length, Entropy: c.Entropy, Ratio: c.Ratio})
	}
	for _, r := range HighEntropyRegions(chunks, threshold) {
		rep.Regions = append(rep.Regions, jsonRegion{Start: r.Start, End: r.End, Chunks: r.Chunks, PeakRatio: r.PeakRatio})
	}
	return rep, chunks, nil
}

// isTerminal 判断 stdout 是不是终端：重定向到文件时不该塞颜色码。
func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}
