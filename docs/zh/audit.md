# 操作审计

从 v0.15 起，NVR 会把**写操作**记录到 `audit_log` 表，用于回答「谁在什么时候改了什么」。

## 记录范围

- 所有非 GET/HEAD/OPTIONS 的 API 请求（登录失败也算：401 会落一条 `denied`）；
- 每条记录包含：时间（UTC）、操作者（BasicAuth 用户名；会话请求记为 `session`）、角色（认证用户的真实角色——v0.15 起启用 RBAC）、方法、路径、结果（`success` / `denied` / `error`）、客户端 IP。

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

返回 JSON: `{ "entries": [...], "count": N }`；每条含 `id, ts, source, actor, role, action, target, result, ip, detail`（内存音频条目无 `id`）。

### 音频访问事件

录像 WAV 下载与实时监听会话另记在进程内环形缓冲（最新 200 条），已合并进 `/api/audit` 与 `/api/audit/export.csv`，带 `source: "audio"` 与 `action: "audio:wav"` / `audio:live`；HTTP 审计行带 `source: "http"`。可用 `?source=all|http|audio` 过滤（默认 `all`）；操作者/动作/结果文本过滤仅作用于 HTTP 行。CSV 相应增加 `source` 与 `detail` 两列。

## 写入与保留

- 审计写入是**异步**的：请求只做一次非阻塞入队，绝不因为审计慢而拖慢业务；队列满时丢弃并计数。
- 批量写库（每秒或攒够 64 条），每小时清理一次超过**30 天**的记录。
- 数据库表随 v45 schema 自动创建，升级无需操作。

## 注意

- `role` 记录认证用户的真实角色（v0.15 起启用 RBAC，见[用户与角色](users-roles.md)）；被 RBAC 拦截的写操作以 `result=denied` 落库。
- 审计是「事后追溯」，不是「访问控制」——放行/拦截由 RBAC 中间件在进入 handler 前决定。

## 与「模型决策审计」的区别

部分同类产品（如 OpenNVR）宣传的「审计（audit）」指**模型决策审计**——记录哪次告警由哪个模型权重指纹产生。蜂录的操作审计是另一个维度：**谁在什么时候对 NVR 改了什么配置**（即本文的 `/api/audit`）。两者同名不同物，选型对比时请勿混为一谈。
