# demodel 部署与使用手册

把本机 Ollama 的 AI 能力接入一个**无中心服务器**的 P2P 网络,和朋友共享算力。
本文从零讲到组网,跟着抄命令就能跑通。

---

## 目录

1. [整体流程一图看懂](#1-整体流程一图看懂)
2. [前置准备](#2-前置准备)
3. [编译](#3-编译)
4. [场景 A:单机自用](#4-场景-a单机自用)
5. [场景 B:可信小圈子(推荐)](#5-场景-b可信小圈子推荐)
6. [场景 C:跨公网组网](#6-场景-c跨公网组网)
7. [API 调用说明](#7-api-调用说明)
8. [完整参数表](#8-完整参数表)
9. [常见问题排查](#9-常见问题排查)
10. [安全须知](#10-安全须知)

---

## 1. 整体流程一图看懂

```mermaid
graph TB
    S1["① 装 Ollama<br/>拉模型"] --> S2["② go build<br/>编译出 demodel"]
    S2 --> S3{"③ 怎么用?"}
    S3 -->|自己玩| A["场景A 单机"]
    S3 -->|和朋友组私有网| B["场景B 小圈子<br/>swarm.key 门禁"]
    S3 -->|开放贡献算力| C["场景C 公网大网"]
    A --> U["④ curl /chat 调用"]
    B --> U
    C --> U

    style S1 fill:#1a3a1a,stroke:#5fd35f,color:#fff
    style S2 fill:#1f3a4f,stroke:#7fdbff,color:#fff
    style B fill:#3a2f4f,stroke:#c39bd3,color:#fff
    style U fill:#5f3a1a,stroke:#ffb347,color:#fff
```

---

## 2. 前置准备

每台要加入网络的机器都需要:

### 2.1 安装 Ollama 并拉模型

```bash
# macOS / Linux 安装(详见 https://ollama.com)
# 安装后拉一个模型,例如:
ollama pull gemma4:12b

# 确认装好了
ollama list
# 应能看到 gemma4:12b
```

> 💡 同一个网络里,不同机器可以跑**不同模型**。节点会把自己能跑的模型广播出去,
> 调用时按模型名自动路由到有该模型的节点。

### 2.2 安装 Go(仅编译需要)

需要 Go 1.24+:

```bash
go version   # 应 >= go1.24
```

---

## 3. 编译

```bash
git clone https://github.com/hypergraphdev/demodel.git
cd demodel
go build -o demodel .
# 生成可执行文件 ./demodel
```

确认能跑:

```bash
./demodel -h     # 查看所有参数
```

---

## 4. 场景 A:单机自用

最简单,先确认本机推理链路通:

```bash
./demodel
```

启动后日志会打印:

```
本机模型: [gemma4:12b]
节点 ID: 12D3KooW...
可接入地址: /ip4/127.0.0.1/tcp/xxxxx/p2p/12D3KooW...
网关已启动: http://127.0.0.1:8080/chat
已就绪。Ctrl+C 退出。
```

另开一个终端测试:

```bash
curl -X POST http://127.0.0.1:8080/chat \
  -H 'Content-Type: application/json' \
  -d '{"prompt":"用一句话解释什么是P2P网络"}'
```

返回 `{"response":"...","served_by":"local"}` 就成功了。

---

## 5. 场景 B:可信小圈子(推荐)

和信任的朋友组一个**外人进不来**的私有网络。核心是一把共享密钥 `swarm.key`。

```mermaid
sequenceDiagram
    participant A as 你(第一台)
    participant K as swarm.key
    participant B as 朋友的机器

    A->>K: 首次启动自动生成密钥
    A->>B: 通过安全渠道(U盘/加密)拷贝 swarm.key
    Note over A: 你的节点开始监听
    B->>A: 用同一把钥匙 + 你的地址入网
    Note over A,B: 握手校验密钥 → 成功组网
    Note over A,B: 没有钥匙的节点握手直接失败
```

### 第 1 步:你(第一台)启动并生成密钥

```bash
./demodel -swarm-key ./swarm.key
```

首次运行会自动生成 `./swarm.key`,日志显示:

```
[安全] 已生成新的私有网络密钥: ./swarm.key
[安全] 已启用私有网络(PSK): ./swarm.key —— 只有持同一把 swarm.key 的节点能加入
节点 ID: 12D3KooWB8Xu...
可接入地址: /ip4/192.168.1.36/tcp/55021/p2p/12D3KooWB8Xu...
```

**记下这一行带局域网/公网 IP 的「可接入地址」**,等下给朋友用。

### 第 2 步:把 swarm.key 安全地交给朋友

⚠️ **千万别走明文渠道**(微信/邮件正文)。用 U 盘、加密压缩包、或端到端加密的工具传。

### 第 3 步:朋友用同一把钥匙入网

```bash
./demodel -swarm-key ./swarm.key \
  -peer /ip4/192.168.1.36/tcp/55021/p2p/12D3KooWB8Xu...
```

朋友日志出现 `[bootstrap] 已连接 12D3KooW...` 即组网成功。

### 第 4 步:验证

任意一台执行:

```bash
curl http://127.0.0.1:8080/peers
```

能看到对方的节点 ID 和模型列表,就说明圈子建好了。
现在任意一台发 `/chat`,网关会自动在圈子内选最空闲的节点处理。

> ✅ 实测:没有 `swarm.key` 的节点尝试连接会 `all dials failed`,被拒之门外。

---

## 6. 场景 C:跨公网组网

家用宽带在 NAT 后面,两台异地机器要互连,有三种情况:

```mermaid
graph TB
    Q{"两台机器<br/>网络情况?"}
    Q -->|至少一台有公网IP<br/>或路由器支持UPnP| D1["直连<br/>开 -upnp 或用公网地址"]
    Q -->|双方都在普通家宽NAT后| D2["打洞(DCUtR)<br/>多数能成功"]
    Q -->|对称NAT / 打洞失败| D3["走中继<br/>需一台公网VPS"]

    style D1 fill:#1a3a1a,stroke:#5fd35f,color:#fff
    style D2 fill:#1f3a4f,stroke:#7fdbff,color:#fff
    style D3 fill:#5f3a1a,stroke:#ffb347,color:#fff
```

### 6.1 有公网 IP 的机器(最简单)

比如一台云服务器(VPS),直接用它的公网地址当接入点:

```bash
# VPS 上(确保安全组放行对应 TCP 端口)
./demodel -swarm-key ./swarm.key -upnp

# 家里的机器
./demodel -swarm-key ./swarm.key \
  -peer /ip4/<VPS公网IP>/tcp/<端口>/p2p/<VPS节点ID>
```

### 6.2 都在 NAT 后(开启 UPnP 尝试打洞)

```bash
# 两台都加 -upnp,让程序尝试在路由器上开端口 + DCUtR 打洞
./demodel -swarm-key ./swarm.key -upnp -peer <对方地址>
```

> `-upnp` 会尝试 UPnP/NAT-PMP 自动开端口。打洞由 libp2p 的 DCUtR 自动完成,多数家用网络可成功。

### 6.3 打洞失败 → 用中继兜底

找一台有公网 IP 的 VPS 当**中继节点**(任意一个 demodel 节点都能被当中继借用):

```mermaid
graph LR
    H1["家里 节点A<br/>(NAT后)"] -.连不上.-> H2["家里 节点B<br/>(NAT后)"]
    H1 -->|借中继| R["VPS 中继<br/>(公网IP)"]
    R -->|转发| H2

    style R fill:#5f3a1a,stroke:#ffb347,color:#fff
    style H1 fill:#1f3a4f,stroke:#7fdbff,color:#fff
    style H2 fill:#1f3a4f,stroke:#7fdbff,color:#fff
```

```bash
# 家里两台都把 VPS 设为中继
./demodel -swarm-key ./swarm.key \
  -relay /ip4/<VPS公网IP>/tcp/<端口>/p2p/<VPS节点ID> \
  -peer <对方或VPS地址>
```

> 注意:中继 VPS 也要用**同一把 swarm.key** 启动,否则不在一个私有网络里。

---

## 7. API 调用说明

网关默认监听 `http://127.0.0.1:8080`,提供两个接口。

### 7.1 `POST /chat` —— 提问

请求:

```json
{
  "model": "gemma4:12b",   // 可选,不填用默认模型
  "prompt": "你的问题"      // 必填
}
```

响应:

```json
{
  "response": "模型的回答",
  "served_by": "local"     // local=本机算的;否则是远程节点的ID
}
```

示例:

```bash
curl -X POST http://127.0.0.1:8080/chat \
  -H 'Content-Type: application/json' \
  -d '{"prompt":"写一句关于去中心化的话"}'
```

`served_by` 字段能直观看到这次请求是本地算的还是被转发到了别的节点。

### 7.2 `GET /peers` —— 查看在线邻居

```bash
curl http://127.0.0.1:8080/peers
```

返回当前在线的节点列表(ID、能跑的模型、负载)。掉线节点 15 秒后自动剔除。

### 7.3 错误码

| HTTP 码 | 含义 |
|---------|------|
| 400 | 请求体不是合法 JSON,或 prompt 为空 |
| 502 | 转发到的远程节点出错(如对方掉线) |
| 503 | 本节点繁忙,已达最大并发(`-max-concurrent`) |

---

## 8. 完整参数表

```bash
./demodel [参数]
```

| 参数 | 默认值 | 说明 |
|------|--------|------|
| `-http` | `127.0.0.1:8080` | 网关监听地址。**仅本机可访问**;要对外用 `-http 0.0.0.0:8080` |
| `-ollama` | `http://localhost:11434` | 本地 Ollama API 地址 |
| `-model` | 空 = 自动 | 客户端未指定模型时用哪个。留空则自动选:本机有模型取本机的,纯网关取全网可用的第一个 |
| `-peer` | (空) | 主动连接的节点多地址,多个用逗号分隔 |
| `-relay` | (空) | 静态中继节点多地址(对称 NAT 兜底),逗号分隔 |
| `-swarm-key` | (空) | 私有网络密钥文件路径;**指定即启用「可信小圈子」模式**(不存在会自动生成) |
| `-upnp` | `false` | 是否启用 UPnP 自动开放路由器端口 |
| `-max-concurrent` | `4` | 本机最大并发推理数,防 DoS |

---

## 9. 常见问题排查

| 现象 | 可能原因 | 对策 |
|------|----------|------|
| `无法连接本地 Ollama` 后退出 | Ollama 没启动 | 先 `ollama serve` 或确认 11434 端口 |
| 两台机器一直发现不了对方 | mDNS 被网络禁用 / 不在同局域网 | 用 `-peer` 显式指定对方地址 |
| 私有模式下连不上 | 两边 `swarm.key` 不一致 | 确保是**同一个文件**逐字节相同 |
| `all dials failed` | 对方在 NAT 后不可直连 | 开 `-upnp`,或配 `-relay` 走中继 |
| 调用返回 503 | 本机并发已满 | 调大 `-max-concurrent`,或等空闲 |
| 调用返回 502 | 转发的远程节点刚掉线(TTL 内) | 重试即可,15 秒后掉线节点会被剔除 |
| 局域网别的机器访问网关失败 | 网关默认只绑本机(安全设计) | 确需对外才 `-http 0.0.0.0:8080` |

查看节点连接情况(调试用):

```bash
# 看日志里的关键标记
# [bootstrap] 已连接 ...   → 主动连接成功
# [mDNS] 已连接 ...         → 局域网自动发现成功
# [DHT] 通过暗号发现...     → 公网 DHT 发现成功
# [心跳] 收到节点 ...       → 正在接收对方状态广播
```

---

## 10. 安全须知

```mermaid
graph LR
    K["swarm.key"] --> K1["❌ 绝不提交到 Git<br/>(已在 .gitignore)"]
    K --> K2["❌ 绝不走明文渠道<br/>分发"]
    K --> K3["✅ U盘/加密信道<br/>线下交接"]

    style K1 fill:#5f1a1a,stroke:#ff6b6b,color:#fff
    style K2 fill:#5f1a1a,stroke:#ff6b6b,color:#fff
    style K3 fill:#1a3a1a,stroke:#5fd35f,color:#fff
```

- **`swarm.key` 是圈子的总钥匙**,泄露 = 任何人都能进你的私有网络。务必妥善保管。
- 默认配置已安全收敛:网关绑本机、UPnP 关闭、并发限流。**没有充分理由不要改这些默认值。**
- 私有网络保护的是**网络层准入**;圈子内部默认互信,要信任彼此发送的 prompt 内容。
- 开放模式(不加 `-swarm-key`)会接受任意陌生节点的推理请求,公网长期跑请务必保留限流并考虑加认证。
- prompt 进出都是纯文本,模型不执行代码,**无远程命令执行(RCE)风险**;Ollama 为独立进程,碰不到你的文件系统。

---

需要更多帮助?查看仓库根目录的 [README.md](../README.md) 获取架构说明。
