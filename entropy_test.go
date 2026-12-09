package main

import (
	"bytes"
	"math"
	"strings"
	"testing"
)

func TestShannonZeroAndUniform(t *testing.T) {
	if h := Shannon(bytes.Repeat([]byte{7}, 4096)); h != 0 {
		t.Fatalf("全相同字节应为 0，得到 %v", h)
	}
	all := make([]byte, 256)
	for i := range all {
		all[i] = byte(i)
	}
	if h := Shannon(all); math.Abs(h-8) > 1e-9 {
		t.Fatalf("256 个均匀分布字节应为 8，得到 %v", h)
	}
	if h := Shannon([]byte{1, 2}); math.Abs(h-1) > 1e-9 {
		t.Fatalf("两种等概率字节应为 1，得到 %v", h)
	}
	if h := Shannon(nil); h != 0 {
		t.Fatalf("空输入应为 0，得到 %v", h)
	}
}

func TestMaxEntropy(t *testing.T) {
	cases := []struct {
		n    int
		want float64
	}{
		{0, 0}, {1, 0}, {2, 1}, {4, 2}, {256, 8}, {4096, 8}, {65536, 8},
	}
	for _, c := range cases {
		if got := maxEntropy(c.n); math.Abs(got-c.want) > 1e-9 {
			t.Fatalf("maxEntropy(%d) = %v，应为 %v", c.n, got, c.want)
		}
	}
}

func TestAnalyzeChunkBoundaries(t *testing.T) {
	src := bytes.Repeat([]byte("abcd"), 3) // 12 字节，块 5 → 5,5,2
	chunks, err := Analyze(bytes.NewReader(src), 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 3 {
		t.Fatalf("应切成 3 块，得到 %d", len(chunks))
	}
	wantLen := []int{5, 5, 2}
	var wantOff int64
	for i, c := range chunks {
		if c.Length != wantLen[i] {
			t.Fatalf("第 %d 块长度 %d，应为 %d", i, c.Length, wantLen[i])
		}
		if c.Offset != wantOff {
			t.Fatalf("第 %d 块偏移 %d，应为 %d", i, c.Offset, wantOff)
		}
		wantOff += int64(c.Length)
	}
}

func TestAnalyzeDefaultChunkSize(t *testing.T) {
	chunks, err := Analyze(bytes.NewReader(make([]byte, 10)), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 1 || chunks[0].Length != 10 {
		t.Fatalf("块大小非法时应回落 4096，得到 %+v", chunks)
	}
}

func TestRatioNormalizesSmallChunks(t *testing.T) {
	all := make([]byte, 42)
	for i := range all {
		all[i] = byte(i)
	}
	chunks, err := Analyze(bytes.NewReader(all), 42)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 1 {
		t.Fatalf("应只有 1 块，得到 %d", len(chunks))
	}
	// 42 个互不相同的字节：原始熵约 5.39，归一化后应接近 1
	if math.Abs(chunks[0].Ratio-1) > 1e-9 {
		t.Fatalf("归一化熵应接近 1，得到 %v", chunks[0].Ratio)
	}
}

func TestHighEntropyRegionsMergeAndSplit(t *testing.T) {
	chunks := []Chunk{
		{Offset: 0, Length: 10, Ratio: 0.1},
		{Offset: 10, Length: 10, Ratio: 0.95},
		{Offset: 20, Length: 10, Ratio: 0.99},
		{Offset: 30, Length: 10, Ratio: 0.2},
		{Offset: 40, Length: 10, Ratio: 0.9},
	}
	rs := HighEntropyRegions(chunks, 7.2)
	if len(rs) != 2 {
		t.Fatalf("应得到 2 段，得到 %d: %+v", len(rs), rs)
	}
	if rs[0].Start != 10 || rs[0].End != 30 || rs[0].Chunks != 2 {
		t.Fatalf("第一段应为 [10,30) 两块，得到 %+v", rs[0])
	}
	if rs[1].Start != 40 || rs[1].End != 50 {
		t.Fatalf("第二段应为 [40,50)，得到 %+v", rs[1])
	}
	if math.Abs(rs[0].PeakRatio-0.99) > 1e-9 {
		t.Fatalf("峰值应为 0.99，得到 %v", rs[0].PeakRatio)
	}
}

func TestSummarize(t *testing.T) {
	st := Summarize(nil, 7.2)
	if st.Bytes != 0 || st.Chunks != 0 || st.HighRatio() != 0 {
		t.Fatalf("空摘要应全为 0，得到 %+v", st)
	}
	chunks := []Chunk{
		{Length: 100, Entropy: 0, Ratio: 0},
		{Length: 100, Entropy: 8, Ratio: 1},
	}
	st = Summarize(chunks, 7.2)
	if st.Bytes != 200 || st.Chunks != 2 || st.HighBytes != 100 {
		t.Fatalf("摘要统计错误：%+v", st)
	}
	if math.Abs(st.MeanEntropy-4) > 1e-9 {
		t.Fatalf("平均熵应为 4，得到 %v", st.MeanEntropy)
	}
	if math.Abs(st.HighRatio()-0.5) > 1e-9 {
		t.Fatalf("高熵占比应为 0.5，得到 %v", st.HighRatio())
	}
}

func TestLevelForRatio(t *testing.T) {
	cases := map[float64]int{-1: 0, 0: 0, 0.12: 0, 0.2: 1, 0.99: 7, 1: 7, 2: 7}
	for in, want := range cases {
		if got := levelForRatio(in); got != want {
			t.Fatalf("levelForRatio(%v) = %d，应为 %d", in, got, want)
		}
	}
}

func TestBarcodeWidthAndCharset(t *testing.T) {
	chunks := make([]Chunk, 500)
	for i := range chunks {
		chunks[i] = Chunk{Offset: int64(i * 10), Length: 10, Ratio: float64(i) / 500}
	}
	got := Barcode(chunks, 40, false)
	if n := len([]rune(got)); n != 40 {
		t.Fatalf("宽度应为 40 个字符，得到 %d", n)
	}
	for _, r := range got {
		if !strings.ContainsRune(string(shades), r) {
			t.Fatalf("出现了不该有的字符 %q", r)
		}
	}
	if len([]rune(Barcode(nil, 40, false))) != 0 {
		t.Fatal("空输入应输出空串")
	}
}

func TestHumanBytes(t *testing.T) {
	cases := map[int64]string{0: "0 B", 512: "512 B", 1024: "1.0 KB", 1536: "1.5 KB", 1048576: "1.0 MB"}
	for in, want := range cases {
		if got := humanBytes(in); got != want {
			t.Fatalf("humanBytes(%d) = %q，应为 %q", in, got, want)
		}
	}
}
