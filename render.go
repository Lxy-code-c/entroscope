package main

import (
	"fmt"
	"io"
	"strings"
)

// Options 控制渲染效果。
type Options struct {
	Width     int     // 条码宽度（字符数）
	Color     bool    // 是否输出 ANSI 颜色
	Threshold float64 // 高熵判定阈值（0..8）
	TopN      int     // 最多列出几段高熵区间
}

// levelFor 把熵值映射到 0..7 档。档位只用于着色，判定用原始熵值。
func levelFor(e float64) int {
	switch {
	case e < 1:
		return 0
	case e < 2:
		return 1
	case e < 3:
		return 2
	case e < 4:
		return 3
	case e < 5:
		return 4
	case e < 6:
		return 5
	case e < 7:
		return 6
	default:
		return 7
	}
}

// levelForRatio 把归一化熵（0..1）映射到 0..7 档。
func levelForRatio(r float64) int {
	if r < 0 {
		r = 0
	}
	if r > 1 {
		r = 1
	}
	lv := int(r * 8)
	if lv > 7 {
		lv = 7
	}
	return lv
}

// shades 是无颜色时的字符梯度，level 0..7 对应由疏到密。
var shades = []rune{'·', '·', '░', '░', '▒', '▒', '▓', '█'}

// ansi 是 256 色下的梯度：蓝 → 青 → 绿 → 黄 → 红。
var ansi = []int{17, 25, 32, 39, 46, 118, 208, 196}

// Barcode 把每个块压成一个字符。宽度不足时按比例抽样，宽度富余时也不拉宽，
// 保证"一个字符 ≈ 固定字节数"这个直觉不被破坏。
func Barcode(chunks []Chunk, width int, color bool) string {
	if len(chunks) == 0 {
		return ""
	}
	if width <= 0 {
		width = 72
	}
	var b strings.Builder
	step := float64(len(chunks)) / float64(width)
	for i := 0; i < width; i++ {
		idx := int(float64(i) * step)
		if idx >= len(chunks) {
			idx = len(chunks) - 1
		}
		lv := levelForRatio(chunks[idx].Ratio)
		if color {
			fmt.Fprintf(&b, "\x1b[38;5;%dm█\x1b[0m", ansi[lv])
		} else {
			b.WriteRune(shades[lv])
		}
	}
	return b.String()
}

// humanBytes 把字节数写成 1.2 MB 这种形式。
func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	v := float64(n)
	for _, u := range units {
		v /= unit
		if v < unit {
			return fmt.Sprintf("%.1f %s", v, u)
		}
	}
	return fmt.Sprintf("%.1f PB", v/unit)
}

// Render 输出一个文件的完整报告：标题行、条码、图例、摘要、高熵区间。
func Render(w io.Writer, name string, container string, chunks []Chunk, opts Options, ansiColor bool) {
	st := Summarize(chunks, opts.Threshold)
	title := name
	if container != "" {
		title += "  [" + container + "]"
	}
	fmt.Fprintf(w, "%s  %s\n", title, humanBytes(st.Bytes))
	fmt.Fprintf(w, "%s\n", Barcode(chunks, opts.Width, ansiColor))

	// 图例是"怎么读这条码"的说明，不是结论。无颜色时原来只写「有序（文本/代码/零填充）」，
	// 重定向到文件或脚本里调用时，一条全随机数据的报告也会顶着一行"有序"，很容易被读成判定。
	legend := "  · 图例（由疏到密）：· 有序  ░ 偏有序  ▒ 较密  █ 压缩/加密"
	if ansiColor {
		legend = "  \x1b[38;5;17m█\x1b[0m 有序  \x1b[38;5;39m█\x1b[0m 混合  \x1b[38;5;46m█\x1b[0m 较密  \x1b[38;5;208m█\x1b[0m 压缩/加密"
	}
	fmt.Fprintf(w, "%s\n", legend)
	fmt.Fprintf(w, "  平均熵 %.2f bits/byte · 高熵占比 %.1f%% · %d 块\n",
		st.MeanEntropy, st.HighRatio()*100, st.Chunks)
	if st.UndecidedBytes > 0 {
		// 说清口径：这部分样本太小，高熵占比的分母里不含它们
		fmt.Fprintf(w, "  其中 %s 样本过小（每块 < %d B），未参与高熵判定\n",
			humanBytes(st.UndecidedBytes), MinJudgeBytes)
	}

	regions := HighEntropyRegions(chunks, opts.Threshold)
	if len(regions) == 0 {
		fmt.Fprintf(w, "  没有超过 %.1f bits 的连续区块\n\n", opts.Threshold)
		return
	}
	if opts.TopN > 0 && len(regions) > opts.TopN {
		regions = regions[:opts.TopN]
	}
	fmt.Fprintf(w, "  高熵区间（≥%.1f bits）：\n", opts.Threshold)
	for _, r := range regions {
		fmt.Fprintf(w, "    0x%08x – 0x%08x  %8s  %d 块  峰值 %.0f%%\n",
			r.Start, r.End, humanBytes(r.End-r.Start), r.Chunks, r.PeakRatio*100)
	}
	fmt.Fprintln(w)
}
