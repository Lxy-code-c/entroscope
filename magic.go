package main

import "bytes"

// sniffLen 读取文件头多少字节来判断容器格式。
const sniffLen = 512

type signature struct {
	name  string
	magic []byte
	// offset>0 时表示签名出现在固定偏移处（例如 tar 的 "ustar" 在 257）
	offset int
}

// 这些签名按"越具体越靠前"排列，避免短签名抢先匹配。
var signatures = []signature{
	{"PNG 图片", []byte("\x89PNG\r\n\x1a\n"), 0},
	{"JPEG 图片", []byte("\xff\xd8\xff"), 0},
	{"GZIP 压缩包", []byte("\x1f\x8b\x08"), 0},
	{"ZIP 容器（zip/docx/apk/jar）", []byte("PK\x03\x04"), 0},
	{"空 ZIP 容器", []byte("PK\x05\x06"), 0},
	{"7z 压缩包", []byte("7z\xbc\xaf\x27\x1c"), 0},
	{"RAR 压缩包", []byte("Rar!\x1a\x07"), 0},
	{"XZ 压缩包", []byte("\xfd7zXZ\x00"), 0},
	{"Zstandard", []byte("\x28\xb5\x2f\xfd"), 0},
	{"SQLite 数据库", []byte("SQLite format 3\x00"), 0},
	{"PDF 文档", []byte("%PDF-"), 0},
	{"Mach-O 可执行文件", []byte("\xcf\xfa\xed\xfe"), 0},
	{"Mach-O 可执行文件（32 位）", []byte("\xce\xfa\xed\xfe"), 0},
	{"ELF 可执行文件", []byte("\x7fELF"), 0},
	{"PE / EXE 可执行文件", []byte("MZ"), 0},
	{"bzip2 压缩包", []byte("BZh"), 0},
	{"LZ4 帧", []byte("\x04\x22\x4d\x18"), 0},
	{"tar 归档", []byte("ustar"), 257},
}

// Detect 返回文件头对应的容器格式描述；认不出返回空字符串。
func Detect(head []byte) string {
	for _, s := range signatures {
		end := s.offset + len(s.magic)
		if len(head) < end {
			continue
		}
		if bytes.Equal(head[s.offset:end], s.magic) {
			return s.name
		}
	}
	return ""
}
