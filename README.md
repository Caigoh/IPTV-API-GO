# IPTV-API-GO

纯 Go 重写的 IPTV 直播源聚合服务：采集订阅 / 本地源 / 白名单 → 协议与来源偏好过滤 → 测速与清晰度筛选 → 分档输出 M3U / TXT / EPG，并在**同一个 Go 二进制、同一个容器、同一个端口**里提供 Web 管理面板、播放接口与央视频网关。

> 这是一个独立迭代的 Go 实现：主服务、面板、调度、央视频网关均为原生 Go 模块，不依赖 Python / Node / nginx / gunicorn / Flask 等运行时。配置格式兼容旧版 `IPTV-API` 部署，可直接复用已有 `config/` 目录。

## 特点

- **一个静态二进制、一个端口**：面板、M3U/TXT/EPG、央视频网关全部在同进程 `8080` 上；央视频统一放在 `/ysp/` 路径下。
- **零第三方 Go 依赖**：只用 Go 标准库，便于交叉编译和静态部署。
- **配置兼容旧部署**：读取 `config.ini` + `user_config.ini`、频道模板、别名、白名单、订阅、本地源、EPG 等文件。
- **IPv4 / IPv6 三选一**：`ipv_type` 支持 `all`（自动，IPv4/IPv6 均可）、`ipv4`（仅 IPv4）、`ipv6`（仅 IPv6）；另有 `ipv_type_prefer` 与 `origin_type_prefer` 控制同档结果排序。
- **分档输出**：按分辨率划分超清 / 高清 / 标清，默认不启用分档、原样合并（`off`），可选同频道三档代理线路（`lines`，频道名不变，输出 `/live/<频道>/uhd.m3u8`、`hd.m3u8`、`sd.m3u8` 三档，由本机 `/live/` 代理接管播放列表与分片，不暴露上游直链；每档保存同档位备用源池，分片失败自动在同一档位切换，不跨档降级；某档没有可用线路时用其余最佳线路补齐。该模式保留高清/标清档，不套用最低分辨率下限，仍受最高分辨率与速度阈值限制）、频道名后缀（`suffix`，如 `CCTV-1 [超清]`）或按档分组（`group`，如 `央视·超清`）。测速时同步解析 HLS 主列表的 `BANDWIDTH` 与 `CODECS` 作为码率/编码参考。
- **央视频网关**：`whitelist.txt` 里的 `/ysp/<slug>.m3u8`（兼容旧 `:8768/<slug>.m3u8`）会识别为内置央视频候选；`whitelist_first=True` 时置顶并跳过测速，设为 `False` 时按实测速度与其他线路一起排序。网关提供 64 路频道，26 个央视主频道支持与旧版一致的高码率 TV 设备协议（50fps / 10M 档），其余频道走 bkliveinfo 1080p；对齐原版换台防抖：非 4K 频道切台先立即返回 1080p，停留满 10 秒后再后台预取并升级高码率（`CCTV_ZAP_DEBOUNCE` 可调秒数，设为 `0` 关闭），避免切台卡顿和批量消耗设备 API 配额；支持设备会话心跳、失败自动回退、分片内存 LRU 缓存、keep-alive 连接复用、后台保活刷新 + 边下边播 + 下一分片内存预取；对齐原版 LiveTimeline：切台升级或上游序列重置时对媒体序号做连续化并插入 `#EXT-X-DISCONTINUITY`，1080p 线路轮换时合并 12+ 分片滚动窗口，避免播放器因序号回跳或窗口突变而掉帧、卡顿。
- **面板概览化**：主面板内嵌「央视频」标签页，只展示频道数、异常数、缓存命中率、运行时间、全频道订阅地址、频道状态与诊断事件，不再堆叠大量接口复制卡片。
- **内存可控**：央视频分片缓存默认上限 `32MB`（`cctv_cache_mb` / `CCTV_CACHE_MB` 可调，高码率线路建议 `64`），无分片落盘；输出目录可挂 tmpfs，日志可关闭落盘。设置 `CCTV_HIGH_BITRATE=0` 可关闭主频道高码率设备线路，全部回退 1080p。

## 架构一览

```
cmd/iptv-go           入口：加载工作目录、启动 App 与单端口 HTTP 服务、优雅退出
internal/config       INI 解析、完整配置项 schema、校验、user_config.ini 写回
internal/cron         5 段 Cron 解析与 Next()（零依赖）
internal/model        频道 / 候选 / 结果 / 运行状态模型
internal/iptype       URL 主机 IPv4/IPv6 分类、DNS 缓存、本机 IPv6 连通性探测
internal/sources      模板、别名/正则、local/whitelist/blacklist、订阅 M3U/TXT 解析
internal/probe        线路探测：HLS 主/子列表、首分片测速、广告过滤、清晰度/码率/编码解析
internal/epg          epg.txt → 拉取 XMLTV → 过滤模板频道 → 合并写出 epg.gz
internal/engine       采集 → 央视频可用性检测 → 测速过滤 → 偏好排序 → 分档输出 → 原子写出
internal/cctv         纯 Go 央视频：cKey 签名、bkliveinfo、TV 设备高码率协议（app_start/cloud/heartbeat/live/v1/vdn）、
                      64 频道、m3u8 改写、分片代理、内存 LRU 缓存、失败指数退避、/ysp/* 统一路径、面板 Overview/Check/Diag
internal/certpool     内嵌标准 CA 根证书（x509 fallback roots），最小容器里也能稳定走 HTTPS
internal/app          调度器、更新状态机、资源采样、日志、事件、配置保存合并
internal/panel        net/http 面板 API、Cookie 登录、静态 UI、M3U/TXT/EPG 与 /ysp 挂载
web/static            面板前端（内嵌二进制）
docs/                 架构与使用说明
```

数据流：`模板(user_demo.txt)+别名 → 白名单/本地/订阅/历史候选 → 央视频候选网关预检 → 去重与频道级测速 → 清晰度/速度阈值过滤 → IP 类型/来源偏好分桶排序 → 档位归类（超清/高清/标清）→ 每频道截断 → 原子写入 output/result.txt 与 result.m3u → 可选重建 epg.gz`。

央视频数据流：`播放器请求 /ysp/<slug>.m3u8 → 生成 cKey 调 bkliveinfo 取 1080p 地址 → 拉取并校验播放列表/首分片 → 直连 CDN 返回 403 时自动切换 playbacktime=now-20 的时移线路重试（与原版 ysp-live 一致）→ 改写 m3u8 为 /ysp/proxy.ts?... → 播放器请求分片 → 代理上游 CDN + 内存 LRU 缓存`。

## 快速开始

### Docker 部署（单容器）

仓库根目录 [`docker-compose.yml`](docker-compose.yml) 会复用同目录下的 `config/`：

```bash
mkdir -p config
PANEL_PASSWORD='你的面板密码' docker compose up -d --build
```

默认映射 `8080 -> 8080`，可用 `IPTV_PORT` 改宿主机端口。面板、M3U/TXT/EPG 与央视频 `/ysp/*` 全部共用这一个端口。

### 本地构建与测试

```bash
go test ./...
go build -trimpath -o iptv-go ./cmd/iptv-go
```

交叉编译示例：

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o iptv-go-linux-amd64 ./cmd/iptv-go
```

## 入口与接口（全部同一个端口）

以 `http://<host>:8080` 为例：

- 面板：`http://<host>:8080/`
- M3U：`http://<host>:8080/m3u`
- TXT：`http://<host>:8080/txt`
- EPG：`http://<host>:8080/epg/epg.gz`
- 央视频全频道：`http://<host>:8080/ysp/all.m3u`
- 央视频单频道：`http://<host>:8080/ysp/<slug>.m3u8`（如 `/ysp/cctv1.m3u8`）
- 央视频健康 / 诊断：`http://<host>:8080/ysp/health`、`http://<host>:8080/ysp/diag`

## 分档输出配置

在面板「配置」页或 `user_config.ini` 中设置：

| 配置项 | 默认值 | 说明 |
|---|---|---|
| `output_tier_mode` | `off` | `off` 不启用（原样合并）；`lines` 同频道三档代理线路（`/live/<频道>/uhd|hd|sd.m3u8`，服务端接管 + 同档位自动切换）；`suffix` 输出 `频道名 [超清/高清/标清]`；`group` 按 `原分组·超清/高清/标清` 分组 |
| `tier_uhd_resolution` | `1920x1080` | 超清档最低分辨率 |
| `tier_hd_resolution` | `1280x720` | 高清档最低分辨率，低于该值归为标清 |
| `output_urls_limit` | `10` | 每个档位条目最多保留的线路数 |

每个档位条目只包含同档线路，不会把超清和标清混在同一个条目里让播放器逐个试。

## 配置项

完整配置项由 `GET /api/config` 动态返回，面板按 schema 自动渲染。常用项：

- 更新：`open_update`、`update_mode`（`interval`/`time`/`cron`）、`update_interval`、`update_times`、`update_cron`、`update_startup`
- 测速：`open_speed_test`、`speed_test_mode`（`quick`/`full`）、`open_full_speed_test`、`speed_test_limit`、`performance_mode`、`min_speed`、`min_resolution`、`max_resolution`
- 协议：`ipv_type`（`all`/`ipv4`/`ipv6`）、`ipv_type_prefer`、`origin_type_prefer`
- 输出：`output_urls_limit`、`output_tier_mode`、`tier_uhd_resolution`、`tier_hd_resolution`、`sort_by`、`open_m3u_result`、`open_url_info`
- 央视频：`cctv_cache_mb`、`cctv_health_check`
- 路径：`public_url`、`source_file`、`final_file`、`logo_url`

## 央视频网关

`/ysp/` 全部挂在主端口下，公共访问、不需要面板登录：

- `/ysp/`：网关首页
- `/ysp/all.m3u`：全频道订阅列表
- `/ysp/<slug>.m3u8`：单频道 HLS 播放列表
- `/ysp/proxy.ts?url=...`：分片代理与内存缓存
- `/ysp/health`：健康信息
- `/ysp/diag`：诊断信息

面板「央视频」标签页展示频道数、异常频道、缓存命中率、运行时间、全频道订阅地址、频道状态列表、最近事件与原始诊断。

请求层按原版 `ysp-live` 的行为对齐：`qqlive` 请求头、`Referer: https://live.cctv.cn/`、HLS 播放列表 `Accept`、`UID` 签名头保持原样大小写、跨域重定向自动剥离签名头、IPv4 优先 DNS、HTTP/1.1 有界连接池、分片连接不复用播放列表连接、首分片 403 校验与备用线路回退；二进制内嵌 CA 根证书作为 TLS 兜底，避免最小根文件系统缺少 `ca-certificates` 时直接 TLS 失败。

## 项目引用与致谢

本项目在设计与兼容性上参考了以下项目和公开资料：

- [Guovin/iptv-api](https://github.com/Guovin/iptv-api)：原版 IPTV-API 的配置项命名、频道模板/结果格式（`user_demo.txt`、`result.txt`、`result.m3u`）与更新调度思路参考；本项目为独立纯 Go 重写，不包含其 Python 代码。
- **ysp-live（Gary's Club，v20261203）**：央视频网关的频道目录、cKey 签名、bkliveinfo 取流与代理播放列表思路参考该公开脚本；本项目将其协议逻辑重写为纯 Go 模块（`internal/cctv`），不包含原 Python 脚本。原脚本作者社区：<https://t.me/garysclub>。
- 台标前缀默认值沿用历史配置兼容值，可在 `logo_url` 中替换为任意台标库（如 [fanmingming/live](https://github.com/fanmingming/live) 等公开台标库）。

如果发现遗漏的引用，欢迎提 Issue 补充。

## 路线图

- [x] 单二进制、单端口内嵌面板与央视频网关
- [x] IPv4 / IPv6 / 自动三选一
- [x] 测速并发优化与启动更新期间快照兜底
- [x] 超清 / 高清 / 标清分档输出（三档线路 / 后缀 / 分组三种方案）
- [ ] 服务端流代理 + 内存分片缓冲 + 同档多源热备切换
- [ ] 可选的 ffmpeg 服务端转码组合（统一分辨率/码率/编码/帧率）

## 默认订阅源

`config.example/subscribe.txt` 默认只保留以国内频道为主的 7 个公开社区源，全部使用 GitHub 官方 `raw.githubusercontent.com` 链接，不再使用 jsDelivr 等镜像 CDN，也去掉了港澳台和轮播分类：

- [suxuang/myIPTV](https://github.com/suxuang/myIPTV)
- [best-fan/iptv-sources](https://github.com/best-fan/iptv-sources)
- [vbskycn/iptv](https://github.com/vbskycn/iptv)
- [Kimentanm/aptv](https://github.com/Kimentanm/aptv)
- [bjzhou/iptv-collector](https://github.com/bjzhou/iptv-collector)
- [imDazui/Tvlist-awesome-m3u-m3u8](https://github.com/imDazui/Tvlist-awesome-m3u-m3u8)
- [peterhchina/iptv](https://github.com/peterhchina/iptv)

这些都是第三方社区维护的公开直播源，稳定性由各仓库作者决定；可直接编辑 `config/subscribe.txt` 增删。
