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
	// 块长必须 ≥ MinJudgeBytes（64），否则会被当成"样本过小"跳过——
	// 10 字节的块理论上限只有 log2(10)=3.32 bits，Ratio 天然被抬高，不能作判据
	chunks := []Chunk{
		{Offset: 0, Length: 100, Ratio: 0.1},
		{Offset: 100, Length: 100, Ratio: 0.95},
		{Offset: 200, Length: 100, Ratio: 0.99},
		{Offset: 300, Length: 100, Ratio: 0.2},
		{Offset: 400, Length: 100, Ratio: 0.9},
	}
	rs := HighEntropyRegions(chunks, 7.2)
	if len(rs) != 2 {
		t.Fatalf("应得到 2 段，得到 %d: %+v", len(rs), rs)
	}
	if rs[0].Start != 100 || rs[0].End != 300 || rs[0].Chunks != 2 {
		t.Fatalf("第一段应为 [100,300) 两块，得到 %+v", rs[0])
	}
	if rs[1].Start != 400 || rs[1].End != 500 {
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

// 55 字节的文本文件曾算出 81.8% 的"高熵"：块被切成 3 字节，理论上限只有 1.58 bits，
// 三个不重复的字符就顶满了。这一条钉住"小样本不参与判定"。
func TestSmallChunksAreNotJudged(t *testing.T) {
	chunks := []Chunk{
		{Offset: 0, Length: 3, Ratio: 1.0},
		{Offset: 3, Length: 3, Ratio: 1.0},
		{Offset: 6, Length: 49, Ratio: 1.0},
		{Offset: 55, Length: 1000, Ratio: 0.2},
	}
	st := Summarize(chunks, 7.2)
	if st.Bytes != 1055 || st.Chunks != 4 {
		t.Fatalf("总量统计错误：%+v", st)
	}
	if st.HighBytes != 0 {
		t.Fatalf("小样本不应计入高熵字节，得到 %d", st.HighBytes)
	}
	if st.UndecidedBytes != 55 {
		t.Fatalf("未判定字节应为 55，得到 %d", st.UndecidedBytes)
	}
	if st.HighRatio() != 0 {
		t.Fatalf("分母只算已判定字节，占比应为 0，得到 %v", st.HighRatio())
	}
	if rs := HighEntropyRegions(chunks, 7.2); len(rs) != 0 {
		t.Fatalf("小样本不应形成高熵区间，得到 %+v", rs)
	}
}

// 全部样本都过小时，分母为 0，不能出现除零以外的行为（返回 0 而不是 NaN）
func TestAllUndecided(t *testing.T) {
	st := Summarize([]Chunk{{Length: 4, Ratio: 1}, {Length: 4, Ratio: 1}}, 7.2)
	if st.HighRatio() != 0 {
		t.Fatalf("全小样本时应为 0，得到 %v", st.HighRatio())
	}
	if st.UndecidedBytes != 8 {
		t.Fatalf("未判定字节应为 8，得到 %d", st.UndecidedBytes)
	}
}

// 读不到头的输入（设备/管道/伪文件）没有 EOF，块数预估又是 0，必须靠内部兜底拦住，
// 否则 Analyze 会一直 append 到 OOM。
func TestAnalyzeStopsOnEndlessReader(t *testing.T) {
	old := maxChunks
	maxChunks = 16
	defer func() { maxChunks = old }()

	out, err := Analyze(zeroReader{}, 128)
	if err == nil {
		t.Fatalf("无限输入必须报错，实际读了 %d 块还没停", len(out))
	}
	if !strings.Contains(err.Error(), "超过上限") {
		t.Fatalf("报错要说清是块数上限，实际：%v", err)
	}
	if len(out) > maxChunks {
		t.Fatalf("应该在 %d 块处停下，实际 %d 块", maxChunks, len(out))
	}
}

// zeroReader 永远只返回 0，没有 EOF——模拟 /dev/zero、命名管道。
type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}
