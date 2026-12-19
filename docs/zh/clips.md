# 片段剪辑与分享短链

回放页的「剪辑分享」把一段录像切成小 MP4 并生成**免登录**短链，适合把门口 20 秒、车库 3 分钟直接发给别人。

## 能力

- **纯 Go 重封装**（复用 merge/mediaprobe 的样本表），不调用 FFmpeg、不重新编码；
- 支持 H.264 / H.265；MJPEG/AVI 会明确拒绝（提示分段导出）；
- **关键帧对齐**：起点不在 IDR 时自动向前吸附到最近关键帧（响应里 `actual_start_ms` 体现真实起点），避免播放器黑屏；
- 播放页时间轴支持直接框选：点「框选片段」后在时间轴拖动选定墙钟区间，再点「用选中区间生成」即可（无需先进弹窗）；日尺度下一像素约 1 分钟，需要更短片段时可在弹窗内用标尺微调；
- 支持**跨录像区间**（按墙上时间）：`{"camera_id":"…","start_at":"2026-12-02T10:00:03Z","end_at":"…"}`，复用 VOD 分片计划逐段裁剪后拼接；段间空缺按实际录像跳过；单次范围上限 10 分钟；
- 输出落在 `<数据目录>/clips/`，默认 24 小时自动清理；token 与片段解耦，可设有效期与下载次数。

## API

```bash
# 1) 创建（异步，202）
curl -u admin:密码 -X POST http://<NVR>:9090/api/clips -H 'Content-Type: application/json' \
  -d '{"recording_id":"<id>","start_ms":10000,"end_ms":40000}'
# → {"clip_id":"clip-…","status":"pending"}

# 2) 查询
curl -u admin:密码 http://<NVR>:9090/api/clips/<clip_id>

# 3) 生成分享链接（ttl_seconds 可选，max_downloads=0 表示不限）
curl -u admin:密码 -X POST http://<NVR>:9090/api/clips/<clip_id>/share \
  -H 'Content-Type: application/json' -d '{"ttl_seconds":86400,"max_downloads":0}'
# → {"url":"/c/<token>","expires_at":"…"}
```

- `GET /c/<token>` → 302 到下载地址（浏览器直接播放/下载，无需登录）；
- `GET /api/clips/download?token=…` 支持 Range；token 过期、超下载次数、已删除 → **410**；
- token 为 128-bit 随机值，URL 不含真实录像 ID。

## 已知边界

- 分享弹窗支持**时间轴拖选区间**（起止手柄 + 高亮），数字输入保留用于精确/无障碍操作；
- 剪接点音频按样本时间对齐，个别 G.711 相机可能有 <0.5s 的接缝；
- 视频参数集（SPS/PPS）变化时，clip 取源文件首段参数集；同段内参数集变化会被 merge 拒绝并返回错误；
- 分享链接是**公开面**：默认只给 24h，敏感片段请设置 `ttl_seconds` 与 `max_downloads`。
- 分享对话框可把链接渲染成**二维码**——面对面分享：对方手机扫码即看，无需装任何 App。

### 跨录像（按时间）

```bash
curl -u admin:密码 -X POST http://<NVR>:9090/api/clips -H 'Content-Type: application/json' \
  -d '{"camera_id":"<cam>","start_at":"2026-12-02T10:00:03Z","end_at":"2026-12-02T10:00:43Z"}'
```

返回同样的 `{clip_id,status}`；只有首段从关键帧对齐开始，后续段整段拼接，编码/参数集不一致会明确报错。
