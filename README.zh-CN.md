# demodel — 去中心化 AI 节点

> English: [README.md](README.md) · 本文档为中文版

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

前提:本机最好已装 Ollama 并拉好模型(`ollama list` 能看到 `gemma4:12b`)。没装也能跑——节点会以**纯网关**身份把请求转发给网络里能跑该模型的远程节点(去中心化的核心:本机能否推理不是前提)。

```bash
go build -o demodel .

# 启动第一个节点(bootstrap),记下日志里打印的「可接入地址」
./demodel
# 核心服务 API 在 127.0.0.1:8080,Web 管理后台在 127.0.0.1:8081

# 启动第二个节点,用上一步的地址组网(端口要错开)
./demodel -http :8082 -admin :8083 -peer /ip4/127.0.0.1/tcp/<端口>/p2p/<节点ID>
```

> 同一局域网内,理论上 mDNS 会自动发现,无需 `-peer`;若所在网络禁用了多播(如部分 macOS),用 `-peer` 显式指定 bootstrap 节点即可。

## Web 管理后台

浏览器打开 **http://127.0.0.1:8081/**,有三个选项卡:

- **概览**:本节点状态(ID、硬件画像、角色「算力节点/纯网关」、模式、空闲/容量、可接入地址),以及**本机算力开关**——一键关掉本机出力,`/chat` 即被强制转发给远程节点,方便测试「本机不出力也能推理」(P2P 连接保持)
- **网络节点**:当前在线邻居及其硬件、模型、空闲度(每 3 秒刷新)
- **聊天测试**:就地选模型发 prompt,结果标明由「本机/远程」哪个节点算的

后台与核心服务**分两个端口**(`-http` 核心 API / `-admin` 后台),`-admin ""` 可关闭后台只跑核心服务。

## 调用

```bash
# 提问(网关会自动选最空闲的节点处理)
curl -X POST http://localhost:8080/chat \
  -H 'Content-Type: application/json' \
  -d '{"prompt":"用一句话解释什么是P2P网络"}'
# 返回 {"response":"...", "served_by":"处理节点的ID", "local":true/false}

# 查看当前在线邻居
curl http://localhost:8080/peers
```

`served_by` 字段能直观看到这次请求是本地算的还是被转发到了别的节点。

## OpenAI 兼容接口

网关同时暴露 `/v1/chat/completions` 与 `/v1/models`,**现成客户端(Cursor、Open WebUI、openai SDK 等)
把 baseURL 指过来即可直接用**——出差时配一下,就用上了家里/社区的算力:

- **Base URL**:`http://<网关地址>/v1`
- **API Key**:你的 `-api-key`(通过 `Authorization: Bearer` 传)

```bash
curl http://localhost:8080/v1/chat/completions \
  -H "Authorization: Bearer $API_KEY" -H 'Content-Type: application/json' \
  -d '{"model":"gemma4:12b","messages":[{"role":"user","content":"你好"}]}'
```

支持 `"stream": true`(SSE)。请求照样走能力感知路由与积分体系。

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
| `-http` | `127.0.0.1:8080` | 核心服务 API 监听地址(/chat /peers /status)|
| `-admin` | `127.0.0.1:8081` | Web 管理后台监听地址;设为空串 `-admin ""` 关闭后台 |
| `-ollama` | `http://localhost:11434` | 本地 Ollama API 地址(连不上则以纯网关模式启动)|
| `-model` | 空 = 自动 | 客户端未指定模型时用哪个。留空则自动选:本机有模型取本机的,纯网关取全网可用的第一个 |
| `-peer` | (空) | 要主动连接的 bootstrap 节点多地址,逗号分隔 |
| `-relay` | (空) | 静态中继节点多地址(对称 NAT 兜底),逗号分隔 |
| `-identity` | `node.key` | 持久身份私钥文件;PeerID 跨重启不变(设空串则每次随机)|
| `-p2p-port` | `0` | 固定 libp2p 监听端口(配合公网/中继时地址才稳定);0=随机 |
| `-relay-server` | `false` | 作为公网中继为他人转发连接(部署在公网 VPS 上时开启)|
| `-api-key` | (空) | HTTP API 鉴权密钥;非空时接口需带 `X-API-Key` 或 `Bearer`(暴露公网时必设)|
| `-issuer` | (空) | 受信发行方 PeerID(逗号分隔);**配了才启用积分**,否则免费共享 |
| `-issuer-self` | `false` | 本节点作为发行方:给成员发初始积分、后台可加分 |
| `-config` | `demodel.json` | 积分/计费配置(模型档次系数、初始积分等;不存在用默认)|
| `-ledger` | `ledger.jsonl` | 积分账本文件路径 |

## 出差时用家里的算力(远程访问)

家里机器在 NAT 后面,公网够不着。用一台公网 VPS 当**中继**,把家里算力随身带走:

```bash
# 1) 公网 VPS:开中继 + 固定端口(记得防火墙放行该端口),记下它的 /p2p/<ID> 地址
./demodel -relay-server -p2p-port 4001 -api-key 你的密钥

# 2) 家里每台机器:用 VPS 当中继接入(NAT 后也能被找到)
./demodel -relay /ip4/<VPS_IP>/tcp/4001/p2p/<VPS_ID> -peer /ip4/<VPS_IP>/tcp/4001/p2p/<VPS_ID> -api-key 你的密钥

# 3) 出差的笔记本:同样经 VPS 接入,即可路由到家里机器算
./demodel -relay /ip4/<VPS_IP>/tcp/4001/p2p/<VPS_ID> -peer /ip4/<VPS_IP>/tcp/4001/p2p/<VPS_ID> -api-key 你的密钥
```

> 持久身份(`-identity`)让上面这些地址重启后依然有效;一旦服务能从公网访问,**务必设 `-api-key`**,否则等于把显卡敞开给全世界。

## 可信社区积分(可选,Stage 1)

给可信社区算力池加激励:出力赚分、消费扣分、白嫖刷量被堵。**默认不启用**(免费共享);
指定受信发行方后开启:

```bash
# 创始节点(发行方):给自己和成员自动发初始积分,后台可手动加分
./demodel -issuer-self -identity node.key

# 成员:把发行方 PeerID 填进 -issuer,即认可其增发
./demodel -issuer <发行方PeerID> -peer <接入地址>
```

- 跨节点转发时:消费者签**支付授权**、提供者签**结算回执**,双方入账;余额是可交换累加,
  经 gossip + 定期追平达成最终一致,**无需区块链共识**。
- 账本**全公开**:`GET /ledger` 全量流水(人人可下载、验签、重算),`GET /balance` 看余额。
- 增发须**受信发行方签名**,杜绝凭空印分;不透支(余额不足直接拒)。
- 详细设计见 [docs/INCENTIVE.md](docs/INCENTIVE.md)。

## 下一步可扩展方向

- **OpenAI 兼容 API**:`/v1/chat/completions`,让 Cursor/Open WebUI 等客户端直接接入
- **流式输出**:把 Ollama 的 stream 透传到 HTTP/SSE
- **可信社区算力池**:私有模式基础上加贡献可见 + 限流/允许名单
- **激励层(后置)**:为贡献算力的节点引入信誉/Token 结算
- **权重去中心化存储**:用 IPFS 托管模型权重,按 CID 分发
