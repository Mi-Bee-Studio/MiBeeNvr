# 每周可观测报告与优化闭环

目标：让「这周哪里退化了」由数据回答，而不是靠感觉。工具是仓库内的 `tests/obs/weekly_report.py`（纯标准库，无依赖）。

## 生成报告

```bash
# 直接读正在运行的 NVR
python tests/obs/weekly_report.py --metrics http://192.168.1.10:9090/metrics --out weekly.md

# 或先抓取再用文件离线生成（便于归档/脱敏）
curl -s http://192.168.1.10:9090/metrics > metrics.txt
python tests/obs/weekly_report.py --file metrics.txt --out weekly.md
```

报告包含：

- **Process**：RSS、goroutine 数、运行时长；
- **Cameras needing attention**：按 `nvr_camera_reconnect_attempts_total` + `nvr_camera_connection_errors_total` + `nvr_camera_errors_total` 汇总的 Top 5；
- **Latency p95**：segment write / merge / rolling merge / sqlite query / cleanup / codec probe（直方图桶估算）；
- **Throughput**：录制字节、段数、清理删除数、streamhub 输入帧；
- **Findings**：超过默认阈值的条目（可被 issue 直接引用）。

默认阈值（可用 `--thresholds thresholds.json` 覆盖）：

| 指标 | 阈值 |
|---|---|
| 单相机重连+错误 | 10 |
| segment write p95 | 2000 ms |
| merge p95 | 60000 ms |
| sqlite query p95 | 100 ms |
| 进程 RSS | 1 GiB |

## 闭环（报告不自动建 issue）

1. 每周固定时间生成报告，落到 `<data>/reports/weekly-YYYY-WW.md`（或内部知识库），保留至少 4 周；
2. 维护者复核 **Findings** 与 Top 5 表格；
3. 每条确认的退化开一个 issue，正文**引用报告片段**（相机 ID 可用序号替代），并写清「指标 → 影响 → 期望」；
4. 修复后用同一命令生成下一周报告，对比阈值与 Top 5 判断是否真的恢复。

> 报告含相机 ID 与运行数据，属内部资料：不要提交到公开仓库；对外引用时先脱敏。

## 测试

```bash
cd tests/obs && python -m unittest -v test_weekly_report
```

覆盖：标签解析、直方图 p95、Top 5 排序、阈值触发、空数据降级、无发现时的提示文案。


## 系统健康面板与前端 RUM（v0.15+）

- 「系统健康」卡片（仪表盘）显示：资源档位、RSS/goroutine、磁盘可用、相机状态分布、播放采样计数（WebRTC 首帧均值以 ms 显示）；数据来自 `GET /api/system/health-panel`（只读、轻查询）。
- 前端 RUM 默认开启、10% 采样，仅上报事件类型/协议/耗时（首帧、卡顿、协议回退、解码降级、长任务），**不含**相机名、IP 或画面；可在同卡片内关闭（localStorage 记住）。
- 上报端点 `POST /api/rum`（批量 ≤50），计数进入健康面板；页面隐藏时也会尽力冲刷。
