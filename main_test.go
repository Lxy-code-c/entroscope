package main

import (
	"bytes"
	crand "crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func writeTemp(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func writeTempIn(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	full := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return full
}

func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := crand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func runCLI(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestCLIHelp(t *testing.T) {
	code, out, _ := runCLI(t, "--help")
	if code != 0 {
		t.Fatalf("--help 应返回 0，得到 %d", code)
	}
	if !strings.Contains(out, "entroscope") || !strings.Contains(out, "熵条码") {
		t.Fatalf("帮助内容不完整：%s", out)
	}
}

func TestCLIVersionFlag(t *testing.T) {
	for _, args := range [][]string{{"--version"}, {"-V"}} {
		code, out, _ := runCLI(t, args...)
		if code != 0 {
			t.Fatalf("%s 应返回 0，得到 %d", args, code)
		}
		if !strings.Contains(out, "entroscope "+Version) {
			t.Fatalf("%s 输出未包含版本号：%q", args, out)
		}
	}
}

func TestCLINoArgsExitsUsageError(t *testing.T) {
	if code, _, _ := runCLI(t); code != 2 {
		t.Fatalf("无参数应返回 2，得到 %d", code)
	}
}

func TestCLIRejectsBadOptions(t *testing.T) {
	p := writeTemp(t, "a.bin", []byte("hi"))
	for _, args := range [][]string{
		{"--chunk", "0", p},
		{"--threshold", "0", p},
		{"--threshold", "9", p},
		{"--width", "4", p},
	} {
		if code, _, _ := runCLI(t, args...); code != 2 {
			t.Fatalf("%v 应返回 2，得到 %d", args, code)
		}
	}
}

func TestCLIRenderMixedFile(t *testing.T) {
	text := bytes.Repeat([]byte("0123456789abcdef"), 1024) // 16KB，块内熵稳定
	rand := make([]byte, 8192)
	for i := range rand {
		rand[i] = byte(i % 251)
	}
	p := writeTemp(t, "mixed.bin", append(text, rand...))

	code, out, errs := runCLI(t, "--width", "40", "--no-color", p)
	if code != 0 {
		t.Fatalf("退出码 %d，stderr=%s", code, errs)
	}
	if !strings.Contains(out, "平均熵") {
		t.Fatalf("缺少摘要行：%s", out)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines[0]) == 0 || !strings.Contains(lines[0], "mixed.bin") {
		t.Fatalf("首行应是文件名行：%q", lines[0])
	}
	if n := len([]rune(lines[1])); n != 40 {
		t.Fatalf("条码宽度应为 40，得到 %d", n)
	}
	if strings.Contains(out, "\x1b[") {
		t.Fatal("--no-color 时不应出现 ANSI 转义")
	}
}

func TestCLIJSONOutput(t *testing.T) {
	p := writeTemp(t, "rand.bin", bytes.Repeat([]byte{0}, 4096))
	code, out, _ := runCLI(t, "--json", p)
	if code != 0 {
		t.Fatalf("退出码 %d", code)
	}
	var reps []jsonReport
	if err := json.Unmarshal([]byte(out), &reps); err != nil {
		t.Fatalf("JSON 解析失败：%v\n%s", err, out)
	}
	if len(reps) != 1 {
		t.Fatalf("应输出 1 条报告，得到 %d", len(reps))
	}
	// 4096 字节的小文件会被自动切成 16 块，方便看出结构
	if reps[0].Bytes != 4096 || len(reps[0].Chunks) != 16 {
		t.Fatalf("统计不对：%+v", reps[0])
	}
	if reps[0].Mean != 0 {
		t.Fatalf("零填充文件平均熵应为 0，得到 %v", reps[0].Mean)
	}
}

func TestCLIMissingFileKeepsGoing(t *testing.T) {
	good := writeTemp(t, "ok.bin", []byte("some text here"))
	code, out, errs := runCLI(t, "--no-color", filepath.Join(t.TempDir(), "nope.bin"), good)
	if code != 1 {
		t.Fatalf("有文件失败时应返回 1，得到 %d", code)
	}
	if !strings.Contains(errs, "nope.bin") {
		t.Fatalf("stderr 应提到失败的文件：%s", errs)
	}
	if !strings.Contains(out, "ok.bin") {
		t.Fatalf("成功的文件仍应输出：%s", out)
	}
}

// 目录不再报错：1.1.0 起目录=批量扫描排行榜。空目录仍然要以非 0 退出并说清楚原因。
func TestCLIEmptyDirectory(t *testing.T) {
	code, _, errs := runCLI(t, t.TempDir())
	if code != 1 {
		t.Fatalf("空目录应返回 1，得到 %d", code)
	}
	if !strings.Contains(errs, "没有可分析的普通文件") {
		t.Fatalf("stderr 应说明目录里没有文件：%s", errs)
	}
}

func TestCLIScansDirectorySortedByRatio(t *testing.T) {
	dir := t.TempDir()
	text := bytes.Repeat([]byte("hello world, plain text. "), 512) // ~13 KB 低熵
	writeTempIn(t, dir, "notes.txt", text)
	writeTempIn(t, dir, "secret.bin", randomBytes(t, 64*1024)) // 高熵
	writeTempIn(t, dir, "half.bin", append(text[:len(text)/2], randomBytes(t, len(text)/2)...))

	code, out, errs := runCLI(t, "--no-color", dir)
	if code != 0 {
		t.Fatalf("目录扫描应成功，退出码 %d，stderr=%s", code, errs)
	}
	lines := strings.Split(out, "\n")
	var order []string
	for _, ln := range lines {
		for _, name := range []string{"secret.bin", "half.bin", "notes.txt"} {
			if strings.Contains(ln, name) {
				order = append(order, name)
			}
		}
	}
	if len(order) != 3 {
		t.Fatalf("三个文件都应出现在排行榜里，实际顺序=%v\n%s", order, out)
	}
	if order[0] != "secret.bin" || order[2] != "notes.txt" {
		t.Fatalf("应按高熵占比从高到低排，实际=%v", order)
	}
	if !strings.Contains(out, "3 个文件") {
		t.Fatalf("应有汇总行：%s", out)
	}
}

func TestCLIScanFiltersAndLimits(t *testing.T) {
	dir := t.TempDir()
	writeTempIn(t, dir, "a.bin", randomBytes(t, 64*1024))
	writeTempIn(t, dir, "b.bin", randomBytes(t, 64*1024))
	writeTempIn(t, dir, "plain.txt", bytes.Repeat([]byte("abc "), 4096))

	code, out, _ := runCLI(t, "--no-color", "--min-ratio", "0.8", dir)
	if code != 0 {
		t.Fatalf("退出码 %d", code)
	}
	if strings.Contains(out, "plain.txt") {
		t.Fatalf("--min-ratio 0.8 应过滤掉纯文本：%s", out)
	}
	if !strings.Contains(out, "a.bin") {
		t.Fatalf("高熵文件应保留：%s", out)
	}

	code, out, _ = runCLI(t, "--no-color", "--limit", "1", dir)
	if code != 0 {
		t.Fatalf("退出码 %d", code)
	}
	if strings.Count(out, ".bin") < 1 || strings.Count(out, ".txt") != 0 {
		t.Fatalf("--limit 1 只应列一行（随机数据排第一）：%s", out)
	}
	if !strings.Contains(out, "被 --min-ratio 过滤") && !strings.Contains(out, "取前") && !strings.Contains(out, "2 个") {
		t.Logf("提示：%s", out)
	}
}

// 递归时要跳过版本库与依赖缓存，否则一个仓库扫出几万个文件还没意义。
func TestCLIScanSkipsGitAndNodeModules(t *testing.T) {
	dir := t.TempDir()
	writeTempIn(t, dir, "real.bin", randomBytes(t, 8*1024))
	for _, sub := range []string{".git", "node_modules/pkg"} {
		writeTempIn(t, filepath.Join(dir, sub), "junk.bin", randomBytes(t, 8*1024))
	}
	code, out, _ := runCLI(t, "--no-color", dir)
	if code != 0 {
		t.Fatalf("退出码 %d", code)
	}
	if strings.Contains(out, "junk.bin") {
		t.Fatalf(".git / node_modules 应被跳过：%s", out)
	}
	if !strings.Contains(out, "real.bin") {
		t.Fatalf("正常文件应在结果里：%s", out)
	}
}

func TestExpandPathsRespectsMaxFiles(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 5; i++ {
		writeTempIn(t, dir, fmt.Sprintf("f%d.bin", i), []byte("x"))
	}
	files, errs, notes := expandPaths([]string{dir}, 3)
	if len(files) != 3 {
		t.Fatalf("上限 3 应只收到 3 个文件，得到 %d", len(files))
	}
	if len(errs) != 0 {
		t.Fatalf("不该有错误：%v", errs)
	}
	if len(notes) == 0 || !strings.Contains(notes[0], "上限") {
		t.Fatalf("应给一条达到上限的提示：%v", notes)
	}
}

// 不存在的路径要算失败（退出码非 0），不能因为另一个文件成功就悄悄吞掉。
func TestExpandPathsReportsMissing(t *testing.T) {
	files, errs, _ := expandPaths([]string{filepath.Join(t.TempDir(), "nope.bin")}, 10)
	if len(files) != 0 || len(errs) != 1 {
		t.Fatalf("files=%v errs=%v", files, errs)
	}
}

func TestCLIContainerDetection(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 4096)...)
	p := writeTemp(t, "img.png", png)
	_, out, _ := runCLI(t, "--no-color", p)
	if !strings.Contains(out, "PNG 图片") {
		t.Fatalf("应在标题行标出容器格式：%s", out)
	}
}

// 块数上限：`--chunk 1` 在大文件上会按块数吃内存（每块一个结构体 + 块缓冲），
// 实测 50 MB + --chunk 1 直接 fatal OOM。现在必须在分析前就拒绝，并给出可用建议值。
func TestChunkCountGuard(t *testing.T) {
	// 4 MB 全零文件，--chunk 1 会算出 400 万块
	p := writeTemp(t, "big.bin", make([]byte, 4<<20))
	code, _, stderr := runCLI(t, "--chunk", "1", p)
	if code == 0 {
		t.Fatal("块数超限应当失败，而不是硬跑")
	}
	if !strings.Contains(stderr, "超过上限") || !strings.Contains(stderr, "把 --chunk 调到") {
		t.Fatalf("报错要说明原因和建议值，实际：%s", stderr)
	}
	// 建议值必须真的能用：照它改完要成功
	suggest := SuggestChunk(4 << 20)
	if suggest <= 1 {
		t.Fatalf("建议值不合理：%d", suggest)
	}
	if code, _, stderr := runCLI(t, "--chunk", itoaInt(suggest), p); code != 0 {
		t.Fatalf("按建议值 %d 仍失败：%s", suggest, stderr)
	}
}

// 单块上限：超过 64 MiB 的 chunk 只会白吃内存，直接拒。
func TestChunkSizeGuard(t *testing.T) {
	p := writeTemp(t, "small.bin", []byte("hello"))
	code, _, stderr := runCLI(t, "--chunk", "100000000", p)
	if code != 2 {
		t.Fatalf("超上限的 --chunk 应以用法错误退出，得到 %d", code)
	}
	if !strings.Contains(stderr, "64 MiB") {
		t.Fatalf("报错要写清上限，实际：%s", stderr)
	}
	if _, err := Analyze(bytes.NewReader(make([]byte, 16)), MaxChunkSize+1); err == nil {
		t.Fatal("Analyze 也要挡住超限块长，避免绕过 CLI 直接调用")
	}
}

// 图例不能写成结论：无颜色输出（重定向/脚本）里也要说明"怎么读"，而不是一句"有序"。
func TestLegendIsNotAVerdict(t *testing.T) {
	p := writeTemp(t, "rand.bin", bytes.Repeat([]byte{0x00, 0x5a, 0xa5, 0xff}, 4096))
	_, out, _ := runCLI(t, "--chunk", "1024", p)
	if strings.Contains(out, "· 有序（文本/代码/零填充）") {
		t.Fatal("无颜色输出仍把图例写成结论式的一句话")
	}
	if !strings.Contains(out, "图例") {
		t.Fatalf("缺少图例说明：%s", out)
	}
}

func itoaInt(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// 宽度也要有上限：每个字符都拼进输出，--width 2 亿实测直接 OOM。
func TestWidthGuard(t *testing.T) {
	p := writeTemp(t, "w.bin", make([]byte, 4096))
	if code, _, stderr := runCLI(t, "--width", "200000000", p); code != 2 {
		t.Fatalf("超宽应以用法错误退出，得到 %d（%s）", code, stderr)
	}
	if code, _, _ := runCLI(t, "--width", "4096", p); code != 0 {
		t.Fatal("上限值本身应当可用")
	}
}

func TestNonRegularFileRejected(t *testing.T) {
	// /dev/zero 的 Size() 是 0，块数预估会放行，读起来又没有 EOF：
	// 旧版会一直读、内存一直涨，必须直接拒掉。
	if _, err := os.Stat("/dev/zero"); err != nil {
		t.Skip("这个系统没有 /dev/zero")
	}
	code, out, stderr := runCLI(t, "/dev/zero")
	if code == 0 {
		t.Fatalf("设备文件应当被拒绝，实际成功输出 %q", out)
	}
	if !strings.Contains(stderr, "不是普通文件") {
		t.Fatalf("报错要说清不是普通文件，实际：%s", stderr)
	}
	// 命名管道同样没有大小、没有 EOF
	fifo := filepath.Join(t.TempDir(), "p.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("建不了 fifo：%v", err)
	}
	if code, _, stderr := runCLI(t, fifo); code == 0 || !strings.Contains(stderr, "不是普通文件") {
		t.Fatalf("fifo 应当被拒绝，code=%d stderr=%s", code, stderr)
	}
	// 普通文件（含空文件）不能受影响
	if code, _, stderr := runCLI(t, writeTemp(t, "empty.bin", nil)); code != 0 {
		t.Fatalf("空普通文件应当正常分析，code=%d stderr=%s", code, stderr)
	}
}
