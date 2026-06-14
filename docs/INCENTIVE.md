# 激励与记账设计(RFC)

> 状态:草案 · 面向**可信社区算力池**(`-swarm-key` 私有网络 / 邀请制)
> 目标读者:实现者。本文先定清楚再写代码,避免返工。

## 1. 目标与非目标

**要解决的**
- 让**出力者有所得**:贡献算力赚积分。
- 防**白嫖**:消费要花积分,没积分发不出请求。
- 防**刷量/DoS**:每次请求都有成本,刷不起。
- **记录防篡改**:账目可审计、改不了。

**明确不做(Stage 1)**
- ❌ 不引入区块链共识 / 出块 / 挖矿(可信社区里是过度设计,见 §3)。
- ❌ 不做可提现、有现金价值的 token(踩证券/反洗钱/税务雷区)。积分**仅为内部互助记账单位**。
- ❌ 不做可验证计算(TEE/zkML)。提供者是否"真算对了"靠**信任 + 信誉 + 抽查**(Stage 2),不靠密码学证明。

## 2. 名词

| 词 | 含义 |
|----|------|
| **积分(credit)** | 内部记账单位,无现金价值。服务 +,消费 −。 |
| **授权(Authorization)** | 消费者**预先签名**的"我最多花 N 分给某提供者"的凭证。 |
| **回执(Receipt)** | 提供者服务完成后,凭授权生成的**已结算记录**(双方签名)。 |
| **账本(Ledger)** | 本机保存的、哈希链链接的回执追加日志(append-only,防篡改)。 |

## 3. 为什么不用区块链(关键决策)

区块链解决的是"**互不信任**的人如何就账本达成共识",代价是共识/复制/抗女巫,极重。
可信社区里成员**本就互信**,不需要这套。我们只需要两样轻得多的东西:

1. **防篡改** → 哈希链 + 签名回执(改一条,后续哈希全对不上)。这是"哈希链",不是"区块链"。
2. **一致的余额** → **关键洞察:积分是可交换累加(commutative sum)**。
   `余额(X) = Σ X 赚到的回执 − Σ X 花掉的回执`。求和与顺序无关,所以
   **只要大家最终见到同一组(去重后的)签名回执,余额自然一致——无需共识、无需排序、无需出块。**
   这本质是个 CRDT,gossip 同步即可最终一致。

> 已知局限(诚实):无共识 ⇒ 无法严格防"双花"(消费者同时向两个提供者授权,合计超余额)。
> 可信社区里靠信任 + 事后对账 + 信誉容忍;**这正是开放网络(Stage 3)才需要真·链的原因**。

## 4. 计量与定价

```
成本(credit) = 模型档次系数 × ceil(输出tokens / 100)
```
- **输出 tokens**:Ollama 的 `/api/generate` 响应里有 `eval_count`,需扩展 `ollama.Client.Generate` 一并返回(目前只返回文本)。
- **模型档次系数(tier)**:按模型名粗分,默认 1。

| tier | 示例模型 | 系数 |
|------|---------|------|
| 小 | gemma:2b, phi | 1 |
| 中 | qwen:32b, llama3:8b | 3 |
| 大 | llama3:70b | 8 |

> 计费只发生在**跨节点转发**时(我用了你的机器,我付你)。本地自算不计费。

## 5. 回执与签名(复用现有 libp2p 身份)

签名用节点的持久身份私钥(`node.key`,见 [identity.go](../internal/p2p/identity.go));
验证用 PeerID 反解出的公钥(Ed25519 内联,`peer.ID.ExtractPublicKey()`)。无需新增密钥体系。

**流程:消费者预授权 → 提供者兑现(防消费者赖账)**

```mermaid
sequenceDiagram
    participant C as 消费者
    participant P as 提供者
    participant L as 账本(双方各存,gossip同步)
    C->>P: 推理请求 + 授权Auth{provider,model,maxCost,nonce,签名}
    P->>P: 验签 + 算
    P->>C: 结果 + 回执Receipt{Auth, 实际cost≤maxCost, tokens, 签名}
    P->>L: 回执入哈希链账本(P 赚 cost)
    C->>L: 回执入哈希链账本(C 花 cost)
    L-->>L: gossip 广播回执 → 全网最终一致
```

预授权(voucher)模型的好处:提供者手握消费者**已签名**的授权,消费者拿到结果后**无法抵赖**,
也不需要消费者再回签一次(少一个往返、少一种"拿了结果不付款"的攻击)。

**数据结构草案**(新增包 `internal/ledger`):

```go
// Authorization 消费者预先签名的支付授权。
type Authorization struct {
    Consumer string `json:"consumer"` // 消费者 PeerID
    Provider string `json:"provider"` // 指定兑现方 PeerID
    Model    string `json:"model"`
    MaxCost  int    `json:"max_cost"` // 授权上限
    Nonce    string `json:"nonce"`    // 防重放/去重主键
    Sig      []byte `json:"sig"`      // Consumer 对以上字段规范编码的签名
}

// Receipt 提供者兑现授权后的结算记录。
type Receipt struct {
    Auth   Authorization `json:"auth"`   // 内嵌消费者授权(自带其签名)
    Cost   int           `json:"cost"`   // 实际扣减,必须 ≤ Auth.MaxCost
    Tokens int           `json:"tokens"` // 输出 token 数(计量依据,审计用)
    Time   int64         `json:"time"`   // provider 填的 unix 时间
    Sig    []byte        `json:"sig"`    // Provider 对 (Auth+Cost+Tokens+Time) 的签名
}

// Entry 账本中的一条(哈希链:改一条,后续 Hash 全失配)。
type Entry struct {
    Receipt  Receipt `json:"receipt"`
    PrevHash string  `json:"prev_hash"` // 上一条 Entry 的 Hash
    Hash     string  `json:"hash"`      // sha256(本 Entry 去掉 Hash 后的规范编码)
}
```

**校验一条回执是否有效**:
1. `Auth.Sig` 由 `Auth.Consumer` 公钥验过;
2. `Receipt.Sig` 由 `Auth.Provider` 公钥验过;
3. `0 < Cost ≤ Auth.MaxCost`;
4. `Nonce` 未见过(去重)。
全部通过才纳入余额计算。

## 6. 账本存储与同步

- **存储**:append-only 文件(JSON Lines),每行一条 `Entry`;启动时回放重算余额。
- **同步**:新增 gossip 主题 `demodel/receipts`;产生/收到回执即广播。
  收到后做 §5 校验 + Nonce 去重 + 追加 + 重算余额。最终一致,无需排序。
- **余额**:内存里维护 `map[PeerID]int`,= Σ 作为 provider 的 cost − Σ 作为 consumer 的 cost。

## 7. 限流与惩罚

| 机制 | Stage | 说明 |
|------|-------|------|
| 余额预检 | 1 | 转发前:消费者(本机)`余额 − 在途授权 ≥ MaxCost` 才放行;不足拒绝(可配小额透支)。 |
| 并发/速率限流 | 1(已有) | 复用 `Node.sem` 信号量;再加 per-peer 速率。 |
| 信誉分 | 2 | 记录每个 peer 的成功率/超时/被投诉;低信誉降低路由优先级直至踢出。 |
| 质押 + 罚没(slashing) | 2 | 作恶则扣抵押;需要"押金"概念,比积分重。 |
| 可验证计算 | 3 | TEE / 冗余复算抽查 / zkML。难,后置。 |

## 8. 威胁模型:防住什么 / 防不住什么(诚实)

| 攻击 | Stage 1 能防? | 靠什么 |
|------|--------------|--------|
| 白嫖(只消费不贡献) | ✅ | 余额预检 |
| 刷量 / DoS | ✅ | 每请求扣分 + 限流 |
| 消费者拿了结果不付款 | ✅ | 预授权 voucher(提供者持签名凭证) |
| 篡改历史账目 | ✅ | 哈希链 + 签名 |
| 双花(同时超额授权多方) | ⚠️ 部分 | 可信 + 事后对账 + 信誉;严格防需共识(Stage 3) |
| 提供者返回垃圾/换小模型 | ❌ | 需可验证计算(Stage 3);Stage 1 靠信任+信誉(Stage 2) |
| 女巫(刷假身份薅积分) | ❌→可信社区规避 | 邀请制 + PSK 成员闸门 |

## 9. 与现有代码的集成点

| 位置 | 改动 |
|------|------|
| `internal/ollama/client.go` | `Generate` 额外返回 `eval_count`(计量用) |
| `internal/ledger/`(新) | Authorization/Receipt/Entry、签名校验、账本存储、余额、gossip |
| `internal/p2p/inference.go` | `InferReq` 带 `Authorization`;`InferResp` 带 `Receipt`;handler 验授权、算、签回执 |
| `internal/gateway/server.go` | 转发前生成并签 `Authorization`、做余额预检;收到 `Receipt` 入账 |
| `internal/gateway/admin.html` | "概览"加:我的余额 / 累计赚 / 累计花;新增"账本"选项卡看流水 |

## 10. 分阶段路线

| 阶段 | 内容 | 复杂度 |
|------|------|--------|
| **Stage 1** | 计量 + 签名回执 + 哈希链账本 + 积分增减 + 余额预检限流 | 低(纯应用层,本 RFC 范围) |
| **Stage 2** | 信誉系统 + 抽查复算 + 质押/罚没 | 中 |
| **Stage 3** | 真·分布式账本/链 + 可验证计算 + 可提现 token(+ 法律合规) | 极高 |

## 11. 待定问题(实现前需拍板)

1. 透支:余额不足时**硬拒**还是允许小额透支(信任社区更顺手)?
2. tier 系数表:写死在代码,还是放配置文件?
3. 初始积分:新成员给多少启动积分?还是必须先出力才有分?
4. 账本上限:JSON Lines 会无限增长,是否需要定期"快照 + 截断"(保留余额快照,丢弃旧流水)?
