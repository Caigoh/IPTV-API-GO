# 使用说明

## 快速运行

```bash
go test ./...
go build -trimpath -o iptv-go ./cmd/iptv-go
APP_WORKDIR=./workspace PANEL_PASSWORD='你的面板密码' PORT=8080 ./iptv-go
```

`APP_WORKDIR` 下需要 `config/` 目录，包含 `config.ini`（可选）、`user_config.ini`（可选）、`user_demo.txt`、`subscribe.txt`、`whitelist.txt`、`local.txt`、`blacklist.txt`、`alias.txt`、`epg.txt` 等。没有 `config.ini` 时使用内置默认值。

## Docker

```bash
mkdir -p config
PANEL_PASSWORD='你的面板密码' docker compose up -d --build
```

默认端口 `8080`，可用 `IPTV_PORT` 覆盖。配置持久化到 `./config`，输出目录和 `/tmp` 使用 tmpfs，容器日志关闭落盘。

## 关键配置

- **接口协议类型** `ipv_type`：`all` 自动（IPv4/IPv6 均可）、`ipv4` 仅 IPv4、`ipv6` 仅 IPv6。
- **协议偏好** `ipv_type_prefer`：结果为多选，可填 `ipv4,ipv6,auto`。
- **来源偏好** `origin_type_prefer`：`local,subscribe` 排序。
- **测速**：`open_speed_test`、`speed_test_mode`、`open_full_speed_test`、`speed_test_limit`、`min_speed`、`min_resolution`、`max_resolution`。
- **分档输出**：
  - `output_tier_mode=off`：保持旧版行为，频道所有线路合并输出。
  - `output_tier_mode=lines`：频道名不变，同一频道最多 3 条线路，地址分别是 `<public_url>/live/<频道>/uhd.m3u8`、`hd.m3u8`、`sd.m3u8`。所有线路由本机 `/live/` 代理接管：重写 HLS 播放列表与分片地址，不暴露上游原始链接；每档维护独立备用源池，播放列表或分片失败时只在本档位内切换并更新当前源，默认严格同档切换、不自动降级。有明确分辨率或 URL 提示时按真实档位取线；没有分辨率元数据的源（很多 IPTV 源不写 RESOLUTION）会按测速顺序拆成三档线路，每档共用同源候选池，不能保证其真实物理分辨率。某档没有可用线路时用其余最佳线路补齐。为避免被全局最低分辨率过滤后只剩超清一档，该模式不套用 `min_resolution` 下限，但仍遵守 `max_resolution` 与速度阈值。
  - `output_tier_mode=suffix`：每个频道按档位拆成 `CCTV-1 [超清]`、`CCTV-1 [高清]`、`CCTV-1 [标清]`，每个条目只含同档线路。
  - `output_tier_mode=group`：按 `原分组·超清`、`原分组·高清`、`原分组·标清` 分组输出，频道名不变，适合需要保持频道名一致与 EPG 匹配的播放器。
  - `tier_uhd_resolution` 默认 `1920x1080`，`tier_hd_resolution` 默认 `1280x720`；低于高清档阈值的归为标清。

## 面板

- 概览：运行状态、结果统计、入口地址、最近事件。
- 配置：动态渲染全部配置项，保存后自动重载并触发更新。
- 央视频：网关统计、全频道订阅地址、频道状态、单频道检测、最近事件、原始诊断。
- 源与模板：在线编辑频道模板、订阅源、本地源、白名单、黑名单、EPG 源、频道别名。
- 日志：查看更新日志、测速日志、结果日志、未匹配日志（`/api/logs?name=log|speed|result|unmatch`）。

## 接口

- `GET /m3u`、`GET /txt`、`GET /content`、`GET /epg/epg.gz`
- 央视频：`GET /ysp/`、`/ysp/all.m3u`、`/ysp/<slug>.m3u8`、`/ysp/health`、`/ysp/diag`、`/ysp/proxy.ts`
- 线路代理接口（公开，无需登录；仅 `lines` 模式输出使用）：`GET /live/<频道slug>/<uhd|hd|sd>.m3u8` 返回重写后的 HLS 播放列表；播放列表中的分片和加密/初始化资源会改写为 `/live/seg?...` 与 `/live/res?...`；上游候选池和签名密钥保存在 `config/.snapshot/live.json`；分片/资源 URL 带 HMAC 签名，不能改写成任意地址，避免公开代理被当作 SSRF 入口。
- 面板 API（需登录 Cookie）：`POST /api/login`、`GET /api/session`、`GET /api/state`、`GET|POST /api/config`、`POST /api/config/reset`、`GET /api/files`、`GET|POST /api/file`、`GET /api/logs?name=...&lines=...`、`POST /api/update`、`POST /api/restart`、`POST /api/password`、`GET /api/ysp/overview`、`GET /api/ysp/diag`、`GET /api/ysp/check?slug=...`

## 故障排查

- **面板空白或登录入口不显示**：浏览器强制刷新（`Cache-Control: no-store` 已设置），再查看 `/static/app.js`、`/static/ysp.js` 是否 200。
- **央视频标签页一直显示读取中**：先确认 `/api/ysp/overview` 登录后能正常返回，并检查浏览器控制台 JS 报错；当前版本已对可选 DOM 做空值保护。
- **启动更新期间 `/m3u` 404**：当前版本在 `config/.snapshot/` 保留上次结果快照，输出文件不存在时自动回退。
- **IPv6 线路不出现**：确认 `ipv_type` 为 `all` 或 `ipv6`，源站提供 AAAA 或 IPv6 字面量地址。
- **央视频上游返回 403**：属于出口被上游风控，程序会退避并跳过本次剩余检测，普通订阅源会继续兜底。
