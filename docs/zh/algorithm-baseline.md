# 算法基线与外部引入机制

目标：任何「性能优化」都有尺子，任何「换新算法」都要过门槛。

## 基线快照

```bash
make bench            # 生成 tests/bench/baselines/{normal,tiny}.json（storage + muxer，20x）
make bench-compare CURRENT=/tmp/current.json   # 与 normal 基线比较，默认阈值 15%
```

- 基线文件是**提交进仓库**的对照尺（含 `benchtime`），每次刷新都要在 PR 里说明原因；
- 比较失败（ns/op 或 allocs/op 上升、MB/s 下降超过 15%）时命令返回非零，可直接作为性能 PR 的合并门；
- `internal/merge` 的基准需默认 `-benchtime=1s` 才会生成含关键帧的合成段（20x 会因无关键帧而失败），需要时单独跑：`--packages ./internal/merge/ --benchtime 1s`。

## 引入门槛（四项全满足才考虑）

1. 基线语料主指标提升 ≥ 20%，或误报率下降 ≥ 30%；
2. 峰值 RSS 增幅 ≤ 5%；
3. 有 A/B 开关，可一键回退；
4. 新路径有回归测试（TDD），旧路径保持绿。

不满足就只记录结论，不引入。

## 季度候选清单（issue 记录，不写进代码）

- 解码：libde265 的 SIMD/多线程构建、WebCodecs 覆盖变化、更快的 HEVC wasm；
- 检测：浏览器 ONNX Runtime Web 上轻量检测新版本（YOLO / RT-DETR 类）可行性；ViBe / MOG2 与本仓压缩域打分对比；
- 后端：纯 Go H.265 解码、`copy_file_range`/reflink 在合并路径的收益、SQLite 替代（如 turso）；
- 工程：新 Go 版本的标准库/GC/调度改进。

季度节奏：2026-Q4 已完成；**2027-Q1（第二季度）在 #1288 跟踪**，目标在季度末（2027-03-31 前）产出 `tests/bench/reports/2027-Q1.md` 并复核 M5/R4S 基线代表性。

每季度产出一份评估报告（`tests/bench/reports/YYYY-QN.md`，含候选、测量方法、数据、结论；首份见 `tests/bench/reports/2026-Q4.md`），
判定「采纳」时必须附 `make bench-compare` 的前后对比。
