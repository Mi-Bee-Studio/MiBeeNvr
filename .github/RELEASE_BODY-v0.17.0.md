# v0.17.0 — 配置热重载、新信息架构与时间轴体验升级

<p align="center"><img src="https://raw.githubusercontent.com/Mi-Bee-Studio/MiBeeNvr/v0.17.0/docs/brand/logo-package.svg" width="120" alt="MiBee NVR" /></p>

> 🟢 **v0.17.0 正式版。** 本版主线是**配置热重载**：从 Web 界面保存的设置即时生效，不再需要重启服务。同时带来设置页信息架构重构、时间轴缩放与 AI 事件泳道、小米扫码登录、P2P 二维码绑定、浏览器侧 AI 事件、日语界面与一批稳定性修复。升级前请阅读[升级指南](https://github.com/Mi-Bee-Studio/MiBeeNvr/blob/main/docs/zh/upgrade-guide.md)：数据库 schema 自动迁移到 v50，**不可降级**。

> Docker 镜像：`ghcr.io/mi-bee-studio/mibee-nvr:0.17.0`（或 `:latest`），多架构 amd64 / arm64 / armv7；Docker Hub 同标签镜像 `mibeestudio/mibee-nvr:0.17.0`（旧名 `mibeenvr` 仍可用）。
> 新增 Homebrew：`brew tap Mi-Bee-Studio/tap && brew install mibee-nvr`（macOS / Linux）。

---

## ⚡ 配置热重载：设置即改即生效（#1360–#1374）

从 Web 界面保存的设置会即时应用，不再统一要求重启。界面会标出仍然需要重启的项；手改 YAML 文件仍需重启（没有文件监听）。

- 时区热切换，设置无需重启（#1360）
- 设置分级：能即时应用的立即应用，不能的明确标注（#1361）
- 清理、WebDAV 读写模式、转码 worker、Vision 开关即时生效（#1362）
- 通知重建、WebDAV 启停（#1363）；DLNA 与门铃服务（#1364）；RTMP / SRT / RTSP 输出监听器（#1365）
- FLV、转码、WebDAV 前缀、TLS 与监听地址惰性切换（#1366）；远端 S3 卸载重建与代理切换（#1367）
- GB28181 SIP 热重建与 gbapi 动态运行时（#1368）
- 自动发现、WebRTC 与合并设置（#1372）；分阶段恢复在进程内应用，延时摄影周期合并跟随实时配置（#1374）

## 🧭 全新设置与页面信息架构（#1424、#1423、#1425、#1426）

- 设置页从 14 个平铺分类改为任务导向的分组导航，支持深度链接与懒加载（#1424）
- 摄像头页头部重组、设备搜索与引导式添加流程（#1423）
- 仪表盘：关注摘要、KPI 资源卡片、内容优先排序（#1425）
- 监控网格选择器指引与画面墙控制分组（#1426）

## 🎞️ 时间轴与回放（#1382、#1401、#1393、#1381）

- 日时间轴与回放条支持缩放和平移（#1382）
- 滚轮缩放改为 Ctrl/⌘ + 滚轮，手势与边缘体验打磨（#1401）
- AI 事件以合并泳道绘制在中性覆盖率下方（#1393）
- 时间轴 tooltip 挂载到 body，避免被容器裁剪（#1381）

## 🤖 AI 事件（#1371、#1432）

- 支持带 `ended_at` 的时长事件（#1371）
- 浏览器侧检测（ONNX Runtime Web）现在通过 `POST /api/ai/events/browser` 回传，记为 `source=browser` 的 AI 事件；前端把连续检测聚合为有始有终的时长事件后再上报（#1432）

## 📱 设备接入（#1406、#1412、#1420、#1428、#1429）

- 小米扫码登录：用米家 App 扫码（#1406）；长轮询只挂起一次、由服务端保持（#1412）；修复真实扫码必失败的问题（数字 nonce + 成功状态词表，#1420）
- P2P 二维码绑定管理 API 与设置卡片（#1428）；绑定 token 缓存与绑定账号 owner 查看面（#1429）

## 🎥 转码与媒体管线（#1407、#1409、#1418、#1380、#1373）

- VAAPI 管线经探测校验，硬件检测更诚实，任务诊断更完整（#1407）
- 转码高级逃生选项、运行时硬件回退、重新探测、诊断与播放解码回退（#1409）
- FLV 从 SPS 第 3 字节读取 HEVC profile，并防护过短的 H.264 SPS（#1418）
- 停止迟到的 muxer 写入导致的服务崩溃（#1380）
- muxer 写入 stss 同步样本，解析器无需再探测媒体数据（#1373）

## 🛡️ 稳定性与修复（#1417、#1430、#1375、#1376、#1377、#1427、#1378、#1419、#1397）

- 磁盘压力写保护 + AI 处理租约（#1417）
- 会话续期后采用新的过期时间，活跃登录不再过期（#1430）
- P2P 重连阶梯通过节点发现重拨，mesh 扩容期间设备保持在线（#1375）
- 健康异常分改为渐进惩罚（#1376）；异常历史跨重启保留、自基线 IDR 上限（#1377）
- 周期合并产物按 retention 过期（#1427）
- GB28181 重新登记继承已归档配置而非出厂默认（#1378）
- 设置保存不再因 WebDAV 前缀返回 400；小米二维码图片改同源代理（#1419）
- 按进程而非端口占用识别已运行实例（#1397）

## 🌍 国际化与品牌（#1388、#1389、#1392、#1421）

- 新增日语界面（#1388）；时长本地化与词典校验门禁（#1389）；紧凑时间轴时长本地化（#1392）
- 中文产品名统一为“蜂录”，同步中文文档与界面文案（#1421）

## 🚀 安装与分发（#1387、#1395、#1414、#1405）

- fnOS 应用商店签名包准备（#1387）
- 发布 Docker Hub 镜像并自动提交 winget manifest（#1395）
- 镜像名对齐 `mibee-nvr`，双名推送 Docker Hub + ACR（#1414）
- Home Assistant HACS 就绪打包：zeroconf manifest 与 ZeroconfServiceInfo 流程（#1405）
- 新增 Homebrew tap：`brew tap Mi-Bee-Studio/tap && brew install mibee-nvr`

## ⚠️ 破坏性 / 行为变更

- **数据库 schema v46 → v50**：首次启动自动迁移，**不可降级**；升级前备份数据库与配置。
- **热重载语义**：Web UI 保存即时生效；手改 YAML 仍需重启；仍需重启的设置会在界面标注。
- **磁盘写保护**：达到 `cleanup.disk_usage_threshold`（默认 85%）后拒绝新分段，低于阈值 3 个点后自动恢复；清理卡住时磁盘也不会被写满。
- **AI 处理租约**：`ai_status=processing` 的录像最多受 30 分钟保护，崩溃的消费者不会永久占住清理队列。
- **清理范围**：`cleanup.retention_days` 现在也清理周期合并产物。
- **健康事件双上限**：默认最多保留 10000 条（`health.events_max_count`）。
- **时间轴滚轮**：普通滚轮不再缩放，需 Ctrl/⌘ + 滚轮。
- 完整说明与最低版本要求见升级指南；本版 Go 最低版本不变（1.27）。

## 🐛 已知问题

- 低端 ARM 上 HEVC 快照约 1.5s/帧，可能撞客户端 3–5s 超时；并发快照没有 singleflight，1 秒缓存与“有 FFmpeg 时优先 FFmpeg”可缓解。必要时为相机配置快照 URL 或保留 FFmpeg。

## 📦 安装 / 升级

```bash
# Docker（NAS 推荐 host 网络）
docker run -d --network host \
  -v /mnt/data/mibee-nvr:/data \
  -e NVR_DATA_DIR=/data \
  --name mibee-nvr --restart unless-stopped \
  ghcr.io/mi-bee-studio/mibee-nvr:0.17.0

# Homebrew（macOS / Linux）
brew tap Mi-Bee-Studio/tap && brew install mibee-nvr

# 一键安装（systemd 二进制）
curl -fsSL https://raw.githubusercontent.com/Mi-Bee-Studio/MiBeeNvr/main/install.sh | sudo bash
```

---

## 🙏 贡献者

感谢本版的新贡献者：[@genelee26](https://github.com/genelee26)（#1371、#1380、#1381、#1382、#1393）、[@vefose](https://github.com/vefose)（#1418、#1433）、[@ejo090](https://github.com/ejo090)（#1388）。

---

## English summary

**v0.17.0 feature release** — configuration hot reload: settings saved in the Web UI now apply live instead of requiring a restart, alongside a settings IA redesign, timeline zoom/pan with an AI-event lane, Xiaomi QR login, P2P QR binding, browser-side AI events, a Japanese UI and a batch of stability fixes.

**Highlights:**
- **Hot reload** (#1360–#1374): timezone, cleanup, WebDAV, transcode workers, Vision, notifications, DLNA, doorbell, RTMP/SRT/RTSP outputs, FLV, TLS, GB28181 SIP, S3 offload and merge settings apply in-process. Hand-edited YAML still needs a restart.
- **New IA** (#1424, #1423, #1425, #1426): grouped settings navigation, camera page and dashboard redesigns.
- **Timeline** (#1382, #1401, #1393): zoom/pan, Ctrl/⌘ + wheel, merged AI-event lane.
- **AI events** (#1371, #1432): duration events with `ended_at`; browser detections reported as `source=browser`.
- **Devices** (#1406, #1420, #1428, #1429): Xiaomi QR login and P2P QR binding.
- **Media** (#1407, #1409, #1418, #1380, #1373): transcoding diagnostics/fallbacks, FLV HEVC fix, muxer `stss`.
- **Stability** (#1417, #1430, #1375, #1376, #1377): disk-pressure write guard with AI lease, session renewal, P2P reconnect ladder, health scoring.
- **Distribution**: fnOS signed store package (#1387), Docker Hub + winget auto-submit (#1395), dual image names (#1414), HACS-ready HA packaging (#1405), and a new Homebrew tap.

**Contributors:** @genelee26, @vefose, @ejo090.

**Images:** `ghcr.io/mi-bee-studio/mibee-nvr:0.17.0` / `:latest` (also `mibeestudio/mibee-nvr` on Docker Hub, legacy alias `mibeenvr`) — multi-arch amd64/arm64/armv7.

**⚠️ Breaking/behavior changes:** DB schema v46 → v50 (automatic, no downgrade — back up first); hot-reload semantics; disk-pressure write guard; 30-minute AI-processing lease; periodic-merge outputs pruned by retention; health-event count cap (10000); timeline wheel zoom now requires Ctrl/⌘. See the upgrade guide.
