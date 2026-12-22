# 蜂录（MiBee NVR）

<p align="center">
  <img src="docs/brand/logo-package.svg" width="140" alt="蜂录 logo" />
</p>

[![GitHub Release](https://img.shields.io/github/v/release/Mi-Bee-Studio/MiBeeNvr?style=flat&label=Release)](https://github.com/Mi-Bee-Studio/MiBeeNvr/releases)
[![CI](https://img.shields.io/github/actions/workflow/status/Mi-Bee-Studio/MiBeeNvr/ci.yml?style=flat&label=CI)](https://github.com/Mi-Bee-Studio/MiBeeNvr/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/Go-00ADD8?style=flat&logo=go&logoColor=white)](https://go.dev/)
[![Svelte](https://img.shields.io/badge/Svelte-FF3E00?style=flat&logo=svelte&logoColor=white)](https://svelte.dev/)
[![SQLite](https://img.shields.io/badge/SQLite-003B57?style=flat&logo=sqlite&logoColor=white)](https://www.sqlite.org/)
[![Docker](https://img.shields.io/badge/Docker-2496ED?style=flat&logo=docker&logoColor=white)](https://www.docker.com/)
[![ARM](https://img.shields.io/badge/ARM-0091BD?style=flat&logo=arm&logoColor=white)](https://www.arm.com/)
[![License: AGPL-3.0-only](https://img.shields.io/badge/License-AGPL--3.0--only-blue?style=flat)](LICENSE)
[![Contributors](https://img.shields.io/github/contributors/Mi-Bee-Studio/MiBeeNvr?style=flat&label=Contributors)](https://github.com/Mi-Bee-Studio/MiBeeNvr/graphs/contributors)

> **60 秒把任意低功耗 ARM 设备变成专业 NVR。**
> 单二进制、零依赖、无需云端。512MB 内存预算即可在低功耗 ARM 设备上运行。

![空载内存](https://img.shields.io/badge/空载内存-38_MB-2ea44f?style=flat-square)
![冷启动](https://img.shields.io/badge/冷启动-122_ms-2ea44f?style=flat-square)
![容量](https://img.shields.io/badge/68路@226Mbps录制-CPU_24%25-2ea44f?style=flat-square)
![低配档](https://img.shields.io/badge/RK3399跑28路-2ea44f?style=flat-square)

<sub>自测值——测试方法与完整曲线见[性能](#性能)。</sub>

> [**中文**](README.zh.md) — [English](README.md)

## 截图

<img src="docs/zh/images/surveillance.webp" width="720" alt="监控宫格：多相机实时画面，带健康评分与 AI 叠加" />

<sub>*监控宫格：多相机实时画面（WebCodecs / MJPEG），带健康评分与 AI 叠加*</sub>

<details>
<summary>更多截图</summary>

| 录像 | 摄像头管理 |
|---|---|
| <img src="docs/zh/images/recordings.webp" width="100%" alt="录像时间轴与 AI 事件标记" /> | <img src="docs/zh/images/cameras.webp" width="100%" alt="摄像头：发现、分组、启停与转推管理" /> |
| *可按相机缩放的时间轴与 AI 事件标记；支持列表与延时视图* | *发现扫描、拖拽分组、启停管理、转推输出一站式完成* |

</details>

## 快速开始

### 一键安装（推荐）

```bash
curl -fsSL https://raw.githubusercontent.com/Mi-Bee-Studio/MiBeeNvr/main/install.sh | sudo bash
```

自动下载二进制、创建系统用户（`nvr`）、生成配置、安装 systemd 服务并启动。数据目录 `/var/lib/mibee-nvr`，浏览器打开 `http://localhost:9090` 进入 Web 界面。

### Docker

```bash
docker compose --project-directory . -f deploy/docker/docker-compose.yml up -d
```

录像存外接盘时，修改 `docker-compose.yml` 中的卷挂载并设置 `NVR_DATA_DIR=/data` 与之对应（文件内有注释示例）。

镜像发布在 GHCR（`ghcr.io/mi-bee-studio/mibee-nvr`，旧名 `mibeenvr` 仍可使用），Docker Hub 保留同标签镜像——Hub 拉取更快时直接用它：

```bash
docker run -d --name mibee-nvr --restart unless-stopped -p 9090:9090 -v ./data:/data mibeestudio/mibee-nvr:latest
```

### Homebrew（macOS / Linux）

```bash
brew tap Mi-Bee-Studio/tap
brew install mibee-nvr          # 命令行 / 服务端二进制
brew install --cask mibee-nvr   # macOS 桌面应用
```

<details>
<summary>其它方式：预编译二进制、源码编译</summary>

```bash
# 预编译二进制（AMD64 / ARM64 / ARMv7）
wget https://github.com/Mi-Bee-Studio/MiBeeNvr/releases/latest/download/mibee-nvr-arm64
chmod +x mibee-nvr-arm64
./mibee-nvr-arm64 init --password 你的密码
./mibee-nvr-arm64 -config mibee-nvr.yaml
```

```bash
# 源码编译
git clone https://github.com/Mi-Bee-Studio/MiBeeNvr.git
cd MiBeeNvr && make build
```

</details>

详细步骤见[快速上手](docs/zh/getting-started.md)。

## Home Assistant

仓库内置的自定义集成可以把 NVR 变成 HA 原生实体——直接经 HACS 安装：

1. **HACS → ⋮ → 自定义仓库** → 添加 `Mi-Bee-Studio/MiBeeNvr`（类别：*集成*）→ 下载 **MiBee NVR**。待通过 HACS 默认仓库列表审核后，直接在 HACS 搜索即可。
2. 重启 Home Assistant。
3. **设置 → 设备与服务 → 添加集成 → MiBee NVR**——填 Web UI 地址、端口（默认 `9090`）与 Web 登录凭据；RTSP 端口（`8554`）与轮询间隔可在集成选项里调整。经 mDNS 广播 `_mibee-nvr._tcp` 的 NVR 会被自动发现——确认预填地址并登录即可。

每台相机可获得：**摄像头实体**（H.264/H.265 走内置 RTSP 输出；MJPEG/JPEG 走直通）、**connectivity** 与 **recording** 两个二进制传感器、一个 **recording** 开关。MQTT 触发、低延迟卡片等见[集成指南](docs/zh/home-assistant.md)。

## 为什么选蜂录？

- **单二进制**：零依赖、内嵌 Svelte 5 SPA、`CGO_ENABLED=0`
- **低功耗 ARM 就绪**：1GB 内存可跑，512MB 内存预算（以树莓派 3B 为最低基线验证）
- **即插即录自动发现**：ONVIF 相机入网即后台自动注册，无需手动扫描；带凭据的相机以待激活状态等待你补齐凭据
- **IP 自愈**：Wi-Fi 漫游跨 AP 换 IP 的相机按序列号自动寻回并重连
- **自适应录制**：压缩域运动分析让安静画面降为延时级稀疏写入，动静或响亮声音即刻恢复全速——静态场景省盘 75%–98%，切换零丢帧（[详见下文](#自适应录制)）
- **双层 AI 检测**：浏览器端 ONNX Runtime Web + WebGPU 加速、无需推理服务器；服务端可选官方伴随引擎 MiBeeVision——分析录像、事件回写、语义触发自适应录制
- **现代 Web 界面**：深浅主题、中/英/俄/日四语、响应式；WebCodecs 播放 H.265
- **无需云端**：自托管、无订阅、无锁定——可用 Tailscale / Cloudflare Tunnel / WireGuard 远程访问，也可在具备兼容信令/中继部署时使用内置 P2P 客户端（[详见](docs/zh/remote-access.md)）

## 自适应录制

监控画面 95% 的时间无事发生，连续录像却始终全帧率写盘。自适应录制在 NVR 侧分析压缩码流（P 帧尺寸相对滚动基线的偏离，全程零解码），安静时降为延时级稀疏写入，一有动静立即恢复全帧率。切换瞬间冲刷 GOP 预缓冲，稀疏→全速**零丢帧**——不花屏、回放无空洞。

- **静态场景省盘 75%–98%**——实测数据：2K H.265 相机从 ~2700 MB/h 降到 ~688 MB/h（含活动时段）
- **五路唤醒信号**：码率尖峰 · 异常响声（G.711 dBFS）· 子码流 ~1fps 采样像素域 CV（专治码率恒定的智能编码器相机）· 相机侧 ONVIF 移动侦测 · 语义触发 API（MiBeeVision 官方引擎或任意 AI / 家庭自动化）
- **分层录制**：子码流 24/7 连续兜底、一帧不漏，主码流只录事件——这个组合在其他 NVR 里仍是开放的特性请求
- **离线调参**：`eval-replay` 用既有录像回放门控决策，不碰生产就能预演参数效果

完整管线、调参与遥测详见[自适应录制](docs/zh/adaptive-recording.md)。

## 性能

三个硬件档位的自测数据——测试方法、判定口径与完整资源曲线见[压测报告](docs/zh/performance-benchmark.md)。全程出厂默认配置，不含任何需手动打开的优化开关。

| 硬件 | 负载 | 结果 |
|---|---|---|
| 任意（空载） | — | 内存 38 MB，冷启动 122 ms |
| x86 台式机（i5-12600KF） | 68 路 · 226 Mbps 录制，另加 32 路并发观看 | CPU 24%，API p50 < 11 ms，零失败 |
| RK3399 NAS（低配档） | 28 路录制 | CPU 20–23%（瓶颈在 eMMC 存储） |
| 低功耗 ARM SBC（代表机型） | 18 路，80% iowait 风暴 | health API p50 13.5 ms |

## 可观测性

- **指标** —— `/metrics` 上约 100 个 `nvr_*` Prometheus 指标（每相机流、存储、SQLite、播放、P2P），附可直接导入的 Grafana 仪表盘与告警规则（`deploy/grafana/`）
- **日志** —— 结构化 slog 输出 stdout/journald，可选远程投递 VictoriaLogs（NDJSON 或 OTLP）
- **追踪**（可选）—— OpenTelemetry 分布式追踪，OTLP/HTTP 导出：覆盖每个 API 请求、相机连接尝试、合并/清理任务、GB28181 会话与 AI 管线推送；追踪开启时日志行自动携带 `otel_trace_id`/`otel_span_id`，在任何 OTLP 兼容后端一键实现日志↔链路互跳

详见[监控指标](docs/zh/metrics.md)与[配置手册 → observability](docs/zh/configuration.md)。

## 支持的协议

| 协议 | 方向 | 说明 |
|------|------|------|
| RTSP | 相机 → NVR | H.264/H.265/MJPEG |
| HTTP JPEG | 相机 → NVR | 快照流 |
| ONVIF | 相机 ↔ NVR | 发现、云台、流地址、MotionAlarm 事件 |
| 小米（CS2 + TUTK） | 相机 → NVR | CS2 P2P + 旧版 TUTK（7 型号），云端认证 |
| GB/T 28181 | 相机 → NVR | SIP 平台、自动注册、语音对讲、云台、设备侧回放（v0.14 起转正为生产支持） |
| SIP 门铃 | 门禁设备 → NVR | Doorbird/Akuvox/海康门口机：来电弹窗、双向 G.711 对讲 |
| SRT / RTMP（接入） | 推流端 → NVR | 跨网络推入、低延迟传输 |
| WHIP | 推流端 → NVR | 浏览器 / 手机 / OBS 30+ 的 WebRTC 推流（H.264 + Opus） |
| HLS | NVR → 观看端 | 按需起流，支持 LL-HLS |
| WebRTC（WHEP） | NVR → 观看端 | 亚秒延迟 |
| HTTP-FLV | NVR → 观看端 | 浏览器友好 |
| DLNA / UPnP AV | NVR → 电视 | 局域网媒体服务器——电视直接浏览播放录像库 |
| RTSP（输出服务） | NVR → 外部 | 每台相机一个地址 `rtsp://<nvr>:8554/<camera-id>` |
| RTMP / RTSP（转推） | NVR → 外部 | 原生 Go 转推至远端目标 |

## 文档

带一句话简介的完整目录见 [`docs/zh/README.md`](docs/zh/README.md)。常用入口：

- [快速上手](docs/zh/getting-started.md) · [配置参考](docs/zh/configuration.md) · [CLI](docs/zh/cli.md) · [API 参考](docs/zh/api/README.md)
- [部署](docs/zh/deployment.md)（含 NAS 指南：unRAID / fnOS / 群晖 / 威联通 / iStoreOS / 极空间；[deb/rpm 原生包](docs/zh/install-linux.md)）· [远程访问](docs/zh/remote-access.md)
- [故障排查](docs/zh/troubleshooting.md) · [升级指南](docs/zh/upgrade-guide.md)

版本号、配置语法、CLI 参数**只**以本仓库的 releases 与 `docs/zh/` 为权威来源。外部转载教程、“评测”、SEO 聚合页均未经我们审阅，常含有编造的版本号与跑分。若你看到的第三方内容与文档不符，以文档为准，欢迎提 issue 告知。

**微信公众号**：蓝宝石的傻话（版本发布公告，中文）

<p align="left">
  <img src="docs/brand/wechat-account-qr.webp" width="320" alt="微信公众号二维码 — 蓝宝石的傻话" />
</p>

## 贡献

1. 提交前跑 `make lint`（golangci-lint v2，先 `make lint-install`），新功能补测试
2. Web SPA：Node 22，`cd web && npm run build && npm run test`
3. 写清晰的提交信息

项目结构——`cmd/mibee-nvr/` CLI 入口、`internal/` 核心包、`web/` Svelte 5 SPA、`deploy/` 服务文件、`docs/` 中英双语文档、`tests/` 跨包集成测试。详见[架构总览](docs/zh/architecture.md)。

感谢所有贡献者，包括 v0.17.0 的 [@genelee26](https://github.com/genelee26)（时间轴缩放、AI 事件合并泳道、HLS 崩溃修复、AI 时长事件）、[@vefose](https://github.com/vefose)（FLV/AVI 解析修复）与 [@ejo090](https://github.com/ejo090)（日语界面翻译）：

[![Contributors](https://contrib.rocks/image?repo=Mi-Bee-Studio/MiBeeNvr)](https://github.com/Mi-Bee-Studio/MiBeeNvr/graphs/contributors)

## 许可证

[AGPL-3.0-only](LICENSE) © Mi&Bee Studio，附 [`pkg/` 链接例外](LICENSE.pkg-linking-exception)：

- **使用蜂录**（运行、录像、看流）：无任何义务——自由使用，包括商用。
- **修改并分发**：修改版须以 AGPL-3.0 发布。
- **基于 `pkg/` 构建自己的程序**：链接例外允许，你的程序许可自选。
- **通过 HTTP/WebSocket API 与运行中的 NVR 交互的独立程序**：从不受该许可证影响。

v0.10.1 及更早版本为 MIT 许可，对该范围继续有效。见 [NOTICE](NOTICE) 与 [CONTRIBUTING.md](CONTRIBUTING.md)。
