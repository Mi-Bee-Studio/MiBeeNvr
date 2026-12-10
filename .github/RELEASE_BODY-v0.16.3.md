# v0.16.3 — 飞牛应用商店上架准备与登录/设置修复

<p align="center"><img src="https://raw.githubusercontent.com/Mi-Bee-Studio/MiBeeNvr/v0.16.3/docs/brand/logo-package.svg" width="120" alt="MiBee NVR" /></p>

> 🟡 **v0.16.3 补丁发布。** 本版重点是把飞牛 fnOS 安装包推进到应用商店上架要求：开发者证书签名、最小权限运行、按安装向导声明 Web 端口，并补齐卸载清理；同时带上 4 个 v0.16.2 之后的独立修复。无配置变更、无数据库迁移。

> Docker 镜像：`ghcr.io/mi-bee-studio/mibeenvr:0.16.3`（或 `:latest`），多架构 amd64 / arm64 / armv7。

---

## 🛒 飞牛应用商店上架准备

- **签名包**：CI 使用开发者证书对 `.fpk` 签名（`fnpack 1.3.4`），不再产出未签名包；`--nosign` 仅用于本地调试。
- **最小权限**：`config/privilege` 从 root 改为 `run-as: package` + `join-groups: ["docker"]`；长期对外服务仍是容器内的 UID 1000，不以 root 运行。
- **端口声明**：manifest 改为 `service_port=${wizard_port}` + `checkport=true`（要求 fnOS 1.2.1200+），安装时由应用中心检查 Web 端口占用。
- **卸载清理**：卸载/升级钩子会停止并移除应用管理的容器，卸载时同时清理本版本镜像，避免残留容器占用端口。
- **真实图标**：包图标与应用入口图标替换为品牌 PNG（不再使用占位图）。

## 🔐 登录安全修复（#1353 / #1356）

- 登录锁定与限流响应补齐 JSON body 与 `Retry-After`，前端能显示明确的锁定提示，不再只看到空白/通用错误。

## 🧹 审计与安装加固（#1354）

- 路径符号链接、内存探测、会话 ID CSPRNG、请求体上限与安装检查的一批加固。

## ⚙️ 设置页修复（#1357）

- 修改 Web 端口时不再抛错并静默隐藏统一保存栏；设置页保存状态恢复可见。

## ⬆️ 升级说明

自 v0.16.2 直接覆盖安装即可，无配置变更、无数据库迁移。飞牛用户可在应用中心升级（首次上架审核通过后）；手动安装仍支持离线/在线 `.fpk`。

---

## English summary

**v0.16.3 Patch** — prepares the fnOS packages for the app store: developer-certificate signing in CI, least-privilege run-as package with the Docker group, wizard-declared web port with port checking, clean uninstall/upgrade hooks, and real brand icons. Also includes four independent fixes after v0.16.2: explicit login lockout/429 responses, audit/install hardening, and the settings save-bar fix. Drop-in upgrade — no configuration or database changes.
