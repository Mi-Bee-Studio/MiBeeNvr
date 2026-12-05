# v0.16.0 — 权限与审计 · 片段回放 · 一键 HTTPS · 无 FFmpeg 快照

<p align="center"><img src="https://raw.githubusercontent.com/Mi-Bee-Studio/MiBeeNvr/v0.16.0/docs/brand/logo-package.svg" width="120" alt="MiBee NVR" /></p>

> 🟢 **v0.16.0 正式发布。** 本版是一次大步前进的特性版本：多用户角色与操作审计、一致性备份/恢复、带过期链接的纯 Go 片段分享、局域网一键 HTTPS、首次启动引导、分层资源预算，以及去 FFmpeg 路线的第一步。数据库与存储升级自动完成，但**权限与平台默认行为有变化，建议先看升级说明**。
>
> Docker 镜像：`ghcr.io/mi-bee-studio/mibeenvr:0.16.0`（或 `:latest`），多架构 amd64 / arm64 / armv7。

---

## 🔐 权限、审计与运维（#1257 / #1254 / #1258 / #1250）

- **多用户角色与 RBAC 强制**（#1257）：管理面可按角色分配访问权限；此前依赖未鉴权或宽泛权限的调用方可能收到 `403`。
- **异步审计日志**（#1254）：所有写操作留痕；API Key 调用被正确标识，不再记成匿名写入（#1258）。
- **一致性备份与分阶段恢复**（#1250）：配置与数据库一并导出，恢复前先做校验。
- **一键诊断包**（#1247）：导出前自动脱敏，便于跨设备排查。

## 🎬 回放与片段（#1268 / #1269 / #1270 / #1281 / #1293）

- **纯 Go 录像片段 + 过期分享链接**（#1268）：无需转码即可分享一段录像，链接自动失效（#1269 / #1270）。
- **按时间范围跨录像片段**（#1281）：片段可跨越多个录像文件，播放列表按墙上时钟规划（#1282 / #1283），并校验合并时长（#1299）。
- **回放审阅体验**：时间轴区间选择（#1293）、拖拽容错（#1278）、工具栏显示修正（#1298）、短片段的真实时长（#1302）。

## 🛠 部署与资源治理（#1262 / #1264 / #1237 / #1259）

- **局域网一键自签名 HTTPS**（#1262）：配合完整的 HTTPS 部署指南（#1227）。
- **首次启动引导**（#1264）：带智能默认值的初始化流程。
- **分层资源预算**（#1237）：按设备档位推导缓存/缓冲预算，可在配置中覆盖当前档位（#1259）；SQLite 缓存与读池按档位定型（#1241），合并缓冲取自资源计划（#1242）。低端档位有 CI 护栏（#1243 / #1244）。
- **录制运行时门控**（#1274 / #1275）：档位变化不再重启录制器。

## 📡 平台与接入（#1304 / #1305 / #1306 / #1312 / #1314）

- **GB28181 目录驱动退役**（#1304）：完整目录中消失的相机，平台侧通道会退役；配套文档（#1305）与依赖升级（#1306）。
- **按相机 PTZ 能力覆盖**（#1312）：解决个别机型能力上报不准的问题。
- **国标相机录音修复**（#1314）：相机在媒体到达后才开始录像，避免空片段。
- **Home Assistant 设备关系修正**（#1206）：hub 关联实体补上 `via_device_id`。

## ⚡ 播放性能（#1253 / #1252 / #1249 / #1248）

- HTTP H.265 路径用 WebGL2 YUV 平面渲染（#1253）；WebCodecs 直接接收打包 I420（#1252）。
- WASM 播放器整数化 YUV 转换与帧合并（#1249）；27 MB ONNX Runtime wasm 按需加载（#1248）。
- 新增前端健康面板与匿名 RUM（#1271 / #1287），统一轮询调度器（#1246）。

## 🧩 去 FFmpeg 第一步（#1316）

- 单帧快照与基于 hub 的像素运动门控改为**进程内解码**，FFmpeg 退为兜底路径。
- **未安装 FFmpeg 也能出快照、跑 hub 像素门控**；特殊格式在安装 FFmpeg 时会自动回退，行为不回退。
- **音频触发支持 AAC 相机**（#1318）：响度触发此前仅支持 G.711，现在 AAC（含 HE-AAC / HE-AAC v2）同样生效——纯 Go 解码，静态构建保持零 CGO；Opus 相机暂不生效。
- 同相机并发的快照请求**共享一次解码**并带 1 秒缓存；有 FFmpeg 时 HEVC 相机走 FFmpeg 优先（#1319）。
- 新增解码路径遥测（`nvr_codec_decode_total` 等）——纯 Go 与 FFmpeg 的占比首次可观测（#1319）。
- 安装包解压不再依赖外部 `xz`；新增真机跑分工具，便于每次上游库升级后复验。
- 低端四核 ARM 上 HEVC 快照明显慢于 H.264——同相机并发现已合并、有 FFmpeg 时 HEVC 走 FFmpeg 优先；如仍遇客户端超时，可为这些相机配置快照 URL 或保留 FFmpeg。

## 🐛 修复

- p2psdk：ICE 重启在 gather 中途关闭时的空指针崩溃（#1313）。
- 回放列表视图与浏览器 AI 覆盖层失效（#1311）；懒加载路由失败后骨架屏卡死（#1213）。
- 相机重复流保持（#1308）；指针捕获与拖拽异常（#1276 / #1285）。
- 审计中间件顺序调整，被鉴权拒绝的写操作也会留痕（#1255）。
- CLI 备份/恢复子命令执行后正确退出（#1251）。

## ⚠️ 破坏性变更与升级须知

- **RBAC**：升级前确认管理员账号与 API Key。
- **资源分层**：请确认所选档位与设备内存匹配。
- **GB28181**：依赖稳定通道 ID 的部署，升级前确认上游目录完整。
- **源码构建**：需 Go 1.27（#1228）。
- 数据库与存储结构升级自动完成。Docker 更新镜像 tag；飞牛经应用中心升级（离线包 `mibee-nvr-fnos-0.16.0.fpk`、在线包 `mibee-nvr-fnos-online-0.16.0.fpk`）；Windows/macOS 覆盖安装；裸机 Linux 替换二进制后按原方式启动。完整升级指引见 [Upgrade Guide](https://github.com/Mi-Bee-Studio/MiBeeNvr/blob/v0.16.0/docs/zh/upgrade-guide.md)。

## 📦 安装 / 升级

```bash
# Docker（NAS 推荐 host 网络）
docker run -d --network host \
  -v /mnt/data/mibee-nvr:/data \
  -e NVR_DATA_DIR=/data \
  --name mibee-nvr --restart unless-stopped \
  ghcr.io/mi-bee-studio/mibeenvr:0.16.0

# 一键安装（systemd 服务）
curl -fsSL https://raw.githubusercontent.com/Mi-Bee-Studio/MiBeeNvr/v0.16.0/install.sh | sudo bash
```

---

## English summary

**v0.16.0 Feature Release** — permissions, audit, clip sharing, one-click HTTPS and the first FFmpeg-free step.

**Highlights:**
- **Multi-user RBAC + async audit trail** (#1257, #1254): roles are enforced; API-key writes are attributed correctly.
- **Consistent backup/restore and redacted diagnostics** (#1250, #1247).
- **Pure-Go clip sharing with expiring links** (#1268) and cross-recording wall-clock clips (#1281).
- **One-click LAN HTTPS** (#1262) and first-run setup wizard (#1264).
- **Tier-based resource budgets** (#1237, #1259) with a tiny-tier CI guardrail.
- **GB28181 catalog-driven channel retirement** (#1304) and per-camera PTZ overrides (#1312).
- **FFmpeg-free snapshots and hub pixel gating** (#1316): both work in-process; FFmpeg stays as fallback. The loudness audio trigger now covers AAC cameras too (#1318), concurrent snapshot requests share one decode, and the pure-Go/FFmpeg split is measurable (#1319).
- **Upgrades:** database/storage migration is automatic; RBAC, resource tiers and GB28181 defaults need review. Source builds require Go 1.27.

**Full Changelog**: https://github.com/Mi-Bee-Studio/MiBeeNvr/compare/v0.15.0...v0.16.0