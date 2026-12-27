package main

import (
	"fmt"
	"io"
	"math"
)

// Chunk 是一段连续字节的统计结果。Offset 是这段数据在原文件里的起始偏移。
type Chunk struct {
	Offset  int64
	Length  int
	Entropy float64 // 0..8，每字节平均信息量
	// Ratio 是归一化熵：Entropy 除以该长度下的理论上限 log2(min(256,Length))。
	// 小文件块只有几十字节时理论上限远低于 8，不归一化就会把随机数据画成"有序"。
	Ratio float64 // 0..1
}

// MinJudgeBytes 是判定"高熵"所需的最小块长度。实测 64 B 是可行的下限：
// 64 B 的随机块 Ratio 约 0.95 以上、同长度文本块约 0.7，分得开。
// 再往下（3~16 B 的块）理论上限 log2(n) 太低，一段普通文本只要每格字符不重复
// 就能顶到上限、被判成"压缩/加密"——这种结论是假的，所以不参与判定，
// 单独累计成 UndecidedBytes，并在输出里注明。
const MinJudgeBytes = 64

// 上限常量：Analyze 会按 chunkSize 分配缓冲、每块 append 一个 Chunk（约 40 B）。
// 不做限制的话 `--chunk 1 big.bin` 会在 50 MB 文件上要 2 GB 内存、直接 OOM 退出
// （实测：50 MB + --chunk 1、内存上限 900 MB，fatal error: out of memory）。
const (
	// MaxChunkSize 单块上限 64 MiB：再大也只是拿内存换分辨率，没有意义
	MaxChunkSize = 64 << 20
	// MaxChunks 块数上限 200 万（约 80 MB 结构体开销），超过就要求放大 chunk
	MaxChunks = 2_000_000
	// MaxWidth 条码宽度上限：每个字符都要拼进字符串，--width 2 亿实测直接 OOM，
	// 而 4096 字符早就超出任何终端/文件的实际用途了
	MaxWidth = 4096
)

// SuggestChunk 给"块数超限"的情况算一个够用的 chunk：至少 1 字节。
func SuggestChunk(size int64) int {
	if size <= 0 {
		return 4096
	}
	s := int((size + MaxChunks - 1) / MaxChunks)
	if s < 1 {
		s = 1
	}
	return s
}

// maxEntropy 返回长度 n 的块理论上能达到的最大每字节熵。
func maxEntropy(n int) float64 {
	if n <= 0 {
		return 0
	}
	limit := n
	if limit > 256 {
		limit = 256
	}
	return math.Log2(float64(limit))
}

// maxChunks 是 Analyze 内部的块数兜底上限。CLI 会用文件大小预估块数提前拒绝，
// 但那招对「读不到头的输入」无效：/dev/zero、命名管道、/proc 下的伪文件
// Stat().Size() 都是 0，预估出 0 块直接放行，于是循环永远读下去、内存一直涨
// （实测 entroscope /dev/zero 3 秒从 34 MB 涨到 50 MB，且永不返回）。
// 这里再兜一层，测试里会把它临时调小来验证。
var maxChunks = MaxChunks

// Analyze 把 r 按 chunkSize 切开，逐块算香农熵。
// 最后一块可能不足 chunkSize，长度按实际字节数记录——不能按 0 补齐，
// 否则文件尾部会被误判成"有序数据"。
func Analyze(r io.Reader, chunkSize int) ([]Chunk, error) {
	if chunkSize <= 0 {
		chunkSize = 4096
	}
	if chunkSize > MaxChunkSize {
		return nil, fmt.Errorf("块长 %d 超过上限 %d", chunkSize, MaxChunkSize)
	}
	var out []Chunk
	buf := make([]byte, chunkSize)
	var off int64
	for {
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			if len(out) >= maxChunks {
				return out, fmt.Errorf("已读 %d 块，超过上限 %d 块：输入可能不是普通文件（设备、管道、/proc 伪文件都不显示大小，会一直读下去），先拷成普通文件再分析，或用 --chunk 调大块长", len(out), maxChunks)
			}
			h := Shannon(buf[:n])
			ratio := 0.0
			if m := maxEntropy(n); m > 0 {
				ratio = h / m
			}
			out = append(out, Chunk{
				Offset:  off,
				Length:  n,
				Entropy: h,
				Ratio:   ratio,
			})
			off += int64(n)
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return out, nil
		}
		if err != nil {
			return out, err
		}
	}
}

// Shannon 返回 buf 的每字节香农熵（0..8）。
// 全相同字节 = 0；完全随机 = 接近 8。
func Shannon(buf []byte) float64 {
	if len(buf) == 0 {
		return 0
	}
	var freq [256]int
	for _, b := range buf {
		freq[b]++
	}
	n := float64(len(buf))
	var h float64
	for _, c := range freq {
		if c == 0 {
			continue
		}
		p := float64(c) / n
		h -= p * math.Log2(p)
	}
	return h
}

// Region 是一段"高熵"区间，用来回答"文件里哪一段不像正常数据"。
type Region struct {
	Start  int64
	End    int64
	Chunks int
	// PeakRatio 是区间内最高的一块归一化熵（0..1）。
	PeakRatio float64
}

// HighEntropyRegions 把归一化熵 >= threshold/8 的相邻块合并成区间。
// 阈值对外仍用 bits 表达（7.2 就是"接近 8"），对内换算成比例，
// 这样几十字节的小块和大块用的是同一把尺子。
func HighEntropyRegions(chunks []Chunk, threshold float64) []Region {
	var out []Region
	var cur *Region
	limit := threshold / 8
	for _, c := range chunks {
		if c.Length < MinJudgeBytes {
			// 样本太小，Ratio 被长度上限抬高，不能据此判断
			if cur != nil {
				out = append(out, *cur)
				cur = nil
			}
			continue
		}
		if c.Ratio >= limit {
			if cur == nil {
				cur = &Region{Start: c.Offset, End: c.Offset + int64(c.Length), Chunks: 1, PeakRatio: c.Ratio}
			} else {
				cur.End = c.Offset + int64(c.Length)
				cur.Chunks++
				if c.Ratio > cur.PeakRatio {
					cur.PeakRatio = c.Ratio
				}
			}
			continue
		}
		if cur != nil {
			out = append(out, *cur)
			cur = nil
		}
	}
	if cur != nil {
		out = append(out, *cur)
	}
	return out
}

// Stats 是整体摘要。
type Stats struct {
	Bytes       int64
	Chunks      int
	MeanEntropy float64
	HighBytes   int64
	// UndecidedBytes 是样本过小（< MinJudgeBytes）、未参与高熵判定的字节数
	UndecidedBytes int64
}

func Summarize(chunks []Chunk, threshold float64) Stats {
	var st Stats
	if len(chunks) == 0 {
		return st
	}
	var sum float64
	for _, c := range chunks {
		sum += c.Entropy
		st.Chunks++
		st.Bytes += int64(c.Length)
		if c.Length < MinJudgeBytes {
			st.UndecidedBytes += int64(c.Length)
			continue
		}
		if c.Ratio >= threshold/8 {
			st.HighBytes += int64(c.Length)
		}
	}
	st.MeanEntropy = sum / float64(len(chunks))
	return st
}

// HighRatio 返回高熵字节占"已判定字节"的比例（0..1）。
// 分母排除样本过小的块：不然一个 55 字节的文本文件会算出 80% 以上的"高熵"。
func (s Stats) HighRatio() float64 {
	judged := s.Bytes - s.UndecidedBytes
	if judged <= 0 {
		return 0
	}
	return float64(s.HighBytes) / float64(judged)
}
