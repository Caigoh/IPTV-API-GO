# IPTV-API-GO

纯 Go 重写的独立 IPTV 直播源聚合服务：采集订阅 / 本地源 / 白名单 → 协议与来源偏好过滤 → 测速与清晰度筛选 → 输出 M3U / TXT / EPG，并在**同一个 Go 二进制、同一个容器、同一组端口**里提供 Web 管理面板、播放接口与央视频网关。

> 脱离原 Python 主线独立迭代的新仓库：主服务、面板、调度、央视频全部自研为可复用 Go 模块，不含 Python / Node / ffmpeg / nginx / gunicorn / Flask 等外部运行时；后续上游有好的实现，按本仓库模块结构借鉴重写。

## 特点

- **一个静态二进制、一个端口**：面板、M3U/TXT/EPG、央视频网关全部在同进程 `8080` 上（H68K 映射 `21029:8080`）；央视频统一放在 `/ysp/` 路径下。
- **零第三方依赖**：只用 Go 标准库，直接交叉编译到 H68K（linux/arm64）。
- **配置兼容旧部署**：继续读取 `config.ini` + `user_config.ini`、模板、别名、白名单、订阅、本地源、EPG 等，直接复用旧 `config/` 目录；面板配置项覆盖旧版完整 schema。
- **IPv4 / IPv6 与来源偏好**：支持 `ipv_type`（all/ipv4/ipv6）过滤、`ipv_type_prefer`（ipv4/ipv6/auto 多选）与 `origin_type_prefer`（local/subscribe）分桶排序，`ipv6_support` 可强制按 IPv6 偏好处理。
- **央视频不再盲信白名单**：`whitelist.txt` 中的 `/ysp/<slug>.m3u8`（兼容旧 `:8768/<slug>.m3u8`）会被识别为内置央视频候选，按 `cctv_health_check` 走网关可用性检测（播放列表 + 首片），失败自动剔除；普通白名单保持跳过测速并置顶。
- **面板内嵌**：`web/static` 用 `go:embed` 编进二进制；「央视频」标签页仍在主面板内，展示全部接口地址、当前相关设置与 64 路频道状态，支持单频道实测、复制地址、原始诊断。
- **内存可控**：容器限制 `1.5 CPU / 512 MiB`；央视频分片内存 LRU 缓存默认上限 `32MB`（`cctv_cache_mb` / `CCTV_CACHE_MB` 可调），无分片落盘；输出目录与 `/tmp` 走 tmpfs，不额外磨损 eMMC。容器日志驱动 `none`。

## 架构一览

```
cmd/iptv-go           入口：加载工作目录、启动 App 与单端口 HTTP 服务、优雅退出
internal/config       INI 解析、完整配置项 schema、校验、user_config.ini 写回
internal/cron         5 段 Cron 解析与 Next()（零依赖）
internal/model        频道 / 候选 / 结果 / 运行状态模型
internal/iptype       URL 主机 IPv4/IPv6 分类、DNS 缓存、本机 IPv6 连通性探测
internal/sources      模板、别名/正则、local/whitelist/blacklist、订阅 M3U/TXT 解析
internal/probe        线路探测：HLS 主/子列表、首分片测速、广告过滤、HLS 清晰度
internal/epg          epg.txt → 拉取 XMLTV → 过滤模板频道 → 合并写出 epg.gz
internal/engine       采集 → 央视频可用性检测 → 测速过滤 → 协议/来源偏好排序 → 原子写出
internal/cctv         纯 Go 央视频：cKey 签名、bkliveinfo、64 频道、m3u8 改写、分片代理、
                      内存 LRU 缓存、失败指数退避、/ysp/* 统一路径、面板 Overview/Check/Diag
internal/app          调度器、更新状态机、资源采样、日志、事件、配置保存合并
internal/panel        net/http 面板 API、Cookie 登录、静态 UI、M3U/TXT/EPG 与 /ysp 挂载
web/static            面板前端（内嵌二进制）
docs/                 架构与使用/迁移说明
```

数据流：`模板(user_demo.txt)+别名 → 白名单/本地/订阅/历史候选 → 央视频候选网关预检 → 去重与频道级测速 → 清晰度/速度阈值过滤 → IP 类型/来源偏好分桶排序 → 每频道截断 → 原子写入 output/result.txt 与 result.m3u → 可选重建 epg.gz`。

央视频数据流：`电视请求 /ysp/<slug>.m3u8 → 生成 cKey 调 bkliveinfo 取 1080p 地址（失败按 5/10/20/40 秒退避，不反复刷上游）→ 改写 m3u8 为 /ysp/proxy.ts?=... → 电视请求分片 → 代理上游 CDN + 内存 LRU 缓存`。

## 快速开始

### Docker 部署（H68K 单容器）

仓库根目录 [`docker-compose.h68k.yml`](docker-compose.h68k.yml) 直接复用旧部署的 `config/` 目录，不需要挂载央视频脚本或数据目录：

```bash
cd /mnt/mmcblk1p4/Configs/IPTV-API
PANEL_PASSWORD='你的面板密码' docker compose -f docker-compose.h68k.yml up -d --build
```

默认端口：只需 `21029 -> 8080`，面板、M3U/TXT/EPG 与央视频 `/ysp/*` 全部共用 21029。
容器限制 `cpus: 1.5`、`mem_limit: 512m`、`memswap_limit: 512m`、`pids_limit: 128`，日志驱动 `none`，输出目录 tmpfs。

### 本地构建与测试

```bash
go test ./...
CCTV_LIVE=1 go test ./internal/cctv -run 'TestLive' -v   # 真实请求 bkliveinfo/CDN，需可直连外网
go build -trimpath -o iptv-go ./cmd/iptv-go
PANEL_PASSWORD=你的密码 APP_WORKDIR=/path/to/workdir PORT=8080 ./iptv-go
```

工作目录结构：

```
workdir/
├── config/          # 现有配置与源文件（可直接复用旧部署）
│   ├── config.ini
│   ├── user_config.ini       # 面板保存的覆盖项
│   ├── demo.txt / user_demo.txt
│   ├── alias.txt local.txt subscribe.txt whitelist.txt blacklist.txt epg.txt
└── output/          # result.txt / result.m3u / epg.gz / logs/
```

## 入口与接口（全部同一个端口，以 192.168.2.1:21029 为例）

- 面板：`http://192.168.2.1:21029/`
- M3U：`http://192.168.2.1:21029/m3u`
- TXT：`http://192.168.2.1:21029/txt`
- EPG：`http://192.168.2.1:21029/epg/epg.gz`
- 央视频全频道：`http://192.168.2.1:21029/ysp/all.m3u`
- 央视频单频道：`http://192.168.2.1:21029/ysp/<slug>.m3u8`（如 `http://192.168.2.1:21029/ysp/cctv1.m3u8`）
- 央视频健康 / 诊断：`http://192.168.2.1:21029/ysp/health`、`http://192.168.2.1:21029/ysp/diag`
- 面板央视频 API：`/api/ysp/overview`、`/api/ysp/check?slug=cctv1`、`/api/ysp/diag`

面板顶部标签页（概览、配置、央视频、源与模板、日志、设置）与旧版保持一致；概览「电视播放地址」同时展示央视频全部接口，配置页覆盖旧版完整可调项（含 IPv4/IPv6 过滤与偏好）。接口清单见 [docs/USAGE.md](docs/USAGE.md)。

## 环境变量

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `APP_WORKDIR` | `/iptv-go` | 工作目录，config/output 从这里解析 |
| `CONFIG_DIR` / `OUTPUT_DIR` | `<workdir>/config` / `<workdir>/output` | 可单独覆盖 |
| `PORT` / `HTTP_ADDR` | `8080` / `:端口` | 面板、播放接口与央视频网关共用监听 |
| `PANEL_PASSWORD` | 无（本地兜底 `iptv-go`） | 面板初始密码；面板修改后写入 `config/.panel_password` |
| `CCTV_PUBLIC_URL` | 配置 `public_url` + `/ysp`；未配置时按请求 Host | 展示给播放器的央视频地址前缀 |
| `CCTV_CACHE_MB` | `32`（或配置 `cctv_cache_mb`） | 分片内存 LRU 缓存上限（MB），`0` 关闭缓存 |
| `CCTV_EPG_URL` | 配置 `public_url` + `/epg/epg.gz` | `/ysp/all.m3u` 头部的 `x-tvg-url` |

`CCTV_PORT` 已废弃：央视频网关默认内嵌主进程，不再单独监听 8768。

## 状态与后续

- [x] Go 核心重写、配置兼容、面板 API 兼容、真实配置冒烟
- [x] 央视频纯 Go 重写：bkliveinfo cKey 签名、64 频道、m3u8 代理、分片内存 LRU
- [x] 央视频并回主端口 `/ysp/` 统一路径、概览展示央视频接口、面板央视频页补齐接口与设置展示
- [x] IPv4/IPv6 类型过滤与偏好、来源偏好、快速/全量测速目标、同 Host 共用测速、`sort_by` 三键排序、失败不退化的央视频检测
- [x] 单容器单端口镜像：纯 Go 二进制，移除 Python/Node/ffmpeg 依赖
- [ ] 后续：下载加速/分片预取、更细的可调设置热生效（分片缓存大小等需重启项）

部署切换、回滚步骤见 [docs/USAGE.md](docs/USAGE.md)；给后续 AI 开发者的约束见 [AGENTS.md](AGENTS.md)。

## License

AGPL-3.0-or-later。面板前端静态资源沿用自旧 Caigoh/iptv-api 项目；央视频实现已在本仓库用 Go 重写，不包含任何旧闭源脚本。
