# Homebrew 安装（macOS / Linux）

> 适用于 MiBeeNvr v0.16.3+ —— tap：[Mi-Bee-Studio/homebrew-tap](https://github.com/Mi-Bee-Studio/homebrew-tap)

Homebrew 覆盖 macOS 与 Linux 两条安装路径。macOS 上可选命令行二进制（formula）或桌面应用（cask，通用 DMG）；Linux 上只有 formula。

## 添加 tap 并安装

```bash
brew tap Mi-Bee-Studio/tap

# 命令行 / 服务端二进制（macOS arm64+amd64，Linux amd64/arm64/armv7）
brew install mibee-nvr

# macOS 桌面应用（通用 DMG）
brew install --cask mibee-nvr
```

安装后打开 <http://127.0.0.1:9090>，或执行 `mibee-nvr install` 完成托盘助手与开机自启的桌面安装。

## 升级与卸载

```bash
brew upgrade mibee-nvr          # cask: brew upgrade --cask mibee-nvr
brew uninstall mibee-nvr        # cask: brew uninstall --cask mibee-nvr
brew untap Mi-Bee-Studio/tap    # 可选，移除 tap
```

## 说明

- formula 跟随 GitHub Release：tap 会从最新 release 自动重新生成（每日 workflow，或手动 `scripts/update.sh`）。
- 配置与数据存放在 `-config` 指向的位置；桌面安装使用当前用户的应用数据目录（见 [桌面版](desktop.md)）。
- Linux 上的 Homebrew 需要受支持的发行版；原生包请用 [Linux 软件包](install-linux.md)（deb / rpm）。
- NAS / 长期在线场景仍推荐 Docker：[Docker 安装](install-docker.md)。
