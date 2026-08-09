# CLAUDE.md

本文件指导 Claude Code 在本仓库中工作。

## 项目是什么

demodel 是一个**去中心化 AI 节点**:把本机 Ollama 的推理能力接入一个无中心服务器的 libp2p P2P 网络,多台机器互相共享算力。每个节点同时是**算力提供者**和**接入网关**。

目标场景:和信任的人组一个"封不掉"的私有 AI 网络(可信小圈子模式),或开放贡献算力(公网模式)。

## 常用命令

```bash
go build -o demodel .        # 编译
go vet ./...                 # 静态检查
./demodel                    # 单机运行(核心API 127.0.0.1:8080,后台 127.0.0.1:8081)
./demodel -admin ""          # 关闭 Web 管理后台,只跑核心服务
./demodel -swarm-key ./swarm.key   # 私有网络模式(首次自动生成密钥)
./demodel -pay x402 -pay-to 0x...  # 对外按次收费(默认 free 免费共享)
go run ./cmd/paytest -url http://127.0.0.1:8080/chat  # 付费调用测试(需 X402_PRIVATE_KEY)
./demodel -lang zh           # 中文日志(默认英语)
./demodel -h                 # 查看全部参数
```

**两个端口,职责分开**:核心服务 API(`-http`,默认 8080,供客户端/后台调用)与 Web 管理后台(`-admin`,默认 8081,给人看)各跑一个 HTTP 服务。
调用:`POST /chat {"prompt":"..."}`,查看邻居:`GET /peers`,**全网模型分布**:`GET /models`(哪个模型在哪些节点、各剩多少空闲,多机联调必看),本机状态:`GET /status`,开关本机算力:`POST /serving {"enabled":false}`(关闭后退化为纯网关,/chat 强制转发远程)。以上接口 API 与后台两个端口都提供。
浏览器打开后台地址(默认 http://127.0.0.1:8081/)即 **Web 管理后台**:概览 / 网络节点 / 聊天测试 / 积分账本 四个选项卡,右上角可切中英文(默认英语)。网络节点表**含本机**并标注,免得误以为自己不在网络里。
`/chat` 返回 `served_by`(处理节点的 PeerID)与 `local`(是否本机),后台据此标明结果来自哪个节点。
**OpenAI 兼容**:`POST /v1/chat/completions`(`stream:true` 为**真流式**,逐 token 经 p2p 流式帧透传后以 SSE 发出)、`GET /v1/models`,鉴权用 `Authorization: Bearer <api-key>`,现成客户端可直接接入。核心是 `completeStream()`(路由+计费+流式),`complete()` 在其上累加文本;`/v1` 把多轮 messages 拍平成 prompt 再走底层。

> ⚠️ 没有单元测试。验证靠手动跑节点 + curl。改完务必 `go build` + `go vet`,并实跑一遍 `/chat`。
> 服务由用户自行启动,通常不需要你来起服务。

## 架构与数据流

```
客户端 --HTTP--> Gateway --Router--> 本地 Ollama  或  转发给远程节点
                                          ^                  |
                                          +-- libp2p P2P 网络 --+
                                          (发现 / 心跳 / 转发)
```

一次 `/chat` 请求:网关收到 → `route()` 在"能跑该模型"的节点里选负载最低的(自己也是候选,平局优先本地)→ 本地则调 Ollama,远程则开 libp2p stream 转发 → 返回,`served_by` 标明谁算的。

## 模块职责(每个文件干一件事)

| 文件 | 职责 |
|------|------|
| `main.go` | 解析 flag,装配 ollama/node/gateway,处理退出信号 |
| `internal/ollama/client.go` | 调本机 Ollama API(`GenerateStream` 流式 / `Generate` / `Models`) |
| `internal/gateway/server.go` | 核心 API(`StartAPI`)与后台(`StartAdmin`)两个 HTTP 服务 + 能力感知路由(`route()`)+ 推理核心 `complete()` |
| `internal/gateway/openai.go` | OpenAI 兼容接口 `/v1/chat/completions`(含 SSE 流式)与 `/v1/models` |
| `internal/gateway/admin.html` | 内嵌(`go:embed`)的后台单页:概览 / 网络节点 / 聊天测试 三选项卡 |
| `internal/sysinfo/sysinfo.go` | best-effort 探测本机硬件画像(设备/内存/GPU)与性能权重,随心跳广播 |
| `internal/p2p/node.go` | libp2p host 创建、NAT 选项、DHT、心跳广播、并发令牌 |
| `internal/p2p/discovery.go` | DHT 接入与 rendezvous 节点发现 |
| `internal/p2p/inference.go` | 节点间推理转发协议(**流式帧 v2**:逐 token 透传 + 结束帧带回执) |
| `internal/p2p/registry.go` | 线程安全的在线节点表(TTL 剔除掉线节点) |
| `internal/p2p/psk.go` | 私有网络预共享密钥的加载/生成 |
| `internal/p2p/identity.go` | 持久身份私钥的加载/生成(PeerID 跨重启不变) |
| `internal/p2p/credit.go` | 积分:账本 gossip 广播/接收、追平同步、发行方增发 |
| `internal/ledger/ledger.go` | 积分账本核心:签名回执/增发、余额、哈希链、防篡改(带单测) |
| `internal/config/config.go` | 积分/计费配置(issuer 名单、初始积分、模型档次系数) |
| `internal/i18n/` | 命令行日志的中英双语查表(`T(key,args...)`),**默认英语**,`-lang zh` 切中文 |
| `internal/x402pay/x402pay.go` | 对外按次收费闸门:x402 协议(规范 v2)+ net/http 适配,默认关闭 |
| `cmd/paytest/main.go` | x402 付费调用测试客户端(扮演 C 端用户,走完整握手) |

## 关键约定与设计

- **代码注释一律中文**,保持简洁;函数小、职责单一,避免过度设计。
- **负载/限流用信号量**:`Node.sem`(带缓冲 channel)。`TryAcquire()/Release()` 配对使用;`Load()` = `len(sem)`。新增需要占用算力的入口都要走 `TryAcquire`。
- **能力感知路由(本地优先)**:`route()` 先选本机(有模型且有空闲槽位),否则在能跑该模型的远程里选**空闲度最高**的,平局比 `power`,**仍并列则随机**(`bestCandidates` 返回全部并列者,调用方随机取,带单测)。
- **空闲度要扣掉本地在途数**:`free = capacity - load - flight.get(id)`。`load` 来自 5 秒一次的心跳,这段盲区里所有请求看到的都是同一个"最空闲"节点会全部涌过去(羊群效应);`inflight` 在网关本地记录"已转发未返回"的请求数补上这段。转发前 `add`、`defer done`,**新增转发路径时别忘了配对维护**。
- **模型名容错(`matchModel`,带单测)**:客户端常只写 `qwen3`,而各机器装的 tag 不同(`qwen3:14b`)。匹配顺序:精确 → `:latest` → `前缀:`(取字典序最小,结果稳定)。**已带 tag 时只认精确匹配**,不能悄悄换版本。`route()` 一并返回目标机器上的**实际模型名**,转发时必须用它,否则对端 Ollama 找不到模型。`-max-concurrent` 因此一身二职——既是限流,也代表机器算力档次(越强设越大,路由会自然多分给它)。`power` 仅平局时择优,是粗略启发值,别当精确性能。
- **积分账本为空通常不是 bug**:①没配 `-issuer`/`-issuer-self` 则整个积分系统不启用;②**本地自算不计费**,只有跨节点转发才产生流水。后台账本页会分别给出这两种提示,别把它当故障排查。
- **积分是 opt-in**:只有配了受信发行方(`-issuer`/`-issuer-self`)才启用余额闸门,否则保持免费共享(向后兼容)。启用后跨节点转发要"够付才放行"(不透支),消费签授权、提供者签回执,经 `demodel/ledger` gossip + 定期追平同步达成最终一致(余额是可交换累加,无需共识)。增发须受信 issuer 签名。详见 `docs/INCENTIVE.md`。
- **`/ledger`、`/balance` 公开不鉴权**(账本设计为人人可查);`/grant` 仅发行方可用且走鉴权。计费 Stage 1 为"每请求一口价=模型档次系数",token 数照记不计费。
- **双层信任、双套结算**:节点之间(彼此认识)走 `internal/ledger` 的签名积分;对外 C 端(陌生人)走 `internal/x402pay` 的 x402 链上稳定币。**默认都不开**,不强制收费。x402 只拦推理接口(`gateway.PaidRoutes`),元数据与公开账本永远免费。详见 `docs/X402.md`。
- **x402 是"先结算再推理"(预付)**:结算结果要写进 `PAYMENT-RESPONSE` 响应头,而流式推理一开始写 body 就发不出头了。因此顺序是验签 → 结算 → 写头 → 推理。**改动这里要留意时序**,别把 settle 挪到推理之后。
- **协议实现一律委托官方 SDK**(`github.com/x402-foundation/x402/go`),header 名与数据结构不自行发明;该 SDK 尚无正式 tag(伪版本),因此全部收在 `internal/x402pay` 一个包里隔离升级影响。
- **双语是两套独立设置**:命令行日志跟随 `-lang`(默认 en),Web 后台跟随浏览器里的语言开关(存 localStorage,默认 en)。两者互不影响 —— 所以**别把已翻译好的字符串塞进 API 响应**(如收费状态),接口只返回结构化字段(`x402pay.Info`),由前端按自己的语言拼文案。
- **新增日志一律走 i18n**:`log.Print(i18n.T("key", args...))`,并在 `messages.go` 的 en/zh 两张表同时加 key;两边的参数个数与顺序必须一致,否则 Printf 会输出 `%!v(MISSING)`。
- **别人调用本机会打日志**(`infer.*`):谁调的、什么模型、token 数、耗时、赚了多少积分。这是"我的算力被谁用了"唯一的可见渠道,改 `RegisterInferenceHandler` 时别删。
- **`LocalGenerator` 接口**解耦 p2p 与 ollama —— p2p 不直接依赖 ollama 包。
- **Config 结构体**传参,避免 `NewNode` 参数膨胀。
- **本机 Ollama 可选(去中心化核心)**:连不上不退出,以"纯网关"模式启动(空模型列表),`/chat` 自动转发给网络里能跑该模型的远程节点;全网都没有则返回 503。本机能否推理不是前提。
- **`-model` 默认留空 = 自动选**(`pickModel`,带单测):本机有模型取本机的(排序取第一个,结果稳定),纯网关取全网可用的第一个。**别再硬编码某个具体模型名当默认值** —— 纯网关本机没有它、网络里也未必有,会让所有不带 model 的请求一律 503,与"本机不必装 Ollama"的设计前提直接冲突。
- **安全默认值**:核心 API 与后台都绑 `127.0.0.1`、`-upnp` 默认关、`-max-concurrent` 默认 4。**不要随意放宽这些默认值。**

## 容易踩的坑(改之前先知道)

1. **PSK 私有网络与 QUIC 不兼容**:启用 `-swarm-key` 时只能监听 TCP,代码里据此条件性地加 QUIC 监听地址(见 `node.go` 的 `listen`)。别无条件加 QUIC。
2. **私有模式不连公共 DHT**:`startDHTDiscovery` 按 `n.private` 分流——私有用自己人 `-peer` 引种,公网才连 IPFS 公共 bootstrap。
3. **mDNS 在部分 macOS 上不触发**(本机实测过):跨网/同机可靠组网用 `-peer` 显式 bootstrap。
4. **节点 TTL 15 秒**:刚掉线的节点在被剔除前仍可能被路由选中,导致转发 502。这是已知行为,不是 bug。
5. **`swarm.key` / `node.key` 绝不入库**:`*.key` 已在 `.gitignore`。`node.key` 是持久身份私钥(等同节点身份证),任何含密钥的改动都要先确认不会被提交。
6. **暴露公网必设 `-api-key`**:默认绑 `127.0.0.1` 无需鉴权;一旦 `-http`/`-admin` 绑到非本机地址,没有 api-key 等于裸奔(main 里有警告)。后台首页 `/` 不鉴权(只是外壳),数据接口才鉴权。
7. **远程访问靠中继**:公网 VPS 加 `-relay-server` 当中继,家里机器/笔记本用 `-relay` 接入,突破 NAT。配 `-identity` 持久身份让地址稳定。
8. **转发协议是 v2(流式)**:`InferenceProtocol = /demodel/inference/2.0.0`,响应为流式帧。**与 v1 不兼容,全网需一起升级**(v2 连 v1 会 NewStream 失败,自动跳过该节点,不崩)。

## 文档

- `README.md` / `README.zh-CN.md` —— 架构概览与快速上手,**英文为主**(开源门面),中文版同步维护
- `CONTRIBUTING.md` / `SECURITY.md` —— 贡献指南与安全策略(含"防住什么/防不住什么"清单)
- `docs/DEPLOY.md` —— 完整部署/组网/排错/安全手册
- `docs/TWO-MAC-TEST.md` / `docs/TWO-MAC-TEST.en.md` —— 两台 Mac 跑不同模型的组网实测手册(逐步命令 + 预期输出 + 排错表 + 实测记录),中英双语,**改一份要同步另一份**
- `docs/INCENTIVE.md` —— 积分/账本设计 RFC(含"为什么不上链"的论证与威胁模型)
- `docs/X402.md` —— 对外按次收费:开关、Base Sepolia 配置、领测试币、付款实测与诚实局限清单
