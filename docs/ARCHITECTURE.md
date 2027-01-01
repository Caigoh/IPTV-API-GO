# 架构说明

## 目标

1. **单进程单端口**：面板、输出文件、央视频网关在同一进程内提供，避免多容器/多端口维护成本。
2. **配置兼容旧部署**：读取旧 `config/` 目录（`config.ini`、`user_config.ini`、模板、别名、订阅、白名单等），迁移时不用重写源列表。
3. **可复用模块**：采集、探测、EPG、央视频、面板、调度按 `internal/*` 分包，方便单独测试和替换。
4. **低资源占用**：纯 Go 标准库；输出可写 tmpfs；央视频缓存放内存并有上限；日志可关闭落盘。

## 更新流水线

`internal/engine`：

1. 读取并合并配置、模板、别名。
2. 采集本地源、白名单、订阅源、历史结果；去重后生成频道候选。
3. 白名单中的央视频地址（`/ysp/<slug>.m3u8` 或旧 `:8768/<slug>.m3u8`）转为 `Source="cctv"` 内置候选，更新时调用网关做播放列表/首分片检测；失败剔除，连续失败触发熔断/退避。
4. 普通候选按 `ipv_type` 过滤，按频道并发测速（全局探测信号量限制总并发）；测速同时解析 HLS 主列表的分辨率、`BANDWIDTH` 和 `CODECS`。
5. 按速率、分辨率阈值过滤；按 `ipv_type_prefer` / `origin_type_prefer` 分桶排序；白名单与央视频置顶。
6. 按 `tier_uhd_resolution` / `tier_hd_resolution` 给每条线路标注超清 / 高清 / 标清。
7. 调用 `writeOutputs` 按 `output_tier_mode` 输出 TXT / M3U：
   - `off`：保持原样；
   - `lines`：频道名不变，同一频道最多 3 条代理线路（`/live/<slug>/uhd|hd|sd.m3u8`）。`buildLineBuckets` 按档位分组并保留每档全部候选作为同档备用池；缺档时从最大候选组拆分出不同主线路，且每条线保留完整同档候选池。输出阶段写 `config/.snapshot/live.json`，由 `internal/live` 的 `Manager` 注册到 `/live/`：按请求档位选择/故障切换当前候选，重写 HLS 播放列表、分片、`EXT-X-KEY`/`EXT-X-MAP` 资源地址；分片失败时先刷新当前源播放列表，再顺序尝试同档备用源，不跨档降级，命中 `public_url` 的央视频 `/ysp/` 上游改走 `127.0.0.1` 回环；代理资源 URL 使用 manifest 内的随机密钥做 HMAC 校验，拒绝未签名或篡改的任意上游地址。保留低分辨率档位，不套用 `min_resolution` 下限；
   - `suffix`：按档拆成 `频道名 [超清/高清/标清]`，`tvg-id`/`tvg-name` 保留原频道名，保证 EPG 匹配；
   - `group`：按 `原分组·档位` 建立分组，频道名不变。
8. 原子写入结果与 `config/.snapshot/` 快照；输出文件不存在时 `/m3u`、`/txt` 自动读快照，避免更新期间 404。
9. 可选构建 EPG `output/epg.gz`。

## 央视频网关

`internal/cctv` 提供：

- `catalog.go`：64 路频道目录。
- `ckey.go` / `client.go`：签名与上游 bkliveinfo 请求。
- `playlist.go`：播放列表改写为本地代理分片地址。
- `proxy.go` / `cache.go`：分片代理与内存 LRU 缓存。
- `gateway.go` / `service.go`：频道状态、失败指数退避、统一 `/ysp/` 路由与健康检查。
- `handlers.go`：网关首页、`all.m3u`、单频道 m3u8、health、diag、proxy 等处理。

## 面板

`internal/panel` 使用 `net/http`：Cookie 会话、静态资源内嵌、配置 schema API、文件编辑、日志读取、更新/重启触发、央视频概览/诊断/检测 API。前端位于 `web/static`：`app.js` 负责主面板，`ysp.js` 负责央视频概览，`index.html` 内嵌两个脚本。

## 后续演进

- 服务端流代理：内存分片缓冲、同档位多源热备、分片边界切换。
- 可选转码组合：统一分辨率、码率、编码、帧率后再输出；作为可选方案，默认不开启。
