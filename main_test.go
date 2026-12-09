package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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

func TestCLIRejectsDirectory(t *testing.T) {
	code, _, errs := runCLI(t, t.TempDir())
	if code != 1 {
		t.Fatalf("目录应返回 1，得到 %d", code)
	}
	if !strings.Contains(errs, "目录") {
		t.Fatalf("stderr 应说明是目录：%s", errs)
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
