// 批量扫描：给一个目录（或一堆路径），把里面的文件按「高熵占比」排出来，
// 一眼看到"哪个文件最不像正常文件"。单文件仍然走条码模式。
package main

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// MaxScanFiles 是一次批量扫描最多处理的文件数：目录里塞了十几万个文件时
// 既慢又没意义（熵条码本身也要逐个读完），这里给个硬上限并明确告知。
const MaxScanFiles = 20000

// skipDirs 是递归时直接跳过的目录：全是源码管理/依赖缓存，扫了只会噪声。
var skipDirs = map[string]bool{
	".git": true, ".svn": true, ".hg": true, "node_modules": true,
	"__pycache__": true, ".venv": true, "venv": true, ".idea": true,
}

// expandPaths 把命令行参数展开成待分析的文件列表：
// 普通文件原样保留，目录则递归展开（跳过版本库与依赖缓存、跳过符号链接与特殊文件）。
func expandPaths(args []string, maxFiles int) (files []string, errs []error, notes []string) {
	for _, arg := range args {
		info, err := os.Stat(arg)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", arg, err))
			continue
		}
		if !info.IsDir() {
			files = append(files, arg)
			continue
		}
		root := arg
		walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", path, err))
				return nil
			}
			if d.IsDir() {
				if path != root && skipDirs[d.Name()] {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			if len(files) >= maxFiles {
				return errTooManyFiles
			}
			files = append(files, path)
			return nil
		})
		if walkErr != nil && walkErr != errTooManyFiles {
			errs = append(errs, fmt.Errorf("%s: %w", root, walkErr))
		}
		if len(files) >= maxFiles {
			notes = append(notes, fmt.Sprintf("文件数达到上限 %d，后面的没有扫描（用 --max-files 调大，或缩小目录范围）", maxFiles))
			break
		}
	}
	return files, errs, notes
}

type walkLimitError struct{}

func (walkLimitError) Error() string { return "too many files" }

var errTooManyFiles = walkLimitError{}

// scanRow 是排行榜里的一行。
type scanRow struct {
	Path      string
	Bytes     int64
	Container string
	HighRatio float64
	Mean      float64
	Err       string
}

// sortRows 按「高熵占比」从高到低排，占比相同再看体积（越大越值得看一眼）。
func sortRows(rows []scanRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].HighRatio != rows[j].HighRatio {
			return rows[i].HighRatio > rows[j].HighRatio
		}
		return rows[i].Bytes > rows[j].Bytes
	})
}

// renderTable 输出排行榜：占比、体积、容器格式、路径，最后给一行汇总。
// 这里自己按「字符数」补空格，不用 %-9s——中文告示宽度是 2，fmt 按字节算会歪。
func renderTable(w io.Writer, rows []scanRow, filtered, trimmed int, color bool) {
	if len(rows) == 0 {
		fmt.Fprintln(w, "没有可显示的文件（都被 --min-ratio 过滤掉了，或目录是空的）")
		return
	}
	headers := []string{"高熵占比", "体积", "格式", "文件"}
	cells := make([][]string, 0, len(rows))
	for _, r := range rows {
		container := shortContainer(r.Container)
		line := []string{fmt.Sprintf("%.1f%%", r.HighRatio*100), humanBytes(r.Bytes), container, r.Path}
		if r.Err != "" {
			line[3] += "  （" + r.Err + "）"
		}
		cells = append(cells, line)
	}
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = dispWidth(h)
	}
	for _, row := range cells {
		for i, c := range row {
			if n := dispWidth(c); i < 3 && n > widths[i] {
				widths[i] = n
			}
		}
	}
	var b strings.Builder
	for i, h := range headers {
		if i == len(headers)-1 {
			b.WriteString(h)
		} else {
			b.WriteString(pad(h, widths[i]) + "  ")
		}
	}
	fmt.Fprintln(w, b.String())
	for j, row := range cells {
		pct := pad(row[0], widths[0])
		if color {
			pct = colorByRatio(rows[j].HighRatio, pct)
		}
		fmt.Fprintf(w, "%s  %s  %s  %s\n", pct, pad(row[1], widths[1]), pad(row[2], widths[2]), row[3])
	}
	fmt.Fprintf(w, "\n%d 个文件，按高熵占比从高到低", len(rows))
	if filtered > 0 {
		fmt.Fprintf(w, "；%d 个被 --min-ratio 过滤", filtered)
	}
	if trimmed > 0 {
		fmt.Fprintf(w, "；另有 %d 个没显示（被 --limit 截断）", trimmed)
	}
	fmt.Fprintln(w)
	if len(rows) > 0 && rows[0].HighRatio >= 0.9 {
		fmt.Fprintln(w, "最高的那个基本整份都是随机数据：要么它本来就是压缩包/加密卷，要么里面塞了已经压过的东西。")
	}
}

// shortContainer 把「ZIP 容器（zip/docx/apk/jar）」这类长标签压成「ZIP 容器」，
// 括号里那串是给条码模式看的，排行榜里只会把表格撑歪。
func shortContainer(c string) string {
	if c == "" {
		return "—"
	}
	if i := strings.Index(c, "（"); i > 0 {
		return c[:i]
	}
	return c
}

// dispWidth 按终端显示宽度算：中日韩文字与全角符号占 2 列，其余 1 列。
// 用 len([]rune) 会少算一半，表格必然歪。
func dispWidth(s string) int {
	w := 0
	for _, r := range s {
		switch {
		case r >= 0x1100 && r <= 0x115F, // 韩文字母
			r >= 0x2E80 && r <= 0xA4CF, // 中日韩部首、汉字、假名、全角符号
			r >= 0xAC00 && r <= 0xD7A3, // 韩文音节
			r >= 0xF900 && r <= 0xFAFF, // 兼容汉字
			r >= 0xFE30 && r <= 0xFE6F, // 兼容形式
			r >= 0xFF00 && r <= 0xFF60, // 全角 ASCII
			r >= 0xFFE0 && r <= 0xFFE6:
			w += 2
		default:
			w++
		}
	}
	return w
}

// pad 用空格把字符串补到 n 个显示列。
func pad(s string, n int) string {
	if d := n - dispWidth(s); d > 0 {
		return s + strings.Repeat(" ", d)
	}
	return s
}

// colorByRatio 给百分比上色：和条码同一套颜色语言，红=随机。
func colorByRatio(r float64, s string) string {
	switch {
	case r >= 0.8:
		return "\x1b[31m" + s + "\x1b[0m"
	case r >= 0.5:
		return "\x1b[33m" + s + "\x1b[0m"
	case r >= 0.2:
		return "\x1b[36m" + s + "\x1b[0m"
	default:
		return "\x1b[34m" + s + "\x1b[0m"
	}
}

// trimPath 把当前工作目录前缀去掉，排行榜里只留相对路径，短一点好读。
func trimPath(p string) string {
	wd, err := os.Getwd()
	if err != nil {
		return p
	}
	if rel, err := filepath.Rel(wd, p); err == nil && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return p
}
