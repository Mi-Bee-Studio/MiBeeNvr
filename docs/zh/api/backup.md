> **配置 + 元数据备份包：** `GET /api/backup` 流式导出事务一致的 `.tar.gz`（默认脱敏；`?include_secrets=1` 含完整配置），`POST /api/backup/restore` 暂存恢复，`GET /api/backup/schedule`（仅管理员）查看可选 `backup_schedule` 状态。详见[备份与恢复](../backup-restore.md)。

# 备份 API

## 创建备份

**端点：** `POST /api/backup`

创建数据库的备份。

**请求：**
```bash
curl -u username:password \
  -X POST \
  "http://localhost:9090/api/backup"
```

**响应：**
```json
{
  "status": "created",
  "file": "nvr-backup-20240101-123456.db"
}
```

## 列出备份

**端点：** `GET /api/backups`

列出可用的备份文件。

**请求：**
```bash
curl -u username:password \
  "http://localhost:9090/api/backups"
```

**响应：**
```json
["nvr-backup-20240101-123456.db", "nvr-backup-20240102-091234.db"]
```
