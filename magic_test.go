package main

import "testing"

func TestDetectKnownFormats(t *testing.T) {
	cases := []struct {
		head []byte
		want string
	}{
		{[]byte("\x89PNG\r\n\x1a\n...."), "PNG 图片"},
		{[]byte("PK\x03\x04rest"), "ZIP 容器（zip/docx/apk/jar）"},
		{[]byte("\x7fELF...."), "ELF 可执行文件"},
		{[]byte("MZ\x90\x00"), "PE / EXE 可执行文件"},
		{[]byte("%PDF-1.7"), "PDF 文档"},
		{[]byte("\x1f\x8b\x08\x00"), "GZIP 压缩包"},
		{[]byte("SQLite format 3\x00"), "SQLite 数据库"},
	}
	for _, c := range cases {
		if got := Detect(c.head); got != c.want {
			t.Fatalf("Detect(%q) = %q，应为 %q", c.head, got, c.want)
		}
	}
}

func TestDetectTarAtOffset257(t *testing.T) {
	head := make([]byte, 300)
	copy(head[257:], []byte("ustar\x0000"))
	if got := Detect(head); got != "tar 归档" {
		t.Fatalf("tar 签名在 257 偏移处应被识别，得到 %q", got)
	}
}

func TestDetectUnknownAndShort(t *testing.T) {
	if got := Detect([]byte("hello world")); got != "" {
		t.Fatalf("未知格式应返回空串，得到 %q", got)
	}
	if got := Detect(nil); got != "" {
		t.Fatalf("空输入应返回空串，得到 %q", got)
	}
	if got := Detect([]byte("MZ")); got != "PE / EXE 可执行文件" {
		t.Fatalf("恰好 2 字节的 MZ 也应识别，得到 %q", got)
	}
	// tar 签名地址超出实际长度时不能越界 panic
	if got := Detect(make([]byte, 100)); got != "" {
		t.Fatalf("短输入不应匹配 tar，得到 %q", got)
	}
}
