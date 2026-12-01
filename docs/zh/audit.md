# 操作审计

从 v0.15 起，NVR 会把**写操作**记录到 `audit_log` 表，用于回答「谁在什么时候改了什么」。

## 记录范围

- 所有非 GET/HEAD/OPTIONS 的 API 请求（登录失败也算：401 会落一条 `denied`）；
- 每条记录包含：时间（UTC）、操作者（BasicAuth 用户名；会话请求记为 `session`）、角色（当前统一 `admin`，角色模型上线后按真实角色）、方法、路径、结果（`success` / `denied` / `error`）、客户端 IP。

**不记录**：请求体、查询字符串（避免 `?token=` 泄漏）、响应体。

## 查看

「管理员」登录后：

```bash
# 最近 100 条
curl -u admin:密码 'http://<NVR地址>:9090/api/audit?limit=100'

# 按人/动作/时间过滤（RFC3339）
curl -u admin:密码 'http://<NVR地址>:9090/api/audit?actor=family&action=DELETE&from=2026-12-01T00:00:00Z'

# CSV 导出
curl -u admin:密码 -o audit.csv 'http://<NVR地址>:9090/api/audit/export.csv?limit=5000'
```

返回 JSON: `{ "entries": [...], "count": N }»；每条含 `id, ts, actor, role, action, target, result, ip, detail»。

## 写入与保留

- 审计写入是**异步**的：请求只做一次非阻塞入队，绝不因为审计慢而拖慢业务；队列满时丢弃并计数。
- 批量写库（每秒或攒够 64 条），每小时清理一次超过**30 天**的记录。
- 数据库表随 v45 schema 自动创建，升级无需操作。

## 注意

- 目前还没有多用户与角色（#1223 的后续部分），因此 `role» 一律为 `admin»；届时会按真实角色记录。
- 审计是「事后追溯」，不是「访问控制」——权限拦截由后续的 RBAC 中间件负责。
