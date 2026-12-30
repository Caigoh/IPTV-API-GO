# AGENTS.md

本仓库是独立迭代的纯 Go 版 IPTV 服务（`IPTV-API-GO`，Go module `github.com/Caigoh/IPTV-API-GO`）：主服务、Web 面板、EPG/M3U 输出、央视频网关全部在**同一个 Go 二进制、同一个容器、同一个 HTTP 端口**里。接手前先读本文件、`README.md`、`docs/ARCHITECTURE.md`、`docs/USAGE.md`。

## 硬约束

- **纯 Go、单进程、单端口**：不要引入 Python / Node / ffmpeg / nginx / gunicorn / Flask；不要把央视频拆回独立端口或独立容器；统一由主 mux 挂载 `/ysp/`（`http.StripPrefix("/ysp", a.CCTV.Handler())`）。
- **模块拆分、可复用**：按功能放 `internal/<domain>`，单个 `.go` 文件尽量 <300 行、单函数 <80 行；新能力优先做成可复用包/方法（例如 `cctv.Gateway` 可独立 `http.Handler`，`iptype`、`sources`、`probe`、`epg` 均不依赖 `app`）。
- **零第三方依赖**：只用 Go 标准库，便于交叉编译到 H68K（arm64）。
- **配置兼容且不丢键**：读取 `config.ini` + `user_config.ini`，配置键名与旧部署一致；新增面板可编辑项必须加入 `internal/config/config.go` 的 `Defs` 并补校验；`ApplyConfig` 必须合并现有全部配置值后写回，不能丢掉旧配置中未在面板展示的键。
- **协议偏好语义**：`ipv_type=all|ipv4|ipv6` 按 URL host 分类过滤；`ipv_type_prefer` 支持 `ipv4,ipv6,auto` 分桶排序并丢弃不在偏好中的普通候选；`origin_type_prefer`（`local,subscribe`）分桶；白名单与央视频内置候选始终置顶，不参与过滤。
- **央视频白名单不是免检通道**：白名单里 `/ysp/<slug>.m3u8` 或旧 `:8768/<slug>.m3u8` 必须被识别为内置 `cctv` 候选，经 `cctv_health_check`（网关播放列表 + 首分片实测）可用才保留；连续失败 3 次触发本次更新熔断，避免刷爆 CDN 风控。
- **央视频 403 退避**：`getPlaylist` 失败必须按 5/10/20/40 秒指数退避，退避期内不再打上游；不要在拉播放列表前额外探测首分片（会多消耗一次 CDN 请求并加重风控）。
- **秘密不入库**：密码只通过环境变量或 `config/.panel_password`、`config/.session_secret` 存在（均已 `.gitignore`）；不要提交真实 `user_config.ini`、compose 明文密码、订阅/白名单里的私密地址。
- **不改另一条线**：电视端应用/`mytv-hybrid` 仓库不在本仓库职责内；央视频控制页留在主面板「央视频」标签页，不单独开控制页或容器。
- **部署边界**：仓库只负责源码、镜像构建文件与 Release；未经用户明确要求，不要自动替换路由器 `/mnt/mmcblk1p4/Configs/IPTV-API` 上正在运行的容器（用户已要求部署时按 `docs/USAGE.md` 步骤执行并保留回滚）。路由器 SSH 用 `lzdav2-router` 别名，执行前 `unset http_proxy https_proxy HTTP_PROXY HTTPS_PROXY all_proxy ALL_PROXY`。

## 常用命令

```bash
gofmt -w cmd internal web
go vet ./...
go test ./...
CCTV_LIVE=1 go test ./internal/cctv -run 'TestLive' -v   # 真实请求 bkliveinfo/CDN，需可直连外网
go build -trimpath -o iptv-go ./cmd/iptv-go
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o iptv-go-linux-arm64 ./cmd/iptv-go
```

本地冒烟（复用一份旧配置目录即可）：

```bash
PANEL_PASSWORD=test HTTP_ADDR=127.0.0.1:39001 APP_WORKDIR=/tmp/iptv-go-smoke ./iptv-go
# 另一个终端，本机 curl 要加 --noproxy '*'
curl --noproxy '*' -c /tmp/cj -H 'Content-Type: application/json' -d '{"password":"test"}' http://127.0.0.1:39001/api/login
curl --noproxy '*' -b /tmp/cj http://127.0.0.1:39001/api/state
curl --noproxy '*' -b /tmp/cj 'http://127.0.0.1:39001/api/ysp/overview'
curl --noproxy '*' -b /tmp/cj 'http://127.0.0.1:39001/api/ysp/check?slug=cctv1'
curl --noproxy '*' http://127.0.0.1:39001/ysp/health
```

## 代码地图

- `internal/config/config.go`：INI 解析、完整 `Defs` schema、校验、`ParseList`、`CCTVBase()`、写 `user_config.ini`
- `internal/cron/cron.go`：5 段 Cron
- `internal/iptype/iptype.go`：host 的 IPv4/IPv6 分类与缓存、IPv6 连通性探测、偏好展开
- `internal/sources/sources.go`：模板/别名/本地/白名单/订阅/M3U/TXT 解析
- `internal/probe/probe.go`：HLS 探测、首分片测速、广告过滤、HLS RESOLUTION 清晰度检测
- `internal/epg/epg.go`：XMLTV 拉取过滤合并
- `internal/engine/{engine,collect,test,settings,output,cctv}.go`：更新流水线；`cctv.go` 识别央视频白名单 URL
- `internal/cctv/`：央视频纯 Go 实现
  - `ckey.go`：cKey/guid/flowId 签名生成
  - `client.go`：bkliveinfo 请求与响应解析
  - `catalog.go`：64 路频道目录
  - `gateway.go`：网关结构、路由前缀、刷新与失败指数退避
  - `playlist.go`：上游 m3u8 拉取、选最高清晰度、地址改写、分片请求头记忆
  - `handlers.go`：`/all.m3u` `/health` `/diag` `/<slug>.m3u8`（挂载在 `/ysp/` 下）
  - `proxy.go`：`/proxy.ts` 分片代理与 Range 处理、备用 CDN 轮换
  - `cache.go`：有上限的内存 LRU 分片缓存
  - `service.go`：内嵌生命周期、`Overview` / `DiagRaw` / 进程内 `Check`、`CheckLite`
- `internal/app/{app,schedule,resources,state,result}.go`：状态机、调度、资源、日志、结果扫描
- `internal/panel/{server,auth}.go`：HTTP 路由（含 `/ysp/` 公共挂载）、API、Cookie 登录
- `web/static/`：面板前端（内嵌）
- `web/assets.go`：`go:embed`

## 当前状态与待办

- 已实现：旧配置全量 schema、IPv4/IPv6/来源偏好、快测/全测目标与同 Host 共用测速、TXT/M3U/EPG 输出、Cron/time/interval 调度、面板登录与 API、央视频纯 Go 网关（bkliveinfo 1080p、64 频道、分片内存缓存、统一 `/ysp/`、失败退避）、央视频白名单可用性检测与熔断、资源采样、单测。
- 已知限制：没有下载加速/并行预取；测速对不响应 Range 的流会读到 1MB 或超时；清晰度只从 HLS `RESOLUTION` 属性获取，直连媒体列表未知时按“不淘汰”放行；`cctv_cache_mb` 修改后需重启容器生效。
- 后续优先：按用户实际反馈修播放/测速问题；参考上游好实现时按本仓库模块重写，不引入非 Go 运行时；保持面板 UI 多端可用、按钮可点。

## 回归检查清单

1. `go test ./...` 全绿；`CCTV_LIVE=1 go test ./internal/cctv -run TestLive -v` 通过（bkliveinfo 签名、播放列表、分片代理、缓存命中、health/diag）。
2. 用旧配置目录启动，`/api/state` 返回 `version`、`result`、`runtime`、`links`（含 `cctv_m3u`/`cctv_playlist`/`cctv_health`/`cctv_diag`）；`/api/ysp/overview` 的 `public_base` 以 `/ysp` 结尾且包含 `endpoints`、`settings`、64 路频道。
3. `/m3u` 第一行 `#EXTM3U x-tvg-url="..."`，白名单/央视频可用线路排在各频道最前；配置 `ipv_type=ipv4` 或 `ipv_type_prefer=ipv4` 时普通候选不含 IPv6 主机。
4. `/ysp/`、`/ysp/health`、`/ysp/all.m3u`、`/ysp/cctv1.m3u8`、`/ysp/proxy.ts` 均在主端口可访问；容器不再监听 8768。
5. 央视频上游 403 时 `/api/ysp/check` 返回失败且 `getPlaylist` 退避期内不重复打上游；更新时央视频候选被剔除并记录日志，连续 3 次失败熔断剩余检测。
6. `Dockerfile` 运行阶段只能是纯 Go 二进制 + CA 证书/时区，不能出现 Python/Node/ffmpeg；compose 只映射 `21029:8080`。
