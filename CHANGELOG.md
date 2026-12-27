# 变更记录

## 1.0.3
- **设备/管道/伪文件会把进程读死（低危，资源耗尽）**：块数上限是按 `Stat().Size()` 预估的，而 `/dev/zero`、命名管道、`/proc` 下的伪文件大小都是 0，预估成 0 块直接放行；真正读起来又没有 EOF。实测 `entroscope /dev/zero` 永不返回，3 秒内常驻内存从 34 MB 涨到 50 MB，一直涨下去直到 OOM；`/proc/<pid>/status` 这类伪文件同理。
  现在两层拦：`analyzeFile` 先 `stat` 再 `open`，`Mode().IsRegular()` 为假直接拒绝并给出 `dd` 拷贝示例（先 stat 是必须的——命名管道的 `open` 会阻塞等写端，先 open 会连报错都来不及就挂住）；`Analyze` 内部再兜一层块数上限，任何「读不到头」的输入都会在 200 万块处报错退出，而不是一直 append。
- 新增两个用例：`TestNonRegularFileRejected`（`/dev/zero` 和 fifo 必拒、空普通文件不受影响）、`TestAnalyzeStopsOnEndlessReader`（无限 reader 必须在块数上限处返回错误，不能一直读）。
- 不影响的路径：普通文件（含 0 字节空文件）行为不变，`--width`/`--chunk` 上限、颜色与图例输出均未改动。

## 1.0.2
- **`--chunk 1` 这类参数会把进程撑爆（低危，资源耗尽）**：`Analyze` 按块长分配缓冲、每块再 append 一个 `Chunk`（约 40 B 结构体），块数完全由用户给的 `--chunk` 决定。实测 50 MB 文件配 `--chunk 1`、内存上限 900 MB，直接 `fatal error: out of memory` 退出，脚本里调用就是一次硬失败。
  现在两道闸：单块上限 `MaxChunkSize = 64 MiB`（超了按用法错误退出）；块数按文件大小预估，超过 `MaxChunks = 200 万` 就拒绝分析，并直接给出可用建议值——`50 MB + --chunk 1` 现在的提示是「块数约 52428800 超过上限 2000000（文件 52428800 字节，当前块长 1）：把 --chunk 调到 27 以上」。`Analyze` 自身也挡住超限块长，绕过 CLI 直接调用同样安全。
- **无颜色输出时图例被当成结论（低危，结论失真）**：重定向到文件或脚本里调用时没有 ANSI 颜色，图例只剩一句「· 有序（文本/代码/零填充）」，一条全随机数据的报告也顶着一行"有序"。现在无颜色时也输出完整梯度：「· 图例（由疏到密）：· 有序  ░ 偏有序  ▒ 较密  █ 压缩/加密」。
- **`--width` 同样能把进程撑爆（低危，资源耗尽）**：条码每个字符都拼进一个字符串，实测 `--width 200000000`（内存限 900 MB）直接 `fatal error: out of memory`。现在上限 `MaxWidth = 4096`，超过按用法错误退出。
- 新增四个用例：`TestChunkCountGuard`（超限必拒 + 照建议值改完必成）、`TestChunkSizeGuard`（CLI 与 `Analyze` 双层拦截）、`TestWidthGuard`、`TestLegendIsNotAVerdict`（无颜色输出里不能再出现结论式的一句话）。

## 1.0.1
- **小文件被误判成「压缩/加密」（低危，结论失真）**：为了至少画出 16 格，`analyzeFile` 会把块调小到 `size/16`；而 `Ratio` 是按「该长度的理论上限」归一化的，于是 3~16 字节的块理论上限只有 1.6~4 bits，一段普通文本只要每个字符不重复就顶满上限。实测 55 字节的 `/etc/hostname` 报出 **81.8% 高熵**。
  现在引入 `MinJudgeBytes = 64`：块长不足 64 字节不参与高熵判定，单独计入 `UndecidedBytes`，输出与 JSON 里都注明「其中 X 样本过小，未参与高熵判定」。
  实测 1.2 KB 文本 → 0.0%、1.2 KB 随机 → 100.0%、1 MB 随机 → 100.0%，55 B 文本 → 0.0% 并给出样本过小提示。
- 新增两个用例：`TestSmallChunksAreNotJudged`（小样本不进高熵字节、不形成高熵区间）、`TestAllUndecided`（全部样本过小时占比为 0 而非 NaN）；`TestHighEntropyRegionsMergeAndSplit` 的块长从 10 改到 100（10 字节本来就该被判为样本过小）。

## 1.0.0
- 首个版本：流式分块算香农熵，按块渲染彩带条码（无颜色时用 `·░▒▓█` 梯度）；
- 归一化熵：按每块长度的理论上限归一（`log2(min(256, len))`），小文件的块不会被误判成「有序」；
- 小于 16 块的文件自动缩小块大小，保证至少 16 格；
- 高熵区间自动合并成连续段，给出偏移、长度、峰值；
- 文件头识别 18 种容器格式（zip/gzip/png/jpeg/pdf/elf/pe/7z/xz/zstd/sqlite/tar/mach-o/bzip2/lz4/rar…）；
- `--json` 机读输出；重定向时自动关闭 ANSI 颜色；
- 21 个单测，`go test -race` 通过。
