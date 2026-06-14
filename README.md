# demodel — 去中心化 AI 节点 (MVP)

把本机 Ollama 的推理能力(如 `gemma4:12b`)接入一个 **无中心服务器** 的 P2P 网络。
每个节点既是**算力提供者**,又是**接入网关**;封掉任意节点,网络照常运转。

这是"让 AI 模型成为不可封禁的存在 + P2P 分享 AI 能力"的最小骨架。

> 📖 **手把手部署和使用,请看 [docs/DEPLOY.md](docs/DEPLOY.md)**(含组网、跨公网、排错、安全)。

## 架构

```
客户端 --HTTP--> 任意节点(网关) --路由--> 最空闲的节点 --> 本地 Ollama(gemma4) --> 返回
                      |                                  ^
                      +--- libp2p P2P 网络(发现/心跳/转发)--+
```

- **Ollama Client** (`internal/ollama`):调本机 `:11434` 出推理结果
- **P2P Node** (`internal/p2p`):libp2p host + mDNS 发现 + PubSub 心跳 + 在线注册表 + 节点间推理转发
- **Gateway** (`internal/gateway`):对外 HTTP 接口,按负载把请求路由到本地或远程节点

## 运行

前提:本机已装 Ollama 并拉好模型(`ollama list` 能看到 `gemma4:12b`)。

```bash
go build -o demodel .

# 启动第一个节点(bootstrap),记下日志里打印的「可接入地址」
./demodel -http :8080

# 启动第二个节点,用上一步的地址组网
./demodel -http :8081 -peer /ip4/127.0.0.1/tcp/<端口>/p2p/<节点ID>
```

> 同一局域网内,理论上 mDNS 会自动发现,无需 `-peer`;若所在网络禁用了多播(如部分 macOS),用 `-peer` 显式指定 bootstrap 节点即可。

## 调用

```bash
# 提问(网关会自动选最空闲的节点处理)
curl -X POST http://localhost:8080/chat \
  -H 'Content-Type: application/json' \
  -d '{"prompt":"用一句话解释什么是P2P网络"}'
# 返回 {"response":"...", "served_by":"local 或 远程节点ID"}

# 查看当前在线邻居
curl http://localhost:8080/peers
```

`served_by` 字段能直观看到这次请求是本地算的还是被转发到了别的节点。

## 安全模式:可信小圈子(推荐)

默认配置已做安全收敛:**网关只绑 `127.0.0.1`、UPnP 关闭、推理有并发上限**。
要和朋友组一个外人进不来的私有网络,加 `-swarm-key`:

```bash
# 第一台:不存在则自动生成一把 swarm.key(门禁卡)
./demodel -swarm-key ./swarm.key
# 把 swarm.key 安全地拷给朋友(U盘/加密信道,别走明文)

# 朋友那台:用同一把钥匙 + 你的地址入网
./demodel -swarm-key ./swarm.key -peer /ip4/<你的IP>/tcp/<端口>/p2p/<你的节点ID>
```

**安全保证(已实测):**

| 防护 | 效果 |
|------|------|
| PSK 私有网络 | 没有 `swarm.key` 的节点**握手直接失败**,既看不到也连不上你的圈子 |
| 网关绑 `127.0.0.1` | 局域网/外部**无法**调用你的模型;要对外才显式 `-http 0.0.0.0:8080` |
| 并发上限 | 超过 `-max-concurrent`(默认4)的请求返回 503,防止被刷爆 GPU |
| UPnP 默认关 | 不偷偷在路由器上开端口;需要时才 `-upnp` |
| 不蹭公共 DHT | 私有模式不连 IPFS 公共大网,不暴露身份给陌生人 |

> 私有模式下只走 TCP(PSK 与 QUIC 不兼容),发现靠 mDNS(同局域网)+ `-peer`(跨网)。

## 跨公网组网(开放大网模式 / 不加 -swarm-key)

> ⚠️ 不加 `-swarm-key` 即为**开放模式**:会接入公共 DHT 并接受任意节点的推理请求。
> 公网长期跑请务必保留并发限流,并考虑加 token 认证。

节点启动后会自动:
1. 连接 IPFS 公共 bootstrap 节点,接入**全球 DHT 大网**;
2. 用接头暗号 `demodel-network-v1` 登记并查找同类节点 —— **无需手动交换地址**;
3. 尝试 UPnP 端口映射 + DCUtR 打洞,建立 NAT 后的直连。

两台机器各自 `./demodel` 跑起来,约 1~3 分钟内会通过 DHT 互相发现(看日志 `[DHT] 通过暗号发现并连接节点`)。

### 关于"能否被公网访问"

| 你的网络情况 | 结果 |
|--------------|------|
| 路由器支持并开启了 UPnP | `NATPortMap` 自动开放端口,直连可达 ✅ |
| 双方都在 NAT 后(普通家宽) | 打洞(DCUtR)多数情况可成功;失败则需中继兜底 |
| 对称 NAT / 打洞失败 | 需要一个有公网 IP 的**中继节点** |

跑一个自己的中继(在有公网 IP 的 VPS 上):

```bash
# 任意一个本程序节点都能当中继被借用(已 EnableRelay)。
# 在 VPS 上正常启动,拿到它的公网多地址,再让家里的节点指过去:
./demodel -relay /ip4/<VPS公网IP>/tcp/<端口>/p2p/<VPS节点ID>
```

## 参数

| 参数 | 默认值 | 说明 |
|------|--------|------|
| `-http` | `:8080` | 网关 HTTP 监听地址 |
| `-ollama` | `http://localhost:11434` | 本地 Ollama API 地址 |
| `-model` | `gemma4:12b` | 客户端未指定时的默认模型 |
| `-peer` | (空) | 要主动连接的 bootstrap 节点多地址,逗号分隔 |
| `-relay` | (空) | 静态中继节点多地址(对称 NAT 兜底),逗号分隔 |

## 下一步可扩展方向

- **跨公网组网**:接入 libp2p DHT + 中继(Circuit Relay),突破家用 NAT
- **流式输出**:把 Ollama 的 stream 透传到 HTTP/stream
- **抗审查传输层**:节点流量走 Tor/I2P,对抗流量分析
- **激励层(后置)**:为贡献算力的节点引入信誉/Token 结算
- **权重去中心化存储**:用 IPFS 托管模型权重,按 CID 分发
