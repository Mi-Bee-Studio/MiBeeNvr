# 在飞牛 fnOS 上部署

> 通过 `.fpk` 包把蜂录安装到 fnOS。每个版本发布两个包：**离线版** `.fpk`
> （双架构镜像 docker-save 进包 —— 安装无需访问镜像仓库，ghcr 慢/不可达环境首选）
> 和**在线版** `.fpk`（极小 —— 首次启动时拉取镜像，按延迟自动选择 ghcr 或阿里云
> ACR 镜像源）。包只是封装现成的多架构 Docker 镜像，不涉及后端代码改动。

## 为什么用 host 网络

ONVIF WS-Discovery 使用 UDP 多播（`239.255.255.250:3702`），Docker 默认 bridge 会阻断它。因此包内容器用 `network_mode: host`，摄像头自动发现正常工作。manifest 用 `service_port=${wizard_port}` + `checkport=true`（要求 fnOS 1.2.1200+），在安装向导里选择 Web 端口，应用中心会在启动前检查占用；其它监听不在 manifest 中声明：安装向导的「公网 IPv6 监听」默认关闭，RTSP 输出（8554）、FTP（2121）等服务默认关闭，可在 **Web UI → 设置 → 服务** 中按需开启；安装向导的「公网 IPv6 监听」默认关闭，Web 及之后开启的服务只绑定 IPv4 `0.0.0.0`，需要公网 IPv6 访问时再在向导中开启。若安装后发现端口冲突：Web 端口可在 **Web UI → 设置 → 通用 → "Web 界面端口"** 修改，FTP 端口在 **设置 → 服务** 中修改。

## 离线版 vs 在线版

| | 离线 `.fpk` | 在线 `.fpk` |
|---|---|---|
| 体积 | ~150 MB（内置双架构镜像） | ~65 KB |
| 安装时联网 | 不需要（加载内置镜像） | 需要（启动时拉取） |
| 镜像来源 | 内置 tar | 自动：ghcr（海外）/ ACR（国内更快） |
| 适用 | ghcr 拉取慢/被墙 | 网络通畅、想要小包 |

两者都在[发布页](https://github.com/Mi-Bee-Studio/MiBeeNvr/releases)：
`mibee-nvr-fnos-<ver>.fpk`（离线）与 `mibee-nvr-fnos-online-<ver>.fpk`（在线）。

## 包的工作原理（重要）

包**不使用** fnOS 的 `docker-project` 资源 —— 那会让 fnOS 在安装期间就执行
`docker compose up`，此时离线镜像还没 `docker load`，拉取必然失败。因此 `cmd/main`
自己掌管容器完整生命周期：

- **start**：（离线）`docker load` 内置的本架构 tar → `docker run --network host`；
  （在线）探测 ghcr 与 ACR 延迟 → 从更快的一方 `docker pull` → `docker run`
- **stop**：`docker stop` + `docker rm`
- **status**：`docker inspect`

`cmd/main` 是**双模式**的：发现 `${TRIM_APPDEST}/images/` 下有内置 tar 就走离线路径，
没有就走在线拉取路径 —— 同一份脚本同时服务两种包，从离线版升级到在线版（或反之）
无感切换。`app/docker/docker-compose.yaml` 实际上是 vestigial（保留作参考），
真正的入口是 `cmd/main`。`config/privilege` 以 **package** 用户运行，并通过
`join-groups: ["docker"]` 获得 Docker socket 访问权限；长期对外服务是容器内的
UID 1000，不以 root 运行。`config/resource` 为 `{}`（无 docker-project）。

## 时区

`cmd/main` 启动容器时自动跟随 fnOS 宿主机系统时区：读取 `/etc/timezone`（或
`timedatectl`）传给容器 `-e TZ`，并把宿主机 `/etc/localtime` 只读挂载进容器
（镜像自带 tzdata）。录像目录名/文件名按容器本地时区命名，因此默认配置下
开箱即为 NAS 本地时间；在应用设置里显式选择时区并重启后，盘上命名同样跟随
所选时区（历史目录名不会自动改名）。

## 架构说明（x86）

`cmd/main` 把 `TRIM_SYS_ARCH` 映射到镜像架构：`x86`（fnOS 对 x86_64 的称呼，与
`x86_64`/`amd64`/`x64` 等价）→ amd64；`aarch64`/`arm64`/`armv8*`/`arm` → arm64
（64 位内核上 64 位镜像可正常运行）—— 修复了
[#311](https://github.com/Mi-Bee-Studio/MiBeeNvr/issues/311) 中 x86 fnOS 主机
无法启动的问题（此前架构变量为空，产生 `mibee-nvr-.tar`）。包内不含 armv7 镜像
（fnOS 无 32 位 ARM 产品线）。

## 包源码

在 [`deploy/fnos/`](../../deploy/fnos)；在线版与离线版共用同一份源码（`cmd/main`
双模式），仅 `app/images/` 在线打包时不打入。

## 构建 `.fpk`

先安装 [`fnpack`](https://github.com/ckcoding/fnnas-docs/blob/main/docs/cli/fnpack.md)，然后：

```bash
./deploy/fnos/build.sh 0.17.0              # 离线包：需要本地已构建双架构镜像
./deploy/fnos/build.sh --online 0.13.0    # 在线包：不含镜像，无需 docker
```

版本号必须是 `X.Y.Z`（fnOS 拒绝 pre-release 后缀），**并且**必须等于镜像 tag——不一致会在 NAS 拉镜像时报误导性的 `manifest unknown`。`build.sh` 会把同一个版本号写入 `manifest` 和 compose 的 `${VERSION}`，并把产物命名为确定性的
`mibee-nvr-fnos-<ver>.fpk` / `mibee-nvr-fnos-online-<ver>.fpk`。正式发布包由 CI 用开发者证书签名；本地无证书调试时设
`FNPACK_BUILD_ARGS=--nosign`，该包不能提交上架。

## 安装 / 上架

- **本地测试：** fnOS → 应用中心 → 手动安装 → 选择生成的 `.fpk`，或 `appcenter-cli install-fpk mibee-nvr.fpk`。
- **上架应用商店：** 在 [飞牛开发者中心](https://developer.fnnas.com/console) 创建应用，上传用当前开发者证书签名的 `.fpk`，补充截图与审核说明后提交审核；审核通过后手动「发布上线」。签名材料由 CI 从 GitHub Environment `fnos-release` 的 `FNOS_SIGNING_KEY` / `FNOS_SIGNING_CERT` 读取，私钥不入仓。见 [fnOS 上架文档](https://developer.fnnas.com/docs/quick-started/publish-application)。

## 卸载、重装与配置文件位置

fnOS 卸载应用时**不勾选“删除应用数据”**会保留应用数据卷（录像、数据库、`mibee-nvr.yaml` 全在里面），重装后直接沿用旧配置。挂载源路径可通过 `docker inspect mibee-nvr` 查看（`/data` 的源路径），配置文件在 `<该路径>/mibee-nvr.yaml`。

**存储路径必须填容器内路径**（默认 `/data`），不要填 `/vol1/...` 这类宿主机路径——容器内不存在该挂载，进程（非 root）无法创建。历史版本（≤ v0.11.0）的初始化向导不校验这一点，填了宿主机路径的配置在下次重启时会因 `mkdir` 权限被拒进入崩溃循环（[#434](https://github.com/Mi-Bee-Studio/MiBeeNvr/issues/434)）。新版已双重防护：向导保存前探测路径可创建性；启动时容器内不可用的 `root_dir` 会记录 ERROR 并回落到数据卷路径，而不是崩溃循环。旧版中招后的解法：卸载时勾选“删除应用数据”重装，或把数据卷里 `mibee-nvr.yaml` 的 `storage.root_dir` 改回 `/data` 后重启容器。

## 升级流程

fnOS 通过应用生命周期驱动升级：提升 `manifest.version` + 镜像 tag，重新构建 `.fpk`，平台会执行 `upgrade_init`/`upgrade_callback`（数据/配置迁移钩子），再停止并重启应用。应用数据目录下的录像/数据库/配置在升级中保持不变。见 [fnOS 应用框架](https://github.com/ckcoding/fnnas-docs/blob/main/docs/core-concepts/framework.md)。

## 图标

`ICON.PNG` / `ICON_256.PNG` / `app/ui/images/icon_{64,256}.png` 使用 `docs/brand/` 下的品牌 PNG（仅支持 PNG，不支持 SVG）。

## Docker 版 → 原生版迁移

飞牛商店同时提供 Docker 封装版（`.fpk`）与原生本地版，两者的数据目录互不通用——
直接卸载 Docker 版再装原生版，配置与相机清单不会自动带过去，需要走一次备份/恢复：

1. **迁移前（Docker 版仍在运行）**导出备份包（配置 + 数据库索引，不含录像文件）：
   Web UI → 设置 → 备份，或：

   ```bash
   curl -u admin:你的密码 "http://<NVR地址>:9090/api/backup?include_secrets=1" -o nvr-backup.tar.gz
   ```

   `include_secrets=1` 保留相机凭据等完整配置——迁移场景必需，注意保管备份文件。

2. **安装原生版**并完成首次初始化。
3. **导入备份**：Web UI → 设置 → 备份 → 恢复，或：

   ```bash
   curl -u admin:你的密码 -F backup=@nvr-backup.tar.gz http://<NVR地址>:9090/api/backup/restore
   ```

   校验通过后以 `*.restore-pending` 暂存，服务重启（或下次启动）时自动安装生效——详见[备份与恢复](backup-restore.md)的恢复一节。

4. **录像文件不在备份包里**。要保留历史录像，把 Docker 数据卷里的录像根目录
   （默认 `/data/recordings`，`docker inspect mibee-nvr` 查看 `/data` 的宿主源路径）
   整体拷贝到原生版的录像根目录，保持相对路径结构不变；目录位置不一致时，恢复后
   用 `repair` 相关命令重建索引。只想迁移配置、不要历史录像可跳过这步。
5. **收尾**：确认相机全部在线后再卸载 Docker 版（勾选"删除应用数据"释放空间）。

机制细节见[备份与恢复](backup-restore.md)。
