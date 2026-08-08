# 两台 Mac 组网实测手册

目标:两台 Mac 各跑一个**不同的模型**,组成 P2P 网络,验证"本机没有的模型自动转发给对方"。

| | Mac A | Mac B |
|---|---|---|
| 角色 | bootstrap(先启动) | 接入方 |
| 模型 | `gemma4:12b` | `qwen3:14b` |
| 期望 | 调 qwen3 时转发给 B | 调 gemma4 时转发给 A |

> 模型规格按内存选:24GB 内存跑 `qwen3:14b`(约 9GB)宽裕;16GB 建议 `qwen3:8b`。
> 两台**必须装不同模型**,否则本地优先策略会让请求永远留在本机,测不出转发。

---

## 一、准备(两台都做)

```bash
ollama --version && ollama list
```

各自拉模型 —— A 已有 gemma4 就跳过,B 拉 qwen3:

```bash
ollama pull qwen3:14b
```

编译。两台都是 Apple Silicon,可以在 A 上编译后把二进制拷给 B:

```bash
go build -o demodel .
```

**记下实际模型名**(`ollama list` 第一列),后面要用。裸名 `qwen3` 也能用——网关会自动匹配到 `qwen3:14b`。

---

## 二、启动 Mac A(bootstrap)

```bash
./demodel -p2p-port 4001
```

`-p2p-port` 固定端口很重要:不指定的话端口随机,每次重启 B 的 `-peer` 地址就失效了。

启动日志里找**局域网地址**那一行(`192.168.` 开头,不是 127.0.0.1):

```
可接入地址: /ip4/192.168.0.2/tcp/4001/p2p/12D3KooW...
```

整行复制备用,下面记作 `<A_ADDR>`。

同时确认模型已被识别:

```
本机模型: [gemma4:12b]
本机硬件: Apple M4 Pro · 24GB (power=42)
```

---

## 三、启动 Mac B(接入)

```bash
./demodel -p2p-port 4001 -peer <A_ADDR>
```

看到这行说明握手成功:

```
[bootstrap] 已连接 12D3KooW...
```

macOS 首次会弹窗询问是否允许 `demodel` 接受入站连接 —— 必须点**允许**,否则 A 连不回 B。

---

## 四、验证组网

两台都执行,应当**互相看得见对方**:

```bash
curl -s http://127.0.0.1:8080/models | python3 -m json.tool
```

在 A 上的预期输出(两个模型都在,qwen3 的 provider 是 B 且 `local: false`):

```json
[
  { "model": "gemma4:12b", "providers": [ { "local": true,  "free": 4 } ] },
  { "model": "qwen3:14b",  "providers": [ { "local": false, "free": 4, "hardware": "Apple M..." } ] }
]
```

如果只看到自己的模型,先等 5–15 秒(心跳周期 5 秒、节点 TTL 15 秒),再看第七节排错。

---

## 五、验证跨节点推理

**在 Mac A 上调一个只有 B 有的模型:**

```bash
curl -s -X POST http://127.0.0.1:8080/chat -H 'Content-Type: application/json' -d '{"model":"qwen3","prompt":"用一句话说明你运行在哪台机器上"}'
```

关键看返回里的两个字段:

- `"local": false` —— 不是本机算的
- `"served_by": "12D3KooW..."` —— 应等于 **B 的 PeerID**

同时 B 的终端会打印收到转发请求的日志。**两边对上了,才算真的跨节点跑通。**

**反向再测一次**,在 Mac B 上调 gemma4:

```bash
curl -s -X POST http://127.0.0.1:8080/chat -H 'Content-Type: application/json' -d '{"model":"gemma4","prompt":"你好"}'
```

### 强制走远程(测试纯网关模式)

本地优先策略下,调本机有的模型永远不转发。想验证"关掉本机算力后自动全部外包",在 A 上:

```bash
curl -s -X POST http://127.0.0.1:8080/serving -H 'Content-Type: application/json' -d '{"enabled":false}'
```

此时 A 退化为纯网关,再调 `gemma4` 也会 503(因为全网只有 A 有 gemma4,而 A 已停止供给)。测完记得开回来:

```bash
curl -s -X POST http://127.0.0.1:8080/serving -H 'Content-Type: application/json' -d '{"enabled":true}'
```

### 用 OpenAI 客户端接入

任意支持自定义 baseURL 的客户端(Cursor / Open WebUI / openai SDK)填 `http://127.0.0.1:8080/v1`,
模型列表会同时列出两台机器的模型,选哪个就路由到哪台:

```bash
curl -s http://127.0.0.1:8080/v1/models
curl -s -X POST http://127.0.0.1:8080/v1/chat/completions -H 'Content-Type: application/json' \
  -d '{"model":"qwen3","messages":[{"role":"user","content":"你好"}],"stream":true}'
```

---

## 六、可选:打开进阶能力

### 私有网络(只有自己人能加入)

在 A 上生成密钥并启动:

```bash
./demodel -p2p-port 4001 -swarm-key ./swarm.key
```

把 `swarm.key` **安全拷贝**到 B(别走公开渠道),B 用同一把密钥启动。没有这把钥匙的节点既看不到也连不上。

> 注意:私有网络模式只监听 TCP(PSK 与 QUIC 不兼容),且不连公共 DHT,组网完全靠 `-peer`。
> `swarm.key` 和 `node.key` 已在 `.gitignore`,**绝不要提交**。

### 积分系统(验证账本与计费)

A 作为发行方,B 配置信任 A:

```bash
# Mac A
./demodel -p2p-port 4001 -issuer-self

# Mac B（<A_PEER_ID> 是 A 启动日志里的节点 ID）
./demodel -p2p-port 4001 -peer <A_ADDR> -issuer <A_PEER_ID>
```

然后观察:跨节点调用后余额此消彼长,账本人人可查(不需要鉴权):

```bash
curl -s http://127.0.0.1:8080/balance | python3 -m json.tool
curl -s http://127.0.0.1:8080/ledger  | python3 -m json.tool
```

---

## 七、排错

| 症状 | 原因与处理 |
|---|---|
| `/peers` 一直是空 | mDNS 在部分 macOS 上不触发,别指望自动发现——必须用 `-peer` 显式引导 |
| `[bootstrap] 连接失败` | 地址用成了 `127.0.0.1` 那一行;要用 `192.168.` 开头的局域网地址 |
| B 能看到 A,A 看不到 B | B 的入站连接被 macOS 防火墙拦了。系统设置 → 网络 → 防火墙,允许 `demodel` |
| 重启后 B 连不上 A | A 没加 `-p2p-port`,端口变了。两台都固定端口 |
| 转发报 502 | 对方刚掉线但还没被剔除(TTL 15 秒),重试即可。这是已知行为,不是 bug |
| 调 qwen3 报 503 | B 尚未上线,或 B 上模型名对不上。在 B 上跑 `ollama list` 核对,再看 A 的 `/models` |
| 两台都能跑同一模型,测不出转发 | 本地优先是设计如此。用 `/serving` 关掉本机算力,或干脆两台装不同模型 |
| 改了协议后连不上 | 转发协议是 v2,与 v1 不兼容,**两台必须同时更新二进制** |

---

## 八、这套测试证明了什么

对应设计文档里的三个论点:

1. **能力互补** —— 两台机器的模型能力合并成一个统一的接入点,客户端不需要知道模型在哪台机器上。
2. **无中心** —— 全程没有任何服务器参与撮合,A 和 B 直接握手、直接转发。
3. **可结算**(开了积分后)—— 每次跨机器调用都留下双方签名的回执,进入哈希链账本,人人可独立验算余额。

第 3 点正是 [INCENTIVE.md](INCENTIVE.md) 说的"可信小圈子不需要链"的实证:两台自己的机器之间,
签名回执 + 哈希链就足够,不需要共识。**只有把网络开放给陌生人时,才需要真正的链。**
