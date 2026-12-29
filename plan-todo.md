# SwarmShaker 实施进度

按原计划的 v1 范围记录。本地测试和 Linux 联调已完成。公网发现仅使用独立生成的测试任务，不使用实际用户种子。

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
- [x] 浏览器查看桌面与手机宽度的概览页。

## Linux 联调记录（2026-12-29）

环境为 Ubuntu 24.04 amd64、2 vCPU、约 3.8 GiB 内存。使用 Docker 29.1.3、Compose 2.40.3 从源码构建镜像，中继以 UID 10001 运行。管理端口只映射到宿主机回环地址。

- [x] **Docker 与 SQLite**　仅启动默认服务，健康接口返回 `ok`。命名卷中生成数据库和 WAL 文件，重启容器后能读回上次快照。
- [x] **Redis 7.4.12**　两个中继共用封禁表，分别使用 `alpha`、`beta` 快照。测试将同步间隔缩短至 1 秒、封禁时间缩短至 45 秒。第一个实例丢弃 2 条 request 和 2 条 piece，第二个实例在约 1.42 秒后同步封禁并拒绝连接。停止两个中继并重启 Redis 后，AOF 恢复了共享封禁和两份独立快照。封禁到期后 Redis 清除了记录，客户端可重新连接。
- [x] **Prometheus 3.5.0**　实际查询 `up{job="swarmshaker"}` 得到 1，生效封禁为 1，丢弃数据消息总数为 4，与 API 和输入一致。
- [x] **DHT**　首轮遍历结束后，独立查询未命中。配置中继公网 IP 并为查询端补充引导节点后，独立 libtorrent 客户端在公共 DHT 中查到了测试哈希对应的完整 IP 与端口。仅凭遍历结束不能证明发布成功。
- [x] **Tracker**　默认六个地址中，OpenTrackr 的 HTTP 与 UDP、open.demonii.com 和 explodie.org 的 UDP 上报成功。`udp://open.stealth.si:80` 和 `udp://tracker.torrent.eu.org:451` 在测试环境中未成功，另经 SOCKS5 复核连接请求仍超时。保留默认列表和失败退避。
- [x] **双 NAT 打洞**　两个 libtorrent 2.0.10 客户端分别连接到独立的 Linux 网络命名空间和 NAT 网关。双向 PeX 可直接连通，单独统计需要 BEP 55 的场景。关闭接收方的 PeX，并在两侧网关分别施加 12 ms 和 32 ms 出站延迟。最终镜像中的程序连续 3 轮均完成 rendezvous、双端 connect 和 uTP 直连，发起端标记为 `holepunched`，双方分片上传和下载均为零。中继没有再回拨自己的地址。这个小样本只代表受控拓扑，不能推算公网成功率。
- [x] **连接压测**　41 个 Swarm 共 4,096 条 TCP 会话，入站、出站各 2,048 条。仅为测试网关放宽网段配额，关闭外部发现，空闲回收设为 10 秒。满载约 183 秒，额外连接被拒绝。738 个打洞请求对应的 1,476 个 connect 全部送达。

| 采样阶段 | Go 堆 (MiB) | goroutine | 打开文件描述符 |
| --- | ---: | ---: | ---: |
| 启动 | 1.47 | 13 | 12 |
| 满载峰值 | 214.04 | 8,287 | 4,108 |
| 全部断开、空闲回收并完成 GC | 5.01 | 13 | 12 |

本轮未观察到连接、goroutine 或文件描述符残留。进程 RSS 峰值约 198 MiB，Go 堆回收后 RSS 逐步降至约 37 MiB。压测覆盖单机短时满载，未模拟长周期生产流量。

v2+ 保留加密握手、外部封禁列表、GeoIP/ASN 与 Grafana 模板。
