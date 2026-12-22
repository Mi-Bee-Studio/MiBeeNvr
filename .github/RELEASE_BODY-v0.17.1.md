# v0.17.1 — 飞牛商店审核修复：默认仅 IPv4 监听

<p align="center"><img src="https://raw.githubusercontent.com/Mi-Bee-Studio/MiBeeNvr/v0.17.1/docs/brand/logo-package.svg" width="120" alt="MiBee NVR" /></p>

> 🟡 **v0.17.1 补丁发布。** 修复飞牛商店审核驳回项：Web 管理、RTSP 输出（8554）与 FTP（2121）默认只绑定 IPv4，公网 IPv6 需在安装向导中显式开启。另带一个设置页修复。无配置破坏性变更，数据库与 v0.17.0 相同（schema v50）。

> Docker 镜像：`ghcr.io/mi-bee-studio/mibee-nvr:0.17.1`（或 `:latest`），多架构 amd64 / arm64 / armv7；Docker Hub 同标签镜像 `mibeestudio/mibee-nvr:0.17.1`。

---

## 🛡️ 飞牛商店审核修复（#1437）

- **默认关闭公网 IPv6**：Web 管理端口、RTSP 输出（8554）与 FTP（2121）统一由 `NVR_LISTEN_HOST` 控制，飞牛包默认传 `0.0.0.0`（仅 IPv4）。
- **安装向导新增「公网 IPv6 监听」选项**，默认关闭；只有开启时才使用双栈监听。
- **原生 fpk** 首次生成的配置改为 `listen: "0.0.0.0:9091"`。
- 非飞牛部署不受影响：未设置 `NVR_LISTEN_HOST` 时保持原有“全部接口”行为。

## 🖥️ 设置页修复（#1436）

- 「关于」页的 release notes 现按经过清洗的 HTML 渲染，不再显示原始标签。

## 🖼️ 文档与截图

- README 截图改为「一张主图 + 折叠相册」，首屏更紧凑。
- 国标实时画面截图已脱敏（视频区域替换为占位画面）。

## 🐛 已知问题

- 低端 ARM 上 HEVC 快照约 1.5s/帧，可能撞客户端 3–5s 超时；并发快照没有 singleflight，1 秒缓存与“有 FFmpeg 时优先 FFmpeg”可缓解。

## 📦 安装 / 升级

```bash
# Docker（NAS 推荐 host 网络）
docker run -d --network host \
  -v /mnt/data/mibee-nvr:/data \
  -e NVR_DATA_DIR=/data \
  --name mibee-nvr --restart unless-stopped \
  ghcr.io/mi-bee-studio/mibee-nvr:0.17.1

# Homebrew（macOS / Linux）
brew tap Mi-Bee-Studio/tap && brew install mibee-nvr

# 一键安装（systemd 二进制）
curl -fsSL https://raw.githubusercontent.com/Mi-Bee-Studio/MiBeeNvr/main/install.sh | sudo bash
```

---

## English summary

**v0.17.1 patch** — fixes the fnOS store review rejection: the web management service, RTSP output (8554) and FTP (2121) now bind IPv4 only by default, and public IPv6 must be enabled explicitly in the install wizard (`NVR_LISTEN_HOST`). Also fixes HTML release-notes rendering in Settings → About. No breaking config changes; database schema is unchanged from v0.17.0 (v50).

**Images:** `ghcr.io/mi-bee-studio/mibee-nvr:0.17.1` / `:latest` (also `mibeestudio/mibee-nvr`) — multi-arch amd64/arm64/armv7.
