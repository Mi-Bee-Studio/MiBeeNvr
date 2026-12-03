# 备份与恢复（配置 + 元数据数据库）

备份包包含**配置**与**录像索引数据库**，**不包含录像文件本身**。它用于迁移硬件、换盘、重装系统，以及出错前的保底快照。

## 导出

### Web API

登录后访问：

```bash
curl -u admin:你的密码 http://<NVR地址>:9090/api/backup -o mibee-nvr-backup.tar.gz
```

- 数据库用 `VACUUM INTO» 生成**事务一致**快照（WAL 中未 checkpoint 的数据也会包含），无需停服务。
- 默认**脱敏**：密码、token、API key、P2P 凭据替换为 `REDACTED»。需要迁移完整配置时加 `?include_secrets=1»（仅在你信任保存位置时使用）。
- 包内：`manifest.json»（版本、schema、时间、录像根路径、逐文件 SHA-256）、`mibee-nvr.yaml»、`mibee-nvr.db»。

### 命令行

```bash
mibee-nvr backup --config /mnt/data/nvr/mibee-nvr.yaml --out /tmp/nvr-backup.tar.gz
```

加 `--include-secrets» 保留完整配置。

## 恢复

### Web API

```bash
curl -u admin:你的密码 -F backup=@nvr-backup.tar.gz http://<NVR地址>:9090/api/backup/restore
```

返回 `restart_required: true» 与包内 manifest。**恢复不会在运行中替换数据库**：文件以 `*.restore-pending» 暂存，下次启动时由服务自动安装，避免半写或 WAL 错配。

### 命令行（需先停服务）

```bash
sudo systemctl stop mibee-nvr
mibee-nvr restore --config /mnt/data/nvr/mibee-nvr.yaml --from /tmp/nvr-backup.tar.gz --yes
sudo systemctl start mibee-nvr
```

缺少 `--yes» 会直接拒绝执行，防止误触。

## 校验与回滚

恢复前会检查：

1. `manifest.schema» 必须匹配；
2. 数据库 schema 版本不得高于当前程序；
3. 逐文件 SHA-256；
4. SQLite `PRAGMA integrity_check»。

通过后，当前配置与数据库会先快照到 `<数据目录>/backup/pre-restore-<时间>/»，再暂存新文件。恢复被中断或校验失败时，现有数据不受影响。

## 注意事项

- **录像文件不在包里**。恢复后若录像根路径变化，旧索引指向的文件可能不存在；请在新机器上保持相同挂载路径，或自行迁移录像后使用 `repair» 相关命令。
- 脱敏导出的配置里凭据是 `REDACTED»，恢复后需要重新填写密码/密钥（这是有意的安全设计）。
- 自定义 `storage.db_path» 的安装，启动时的暂存安装逻辑按数据目录下的默认数据库路径工作；这类安装建议用命令行 `restore»（它会读取配置里的 `db_path»）。
- 既有的 `POST /api/backup» 仍是在服务器本地生成一份数据库文件（配合 `GET /api/backups» 列表）；本页描述的 `GET /api/backup» 是可下载、可跨机迁移的完整包。
