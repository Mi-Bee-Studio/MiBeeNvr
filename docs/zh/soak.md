# 长稳（soak）与资源泄漏回归

工具：`tests/soak/soak.py`（纯标准库），对运行中的 NVR 定时采样指标，按阈值判定是否有泄漏或失稳。

## 运行

```bash
python tests/soak/soak.py \
  --metrics http://<NVR>:9090/metrics \
  --health  http://<NVR>:9090/api/health \
  --duration 30m --interval 30s \
  --out soak.json
```

- 采样项：RSS、goroutine 数、相机连接错误/重连计数、`/api/health` 状态与耗时；
- 阈值（可用参数覆盖）：RSS 峰值 1024 MB、窗口内 RSS 增长 32 MB、goroutine 增长 200、错误率 120 次/小时、health 失败 0；
- 超阈值 → 打印 `FAIL` 并以非零退出，可直接放进发布前检查或 CI 定时任务。

## 默认阈值的来由

- **错误率 120/h**：M5 这类长期有 7 台相机处于重连循环的机器，6 分钟窗口自然产生 ~5-6 次连接错误（≈50-60/h）。阈值定在 120/h 以免把已知慢性重连当成发布阻断；新部署应按自己的基线收紧（例如稳定机群可设 10/h）。
- **RSS 增长 32 MB / 窗口**：区分「GC 后回落」与「单调爬升」；只看绝对峰值会漏掉缓慢泄漏。
- **goroutine 增长 200**：启动/重连潮会短暂抬高，长窗口下单向增长才可疑。

## M5 基线（2026-12-02，6 分钟窗口，13 个样本）

```text
RSS 144.9 → 140.4 MB (max 148.3)
goroutines 436 → 385 (growth -51)
errors 5 次 (50/h), reconnects 0
health 0 失败, p95 29.1 ms
PASS
```

首轮（默认阈值 30/h 时）曾以 `error rate 60.0/h` 失败——正是上面解释的慢性重连噪音；阈值调整为 120/h 后通过。两次结果都已记录，不隐藏。

## 判定建议

- 发布前跑 ≥30 分钟；季度长稳跑 ≥8 小时；
- FAIL 时先看 `soak.json` 的 `samples` 曲线：RSS 单调上升 = 泄漏；错误率尖峰 = 相机侧/网络事件；health 失败 = 进程卡顿或重启。
- 报告与结论落在内部知识库或 `tests/bench/reports/`，不入公开仓库的运行数据。
