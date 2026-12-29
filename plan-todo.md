# SwarmShaker 实施进度

按原计划的 v1 范围记录。验证以本机回环地址为限，未将测试任务发布到公网。

## 已实现

- [x] Phase 0　确认 Go 1.27.5 可用。锁定的 DHT 版本需要 Go 1.26，模块与容器构建采用该最低版本。
- [x] Phase 1　模块、YAML 默认配置、环境变量覆盖、参数校验。补充 `server.public_port` 表示映射后的外部端口。
- [x] Phase 2　BEP 3 明文握手、BEP 10 扩展协商、BEP 11 双栈 PeX 和 BEP 55 打洞编解码。限制帧长并丢弃分片和请求。
- [x] Phase 3　TCP、uTP、共享或独立 DHT 端口、周期发现、HTTP(S) 与 UDP Tracker、并发及间隔控制。
- [x] Phase 4　地址过滤、网段配额、积分衰减和封禁、SQLite WAL 和 Redis 后端。
- [x] Phase 5　会话、候选队列、拨号、增量 PeX、同群信令路由、生命周期回收、异步持久化和 CLI。
- [x] Phase 6　独立 Prometheus 端口、REST API、Basic/Bearer 鉴权、IP 脱敏和内嵌响应式面板。
- [x] Phase 7　多阶段 Dockerfile、Compose 与 Prometheus 示例、部署和接入文档。

## 已验证

- [x] `go test ./...` 通过。覆盖配置优先级、协议与畸形帧、双栈网段配额、封禁退避、SQLite 重开、UDP 分流、模拟 HTTP/UDP Tracker 和鉴权。
- [x] 本机 TCP 与 uTP 会话完成跨传输 PeX 和双端 connect。覆盖 NoSelf、NotConnected、NoSupport、跨群隔离、目标限流、禁止数据、连接与 Swarm 上限、最长存活时间。
- [x] 无 CGO 构建 Windows amd64 和 Linux amd64。Windows 实机启动、面板、健康接口和 Prometheus 端口检查。修复共享 UDP 退出顺序并确认停止时写回 SQLite。
- [x] 浏览器查看桌面与手机宽度的概览页。Compose 和 Prometheus 示例已按 YAML 解析。

## 后续验证

- [ ] 有 Docker 和 Redis 的环境中启动 Compose，验证 Redis 跨实例封禁同步及 Prometheus 抓取。
- [ ] 在允许公开发现的受控任务上，使用真实客户端和不同 NAT 网络验证 DHT、外部 Tracker 和打洞成功率。
- [ ] 上线前按预计连接规模做持续压力测试，观察堆、goroutine、队列和文件描述符回收。

v2+ 保留加密握手、外部封禁列表、GeoIP/ASN 与 Grafana 模板。
