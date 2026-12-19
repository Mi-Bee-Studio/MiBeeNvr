# MiBee NVR 部署指南

本指南涵盖 MiBee NVR 的安装、配置和生产环境维护。

## 安装方式

### 一键安装脚本（推荐）

安装脚本会自动下载最新版本的二进制文件、创建 `nvr` 系统用户、初始化配置并安装 systemd 服务。

```bash
# 安装最新版本
curl -fsSL https://raw.githubusercontent.com/Mi-Bee-Studio/MiBeeNvr/main/install.sh | sudo bash
```

安装指定版本：

```bash
sudo ./install.sh --version v0.16.0
```

卸载（保留 `/var/lib/mibee-nvr` 中的录像数据）：

```bash
sudo ./install.sh --uninstall
```

如果配置文件不存在，安装程序会提示输入管理员密码。安装完成后，Web 界面可通过 `http://<主机IP>:9090` 访问。

### Linux 软件包（deb / rpm）

Debian/Ubuntu（amd64、arm64）与 RHEL 系（x86_64、aarch64）可直接安装官方原生包——包管理器接管二进制、systemd 单元与升级，数据仍固定在 `/var/lib/mibee-nvr`。详见 [Linux 软件包](install-linux.md)。

### Docker

#### 前置条件

- Docker Engine 20.10+ 和 Docker Compose v2（或 Podman 等兼容运行时）
- 检查版本：
  ```bash
  docker --version
  docker compose version
  ```

#### 快速启动

# 方式 A：直接运行 — 自动初始化（推荐）
docker run -d \
  --name mibee-nvr \
  --restart unless-stopped \
  -p 9090:9090 \
  -v ./data:/data \
  ghcr.io/mi-bee-studio/mibee-nvr:latest

# 方式 B：带初始密码
docker run -d \
  --name mibee-nvr \
  --restart unless-stopped \
  -p 9090:9090 \
  -e NVR_PASSWORD=你的密码 \
  -v ./data:/data \
  ghcr.io/mi-bee-studio/mibee-nvr:latest

# 方式 C：使用 docker-compose.yml
mkdir -p data
docker compose --project-directory . -f deploy/docker/docker-compose.yml up -d

> **首次设置**：在没有配置文件的情况下启动时，MiBee NVR 会自动生成默认配置并以**设置模式**运行 — 所有 API 端点无需认证即可访问。通过 Web UI 设置页面或 `NVR_PASSWORD` 环境变量设置密码。一旦设置密码，将强制执行身份验证。

#### 配置说明

- **自动初始化**：如果在 `/data/mibee-nvr.yaml` 不存在配置文件，会自动生成包含合理默认值的配置。无需手动设置。
- **初始密码**：通过 `NVR_PASSWORD` 环境变量设置。如果未设置，应用将以设置模式启动（无认证） — 通过 Web UI 设置页面设置密码。
- **数据目录**：通过 `NVR_DATA_DIR` 环境变量，`storage.root_dir` 在 Docker 容器中自动设置为 `/data`。

#### Docker Hub 镜像

上面的镜像托管在 GHCR（源头）。同一多架构镜像会同步到 Docker Hub，标签完全一致（`X.Y.Z`、`X.Y`、`X`、`latest`）——Hub 拉取更快时直接换前缀：

```bash
docker pull mibeestudio/mibee-nvr:latest
```

#### docker-compose.yml 详解

完整的配置文件及各字段说明：

```yaml
services:
  mibee-nvr:
    # 容器镜像：官方预构建镜像
    image: ghcr.io/mi-bee-studio/mibee-nvr:latest

    # 容器名称（便于管理和查看日志）
    container_name: mibee-nvr

    # 自动重启策略：除非手动停止，否则总是重启
    restart: unless-stopped

    # 端口映射：主机端口:容器端口
    ports:
      - "9090:9090"               # Web 界面和 REST API
      - "2121:2121"               # FTP 服务
      - "2122-2140:2122-2140"     # FTP 被动模式端口范围

    # 数据卷挂载：将主机的 ./data 目录挂载到容器的 /data
    # 用于持久化存储配置文件、录像数据和数据库
    volumes:
      - ./data:/data

    # 环境变量
    environment:
      - NVR_DATA_DIR=/data         # 指定数据目录路径
      - TZ=Asia/Shanghai            # 设置时区

    # 健康检查：每 30 秒检查一次服务状态
    healthcheck:
      test: ["CMD", "mibee-nvr", "health"]  # 健康检查命令
      interval: 30s                           # 检查间隔
      timeout: 5s                             # 超时时间
      start_period: 10s                       # 启动后延迟开始检查
      retries: 3                              # 重试次数
```

#### 使用预构建镜像 vs 本地构建

**选项 A：使用预构建镜像（推荐）**

- 镜像地址：`ghcr.io/mi-bee-studio/mibee-nvr:latest`
- 架构标签：`latest`（多架构：amd64 + arm64）

直接使用 `docker-compose.yml` 中的默认镜像地址即可，无需额外操作。

#### 在 NAS OS 上部署

同一个多架构 Docker 镜像可安装到大多数 NAS 操作系统。所有 NAS 部署共享一个设计选择：**必须用 `network_mode: host`** —— ONVIF 摄像头自动发现使用 UDP 多播（`239.255.255.250:3702`），Docker 默认的 bridge 会阻断它。各平台指南（含精确的 UI 路径、数据卷路径、端口冲突提示）：

| 平台 | 指南 |
|------|------|
| unRAID | [deployment-unraid.md](deployment-unraid.md) —— Community Applications 模板 |
| 飞牛 fnOS | [deployment-fnos.md](deployment-fnos.md) —— `.fpk` 应用包 |
| iStoreOS / OpenWrt | [deployment-istoreos.md](deployment-istoreos.md) —— Compose（默认 host 网络） |
| Synology DSM | [deployment-synology.md](deployment-synology.md) —— Container Manager → 项目 |
| 威联通 QNAP QTS | [deployment-qnap.md](deployment-qnap.md) —— Container Station → 应用程序 |
| 极空间 ZSpace | [deployment-zspace.md](deployment-zspace.md) —— Docker → Compose |

镜像如何保持最新（手动拉取，或可选的 Watchtower），见[自动升级指南](deployment-autoupdate.md)。


**选项 B：本地构建**

如果需要自定义构建或使用最新源码：

```bash
# 多阶段构建（在容器内编译前端和后端，需要网络拉取基础镜像）
docker build -t mibee-nvr -f deploy/docker/Dockerfile .

# 交叉编译 ARM64（在容器内交叉编译，不需要 QEMU）
make docker-build-arm64

# 构建所有架构
make docker-build-all
```

本地构建后，将 `docker-compose.yml` 中的 `image:` 替换为本地标签。

#### 常用 Docker 操作

```bash
# 查看实时日志
docker compose logs -f mibee-nvr

# 查看最近 100 行日志
docker compose logs --tail 100 mibee-nvr

# 重启服务
docker compose restart mibee-nvr

# 停止服务（保留数据）
docker compose down

# 停止并删除数据卷（警告：删除所有录像数据！）
docker compose down -v

# 更新到最新镜像
docker compose pull
docker compose up -d

# 查看容器状态
docker compose ps

# 查看资源使用情况
docker stats mibee-nvr

# 查看健康检查状态
docker inspect --format='{{.State.Health.Status}}' mibee-nvr
```

> **注意**：由于使用 distroless/scratch 基础镜像，无法通过 `docker exec` 进入容器调试。请使用 `docker compose logs` 查看日志。

#### 使用 Docker CLI

如果不使用 Docker Compose，可以直接用 Docker 命令运行：

```bash
# 1. 登录 GHCR（私有镜像需要）
echo YOUR_GITHUB_TOKEN | docker login ghcr.io -u USERNAME --password-stdin

# 2. 拉取镜像
docker pull ghcr.io/mi-bee-studio/mibee-nvr:latest

# 3. 运行容器
docker run -d \
  --name mibee-nvr \
  --restart unless-stopped \
  -p 9090:9090 \
  -p 2121:2121 \
  -p 2122-2140:2122-2140 \
  -v ./data:/data \
  -e NVR_DATA_DIR=/data \
  -e TZ=Asia/Shanghai \
  ghcr.io/mi-bee-studio/mibee-nvr:latest

# 4. 查看状态
docker ps
docker logs -f mibee-nvr
docker inspect --format='{{.State.Health.Status}}' mibee-nvr
```

**运行指定版本：**

```bash
docker pull ghcr.io/mi-bee-studio/mibee-nvr:0.16.0
docker run -d --name mibee-nvr ... ghcr.io/mi-bee-studio/mibee-nvr:0.16.0
```

**停止和删除：**

```bash
docker stop mibee-nvr
docker rm mibee-nvr
```

**更新到最新版：**

```bash
docker stop mibee-nvr
docker rm mibee-nvr
docker pull ghcr.io/mi-bee-studio/mibee-nvr:latest
docker run -d ... ghcr.io/mi-bee-studio/mibee-nvr:latest
```
#### 数据备份与恢复

**备份：**

```bash
# 1. 停止容器
docker compose stop

# 2. 备份数据目录
tar czf nvr-backup-$(date +%Y%m%d).tar.gz data/

# 3. 重新启动服务
docker compose start
```

**恢复：**

```bash
# 1. 停止并删除容器
docker compose down

# 2. 解压备份文件
tar xzf nvr-backup-20240101.tar.gz

# 3. 重新启动服务
docker compose up -d
```

#### 在 ARM 开发板上使用 Docker（如树莓派）

树莓派需要使用 ARM64 架构镜像：

```yaml
# docker-compose.yml — 树莓派配置
services:
  mibee-nvr:
    image: ghcr.io/mi-bee-studio/mibee-nvr:latest
    deploy:
      resources:
        limits:
          memory: 512m      # 限制内存，防止 OOM
```

注意事项：

- 片段时长：低内存设备（可用 RAM ≤2 GB，如树莓派 3B）使用 30s；可用 RAM >2 GB 的主机（x86、Banana Pi M5）最高 2m。配置值会在启动时自动钳制到平台上限。
- 建议使用外接 USB 硬盘（ext4 格式）存储录像数据
- 同时录制不超过 2-3 路摄像头，具体取决于分辨率和码率

#### Docker 常见问题

**权限错误**

容器以非 root 用户运行（UID 65534）。如果遇到挂载目录权限问题：

```bash
chown -R 65534:65534 ./data
```

**端口冲突**

MiBee NVR 提供三种方式配置监听端口，按推荐顺序：

1. **Web UI（首选）**：设置 → 通用 → "Web 界面端口"。修改后保存即生效（服务自动重启）。这是装完之后改端口的首选入口，无需改配置文件或重启容器。
2. **安装时指定**：裸机 `./install.sh --port 9091`（首次安装时设置）。
3. **环境变量（NAS host 网络/Docker）**：`NVR_LISTEN_PORT=9091`（用于 `network_mode: host` 的 NAS 部署，Docker 端口映射在 host 模式下无效）。

> 旧的 `mibee-nvr.yaml` 中 `server.listen: ":9191"` 仍然有效，但上述三种方式更直观，无需手改配置文件。

**容器频繁重启**

通常是配置文件错误导致。检查日志：

```bash
docker compose logs mibee-nvr
```

**FTP 无法连接**

确保被动端口范围（2122-2140）已映射且未被防火墙阻止。

**时区不正确**

在 `docker-compose.yml` 中添加 `TZ` 环境变量：

```yaml
environment:
  - TZ=Asia/Shanghai
```

**Docker Compose v1 vs v2**

- 使用 `docker compose`（带空格，v2 版本）
- 不使用 `docker-compose`（带连字符，v1 版本，已过时）

**ONVIF 设备发现在 Docker 中不工作**

ONVIF 自动发现使用 WS-Discovery 协议（UDP 组播至 `239.255.255.250:3702`）。Docker 默认的 bridge 网络会阻止组播流量，因此自动发现无法找到设备。

解决方案：

1. **Host 网络模式**（推荐用于发现功能）：在 `docker-compose.yml` 中取消 `network_mode: host` 的注释，并删除 `ports` 段。容器将共享宿主机网络栈，从而支持组播。若宿主机的 9090 端口已被占用（如群晖 DSM），改用其他端口：装完后在 **Web UI → 设置 → 通用 → "Web 界面端口"** 修改（首选），或部署前设 `NVR_LISTEN_PORT=9191` 环境变量——容器会直接绑定该宿主端口。健康检查（`mibee-nvr health`）会自动读取配置中的监听端口，无需额外设置。

2. **手动探测**（任何网络模式下均可）：在 Web UI 的摄像头页面中，使用"手动探测"区域直接输入设备 IP 地址。此方式不依赖组播，在任何 Docker 配置下均可使用。

3. **手动添加摄像头**：直接在摄像头表单中指定 ONVIF 端点 URL（如 `http://192.168.1.100/onvif/device_service`）。ONVIF 连接、PTZ 控制和流媒体在 bridge 模式下均正常工作——仅自动发现受影响。

### 手动安装

如果你需要完全控制安装过程，或者安装脚本不适用于你的场景：

```bash
# 1. 从 GitHub Releases 下载二进制文件
#    https://github.com/Mi-Bee-Studio/MiBeeNvr/releases
sudo cp mibee-nvr /usr/local/bin/mibee-nvr
sudo chmod +x /usr/local/bin/mibee-nvr

# 2. 创建系统用户和数据目录
sudo useradd -r -s /bin/false -d /var/lib/mibee-nvr nvr
sudo mkdir -p /var/lib/mibee-nvr
sudo chown -R nvr:nvr /var/lib/mibee-nvr

# 3. 初始化配置（提示输入管理员密码）
sudo -u nvr /usr/local/bin/mibee-nvr init \
    --password <your-password> \
    --data-dir /var/lib/mibee-nvr \
    --config /var/lib/mibee-nvr/mibee-nvr.yaml \
    --listen ":9090"

# 4. 安装 systemd 服务
sudo cp deploy/mibee-nvr.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now mibee-nvr
```

### 从源码编译

```bash
git clone https://github.com/Mi-Bee-Studio/MiBeeNvr.git
cd MiBeeNvr

# 编译当前架构版本
make build

# 交叉编译 ARM64 版本（如树莓派）
make cross

# 运行测试
make test

# 代码检查
make lint
```

直接将交叉编译的二进制文件部署到树莓派：

```bash
make deploy RPi_HOST=user@your-rpi-host
make deploy-check RPi_HOST=user@your-rpi-host
make rollback RPi_HOST=user@your-rpi-host
```

## Systemd 服务

服务文件维护在 [`deploy/mibee-nvr.service`](../../deploy/mibee-nvr.service) 中。关键配置：

- **二进制文件**：`/usr/local/bin/mibee-nvr`
- **配置文件**：`/var/lib/mibee-nvr/mibee-nvr.yaml`
- **工作目录**：`/var/lib/mibee-nvr`
- **运行用户**：`nvr`
- **安全加固**：`NoNewPrivileges`、`PrivateTmp`、`ProtectSystem=strict`、`ProtectHome`
- **内存限制**：`MemoryMax=512M`（默认注释掉；树莓派 3B 建议取消注释）

常用命令：

```bash
sudo systemctl start mibee-nvr
sudo systemctl stop mibee-nvr
sudo systemctl restart mibee-nvr
sudo systemctl status mibee-nvr
sudo journalctl -u mibee-nvr -f   # 跟踪日志
```

## 反向代理

### Caddy

Caddy 提供自动 HTTPS，配置最简洁：

```caddyfile
nvr.example.com {
    reverse_proxy localhost:9090
}
```

指定邮箱用于 TLS 证书：

```caddyfile
{
    email admin@example.com
}

nvr.example.com {
    reverse_proxy localhost:9090
}
```

### Nginx

```nginx
server {
    listen 80;
    server_name nvr.example.com;

    location / {
        proxy_pass http://localhost:9090;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }

    location /dav/ {
        proxy_pass http://localhost:9090;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_request_buffering off;
        proxy_buffering off;
    }
}
```

> 完整方案（内置 TLS、自签证书与客户端信任、WebSocket / SSE / 上传的必备参数、端口与协议矩阵、排障）：见 [HTTPS 部署](https.md)。

## 低内存设备注意事项（如树莓派 3B）

树莓派 3B 仅有 905MB 内存。为保证稳定运行：

- **片段时长**：低内存设备（可用 RAM ≤2 GB，如树莓派 3B）使用 30s；可用 RAM >2 GB 的主机（x86、Banana Pi M5）最高 2m，可将滚动合并需处理的分片数减半。更长的片段会在内存中缓存更多帧（如 120 秒片段占用 60-80MB），因此配置值会在启动时自动钳制到平台上限（≤2 GB → 30s，>2 GB → 最高 2m），若被降低会给出告警。
- **内存限制**：在 `deploy/mibee-nvr.service` 中取消注释 `MemoryMax=512M`，防止 OOM。
- **存储**：使用外接 USB 硬盘（ext4）存储录像。SD 卡在持续写入场景下会快速磨损。
- **摄像头数量**：建议同时录制不超过 2-3 路 H.264/H.265 流，具体取决于分辨率和码率。
- **自动档位（新增）**：启动时会按「物理内存与 cgroup 上限取小」自动选择 tiny（≤1 GiB）/ small（≤2 GiB）/ normal（≤8 GiB）/ large 四档，并据此设置 SQLite 每连接页缓存与读连接池（tiny 8 MB × 4 连接，normal 32 MB × 5）与合并缓冲区大小（tiny 1 MiB，normal 4 MiB，large 16 MiB）。日志中会有 `resource budget applied to storage` 一行。需要强制保守档位（例如小内存虚拟机做验证）时设置环境变量 `NVR_RESOURCE_TIER=tiny`（systemd 用 `Environment=`，Docker 用 `-e NVR_RESOURCE_TIER=tiny`）。也可以写进配置 `resources.tier: tiny|small|normal|large`（环境变量优先）。运行中可 `GET /api/system/resources` 查看当前档位、来源（`env`/`config`/`auto`）与全量预算；仪表盘「资源档位」卡片显示同一份数据。

## NAS / 大内存设备优化（tmpfs 缓冲）

在内存充裕的主机（NAS、x86 小主机，8 GB+ RAM）上，频繁的小分片写入会让机械硬盘无法休眠，也加速 SD/eMMC 磨损。**零代码改动**的缓解方案是用 Linux `tmpfs` 作为 NVR 的临时录像目录，让小分片先写进内存，再由后台合并任务把大文件一次性落盘到机械硬盘。

```bash
# 1. 挂一块 tmpfs（按可用内存调整 size，建议不超过总内存的 25-30%）
sudo mount -t tmpfs -o size=2G tmpfs /mnt/nvr-tmp

# 2. 在 mibee-nvr.yaml 中把 storage.root_dir 指向 tmpfs 挂载点
#    storage:
#      root_dir: /mnt/nvr-tmp
#
# 然后把最终归档目录（机械硬盘）通过定时任务或合并输出指向持久盘。
```

注意事项：

- **断电会丢失 tmpfs 中的数据**。tmpfs 只适合做"滚动分片缓冲"，合并后的大文件必须及时 `mv` 到持久存储。中国的市电供应通常很稳定，但若不放心，可加一个小型 UPS。
- **size 要量力而行**。tmpfs 占用的是真实内存，过大会挤压 NVR 进程、HLS 直播和浏览器渲染的可用内存。2 GB 对多数 8 GB 主机是合理的起点。
- **v0.9.0 起的分段时长自适应**已经部分缓解了写盘频率：低内存设备（≤2 GB）用 30s 分段，高内存主机（>2 GB）自动用最长 2m 分段，直接把分片数减半。tmpfs 是在此基础上进一步消除碎碎念式 I/O。
- **不采用的方案**（与项目设计约束冲突）：常驻内存的环形缓冲（Ring Buffer）需要恒定占用一大块内存，与"树莓派 3B 仅 1 GB RAM"的兼容目标冲突；增大 muxer 写缓冲会在断电时丢失数百 MB 数据并损坏 MP4 的 moov atom，违反原子写（temp → rename）的崩溃安全原则。因此本项目坚持"小分片 + 异步合并 + tmpfs（部署层可选）"的内存友好方案。

## 更新

Docker 部署的更新方式——手动 `docker compose pull && up -d`、可选的 Watchtower 自动升级与回滚——见[自动升级指南](deployment-autoupdate.md)。特定版本间的破坏性变更迁移，见[升级指南](upgrade-guide.md)。

### 使用安装脚本（推荐）

```bash
sudo ./install.sh --version v0.16.0
```

脚本会自动停止服务、替换二进制文件并重启。配置和录像数据不受影响。

### 手动更新

```bash
sudo systemctl stop mibee-nvr
sudo cp mibee-nvr /usr/local/bin/mibee-nvr
sudo chmod +x /usr/local/bin/mibee-nvr
sudo systemctl start mibee-nvr
```

更新前务必备份配置：

```bash
sudo cp /var/lib/mibee-nvr/mibee-nvr.yaml /var/lib/mibee-nvr/mibee-nvr.yaml.backup
```

## 监控

### 日志

```bash
sudo journalctl -u mibee-nvr -n 100    # 最近 100 行
sudo journalctl -u mibee-nvr -f        # 实时跟踪
sudo journalctl -u mibee-nvr --since "1 hour ago"
```

### 健康检查

```bash
sudo systemctl is-active mibee-nvr
curl -f http://localhost:9090/api/health
```

### 磁盘使用

```bash
df -h /var/lib/mibee-nvr
du -sh /var/lib/mibee-nvr/recordings
```

### Prometheus 指标

指标通过 `/metrics` 端点公开（无需认证）：

```bash
curl http://localhost:9090/metrics
```

## 故障排除

### 服务无法启动

```bash
sudo journalctl -u mibee-nvr -n 50
# 验证配置文件语法
sudo -u nvr /usr/local/bin/mibee-nvr -config /var/lib/mibee-nvr/mibee-nvr.yaml
```

### 摄像头连接失败

```bash
# 测试 RTSP 连接
ffmpeg -rtsp_transport tcp -i "rtsp://admin:pass@192.168.1.100:554/stream" -t 5 -f null -

# 检查网络
ping 192.168.1.100
```

### 端口冲突

```bash
sudo lsof -i :9090
sudo lsof -i :2121
```

### 权限错误

```bash
ls -la /var/lib/mibee-nvr/
sudo -u nvr ls /var/lib/mibee-nvr/
```

### 内存占用过高

将 `segment_duration` 减小到 30 秒。在树莓派 3B 上，建议在服务文件中取消注释 `MemoryMax=512M`。
