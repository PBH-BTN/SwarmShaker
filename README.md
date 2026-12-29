# SwarmShaker

轻量的 BitTorrent 信令中继服务。用户手动添加中继地址后，服务从明文握手读取 20 字节的 `info_hash`，在同一 Swarm 内交换 PeX 节点和 BEP 55 打洞信令。默认通过 DHT 和公共 Tracker 发现更多节点。

**首次连接需要允许明文握手。** v1 只支持明文 BEP 3，不支持强制加密。服务仅声明 `ut_pex` 和 `ut_holepunch`，不请求或发送元数据和分片，始终保持阻塞上传、无下载兴趣。对端发来的 `request` 和 `piece` 会被丢弃并计入违规分。

## 启动

使用 Go 1.26 或更新版本。当前锁定的 DHT 依赖要求 Go 1.26。Go 构建不需要 CGO、Node.js 或外置前端资源。

```sh
go build -o swarmshaker ./cmd/swarmshaker
./swarmshaker -config config.example.yml -check-config
./swarmshaker -config config.example.yml
```

Windows PowerShell 可直接运行以下命令。

```powershell
$env:CGO_ENABLED = '0'
go build -o swarmshaker.exe ./cmd/swarmshaker
.\swarmshaker.exe -config config.example.yml -check-config
.\swarmshaker.exe -config config.example.yml
```

不传 `-config` 时自动读取当前工作目录的 `config.yml`，文件不存在则采用内嵌默认值。指定文件找不到或配置有误时会退出。可复制 [示例配置](config.example.yml) 为 `config.yml` 再自行修改。用 Ctrl+C 或 SIGTERM 停止，服务会取消发现任务、关闭会话并写回状态。

## 让客户端加入

1. 在有公网可达地址的机器上部署。默认放行和映射 **51413/TCP 与 51413/UDP**，uTP 与 DHT 共用 UDP 端口。关闭 `server.mux_udp` 后另行放行 `discovery.dht.port`，默认 51414/UDP。若 NAT 外部端口不同，设置 `server.public_port` 并将外部 TCP 和 UDP 同时映射到监听端口。
2. 在客户端里选择一个允许公开发现的任务，允许明文握手并启用 PeX、uTP。在该任务的 Peer 列表中手动添加中继的 `公网IP:端口`。
3. 在 [本机面板](http://127.0.0.1:8080/) 查看 Swarm 和 Peer。默认每 60 秒发送一次有变化的 PeX。客户端发起 rendezvous 时，目标须为同群在线且支持打洞的节点。页面的成功数表示双方的信令已排队，无法证明两台设备最终建立了直连。

默认发现会向公共 DHT 和 Tracker 暴露任务哈希与中继地址。**不要将私有种子交给公共中继**。服务无法从握手判断种子的 private 标志。内部联调可使用以下局部覆盖，关闭外部发现并仅允许本机接入。请勿将本机放行规则直接用于公网部署。

```yaml
server:
  listen_addr: "127.0.0.1"
discovery:
  dht:
    enabled: false
  tracker:
    enabled: false
anti_abuse:
  allow_private_cidrs: ["127.0.0.1/32"]
```

## 配置

环境变量覆盖 YAML，YAML 覆盖内置默认值。环境变量名由 `SWARMSHAKER_` 和大写字段路径组成，点替换成下划线。列表用逗号分隔，时长用 Go 格式，如 `5s`、`15m`、`6h`。示例文件也是构建时嵌入的默认配置，请把部署凭据放在环境变量或独立的 `config.yml` 中。

| YAML 字段 | 环境变量 | 默认值 |
| --- | --- | --- |
| server.port | `SWARMSHAKER_SERVER_PORT` | 51413 |
| server.public_port | `SWARMSHAKER_SERVER_PUBLIC_PORT` | 0，跟随监听端口 |
| server.enable_ipv6 | `SWARMSHAKER_SERVER_ENABLE_IPV6` | false |
| discovery.dht.enabled | `SWARMSHAKER_DISCOVERY_DHT_ENABLED` | true |
| discovery.tracker.default_trackers | `SWARMSHAKER_DISCOVERY_TRACKER_DEFAULT_TRACKERS` | 见示例 |
| limits.max_swarms | `SWARMSHAKER_LIMITS_MAX_SWARMS` | 200 |
| limits.max_connections | `SWARMSHAKER_LIMITS_MAX_CONNECTIONS` | 4096 |
| limits.ip_rate_limit_ipv4_prefix | `SWARMSHAKER_LIMITS_IP_RATE_LIMIT_IPV4_PREFIX` | 28 |
| limits.ip_rate_limit_ipv6_prefix | `SWARMSHAKER_LIMITS_IP_RATE_LIMIT_IPV6_PREFIX` | 56 |
| anti_abuse.infohash_mode | `SWARMSHAKER_ANTI_ABUSE_INFOHASH_MODE` | blacklist |
| storage.driver | `SWARMSHAKER_STORAGE_DRIVER` | sqlite |
| storage.redis.addr | `SWARMSHAKER_STORAGE_REDIS_ADDR` | 127.0.0.1:6379 |
| storage.redis.instance_id | `SWARMSHAKER_STORAGE_REDIS_INSTANCE_ID` | 空，沿用单实例快照键 |
| web.auth.mode | `SWARMSHAKER_WEB_AUTH_MODE` | none |
| web.auth.password | `SWARMSHAKER_WEB_AUTH_PASSWORD` | 空 |
| web.auth.bearer_token | `SWARMSHAKER_WEB_AUTH_BEARER_TOKEN` | 空 |
| metrics.listen_addr | `SWARMSHAKER_METRICS_LISTEN_ADDR` | 127.0.0.1:9100 |

- **准入**　IP 黑名单优先，白名单可豁免动态封禁和部分网段限流。默认聚合 IPv4 /28、IPv6 /56 的连接、创建配额及 30 秒创建冷却。私有地址仍需单独添加至 `allow_private_cidrs`。哈希白名单模式只允许 `infohash_list` 中的 40 位十六进制值。
- **资源**　默认每个 Swarm 最多 100 个 Peer、500 个候选。连续无连接 15 分钟会回收，最长 6 小时；堆内存超过 512 MiB 时优先回收最近最少活动的 Swarm。该值是软限制。PeX 和打洞仅面向已完成协商的同群节点，禁止关闭严格隔离。
- **存储**　默认使用 `./data/swarmshaker.db` 与 SQLite WAL。每 10 秒同步封禁，每 30 秒写入最近快照、累计指标和最近 512 条以内的违规记录，默认保留 24 小时。重启时恢复封禁、统计和历史视图，实时连接需重新建立。面板默认脱敏，持久化的封禁和事件含原始地址，请限制数据目录访问。
- **Redis 多实例**　共享封禁的实例使用相同的 Redis DB 和 `key_prefix`，并给每个实例设置不同且固定的 `instance_id`，如 `relay-a`、`relay-b`。封禁写入 `<prefix>bans`，统计与事件写入 `<prefix>snapshot:<instance_id>`。不填实例名时沿用 `<prefix>snapshot`。使用相同快照键时后写入的实例会覆盖前一个实例的记录。连接表、Swarm 路由和限流器保留在各自进程内。

## Docker Compose

```sh
docker compose -f docker-compose.example.yml up -d --build
docker compose -f docker-compose.example.yml --profile monitoring up -d
```

启用 Redis 时还需切换驱动。示例使用命名卷保存数据，Redis 仅对 Compose 网络开放。启用 `redis` 配置后，Compose 会等待 Redis 健康检查通过再启动中继。示例在 Docker Compose v2.40.3 上验证过。

```sh
SWARMSHAKER_STORAGE_DRIVER=redis docker compose -f docker-compose.example.yml --profile redis --profile monitoring up -d --build
curl -fsS http://127.0.0.1:8080/api/v1/health
curl -fsSG http://127.0.0.1:9090/api/v1/query --data-urlencode 'query=up{job="swarmshaker"}'
```

Compose 默认挂载 `config.example.yml`。部署自定义配置时，把挂载源改成 `./config.yml`，端口变化时同步修改映射。容器以 UID 10001 运行，若改用宿主机数据目录，需为该用户提供写权限。

## 监控

面板默认仅监听 `127.0.0.1:8080`，每 5 秒刷新。对外部署时使用 TLS 反向代理，并将 `web.auth.mode` 设为 `basic` 或 `bearer`，同时设置对应凭据。Bearer 模式允许匿名下载登录页面和静态资源，所有 API 都需令牌。Peer IP 默认脱敏，但 Swarm 哈希仍完整展示。

| GET 路径 | 内容 |
| --- | --- |
| `/api/v1/health` | 服务存活状态 |
| `/api/v1/overview` | 连接、配额、发现与累计指标 |
| `/api/v1/previous` | 上次运行保存的快照 |
| `/api/v1/swarms` | 活跃 Swarm 列表 |
| `/api/v1/swarms/{info_hash}` | Swarm 详情与已连接 Peer |
| `/api/v1/abuse/bans` | 生效封禁，at 为到期时间 |
| `/api/v1/abuse/events` | 近期违规，at 为发生时间 |

[Prometheus 指标](http://127.0.0.1:9100/metrics) 使用独立端口且不继承面板鉴权。默认不附加哈希标签。指标以 `swarmshaker_` 开头，包含 Swarm、连接、打洞、PeX、DHT、Tracker、封禁、数据丢弃和存储错误，以及标准 Go 和进程指标。Compose 的 monitoring 配置额外提供 [Prometheus](http://127.0.0.1:9090/)。

## 开发

```sh
go test ./...
```

默认测试使用本机 TCP、uTP、模拟 Tracker 和临时 SQLite 数据库，关闭公共 DHT 引导。可另用专用测试 Redis 验证快照隔离和封禁同步。该测试使用随机前缀，结束时清理自己的键。

```sh
SWARMSHAKER_TEST_REDIS_ADDR=127.0.0.1:6379 go test -count=1 -run '^TestRedisInstances$' ./internal/store
```

实现范围和联调结果见 [进度清单](plan-todo.md)。
