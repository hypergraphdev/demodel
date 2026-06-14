# 激励与记账设计(RFC)

> 状态:**Stage 1 已实现** · 面向**可信社区算力池**(`-swarm-key` 私有网络 / 邀请制)
> 实现:`internal/ledger`(核心+单测)、`internal/p2p/credit.go`(gossip/追平/增发)、
> `internal/config`、网关 `/ledger` `/balance` `/grant` 与后台"积分账本"选项卡。
> Stage 1 计费取简化口径:**每请求一口价 = 模型档次系数**(`Tokens` 字段照记,暂不按 token 计费)。

## 0. 已拍板的决策(最终)

1. **不透支**:余额 < 成本直接拒绝,避免出现负账户。
2. **tier 系数走配置文件**(见 §4)。
3. **初始积分 100**;后台可加分,但都是**受控增发**:只认可 issuer 签名的 `Grant`(见 §5)。
4. **issuer = 创始节点(默认单一)**;其 PeerID 写进各节点配置作为受信发行方。
5. **账本全部公开**:对外提供 `GET /ledger` 全量流水,人人可下载、可验证、可重算余额。
6. **账本长期保存**;后续可加"余额快照"加速重放,不删历史(见 §6)。
7. **不上区块链**:透明可审计靠签名哈希链日志即可(见 §3、§12)。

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

**Grant:受控增发(初始积分 / 后台加分)**

任何人都能给自己加分,积分就废了。所以增发必须由**发行方(issuer)**签名,
其他节点只认可**已配置信任的 issuer 公钥**签发的 Grant。增发全程公开可审计——谁也没法偷偷印分。

```go
// Grant issuer 签名的增发记录(初始积分 / 后台加分)。
type Grant struct {
    Issuer string `json:"issuer"` // 发行方 PeerID(必须在受信 issuer 名单内)
    To     string `json:"to"`     // 受益方 PeerID
    Amount int    `json:"amount"`
    Reason string `json:"reason"` // 如 "初始积分" / "活动奖励"
    Nonce  string `json:"nonce"`
    Sig    []byte `json:"sig"`    // Issuer 签名
}
```
- 受信 issuer 公钥列表放配置文件;默认 = 建圈子的创始节点。
- Grant 与 Receipt 一样进哈希链账本、参与余额:`余额(X) = Σ收到的Grant + Σ作为provider赚的 − Σ作为consumer花的`。

**校验一条回执是否有效**:
1. `Auth.Sig` 由 `Auth.Consumer` 公钥验过;
2. `Receipt.Sig` 由 `Auth.Provider` 公钥验过;
3. `0 < Cost ≤ Auth.MaxCost`;
4. `Nonce` 未见过(去重)。
全部通过才纳入余额计算。

## 6. 账本存储与同步

- **存储**:append-only 文件(JSON Lines),每行一条 `Entry`;**历史长期保留,不删**。
- **同步**:新增 gossip 主题 `demodel/receipts`;产生/收到回执或 Grant 即广播。
  收到后做 §5 校验 + Nonce 去重 + 追加 + 重算余额。最终一致,无需排序。
- **余额**:内存里维护 `map[PeerID]int`。
- **快照(checkpoint)**:流水会无限增长,每次重启全量重放会越来越慢。
  故定期把"当前余额 + 最后一条 Entry 哈希"存成快照文件;启动时从最近快照算起即可。
  **这不删历史**——旧流水继续归档,只是不必每次从头重放。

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

## 11. 仍待拍板的细节

§0 已定大方向,以下是数值/范围层面待定:
1. **透支上限** `overdraft` 默认值多少?(0 = 不透支;>0 = 信任社区更顺手)
2. **初始积分**:新成员发多少?由谁的 issuer 自动签发?
3. **issuer 名单**:默认就一个创始节点,还是允许多个?
4. **公开范围**:账本"对社区成员透明"即可,还是要"对全世界公开"?(后者牺牲隐私,见 §12)

## 12. 公开可查账本:价值与做法(回应"为什么想上链")

"公开人人可查"是个真价值,但**它不等于必须上区块链**。把两层分开:

| 诉求 | 需要链吗 | 实现 |
|------|---------|------|
| 公开可读 | ❌ | 发布签名回执/Grant 日志,谁都能下载 |
| 可独立验证、改不了 | ❌ | 每条自带签名;余额是确定性求和,人人可重算;哈希链让篡改留痕 |
| 防偷偷增发/改账 | ❌ | 增发=issuer 签名的 Grant,公开可见、改不了 |
| 互不信任者的全局唯一排序 + 防双花 | ✅ | 共识/链的本职(开放网络 Stage 3 才需要) |
| 可提现、真金结算 | ✅(+法律) | Stage 3 |

**所以"透明可审计"用「发布的签名哈希链日志」即可 100% 拿到,无需运营链。**
链额外给的只有"互不信任者之间的单一权威账本 + 防双花",这在可信社区不是痛点。

- **增强(可选)**:定期把链尾哈希**锚定**到一个公开位置(甚至公共链发一笔),
  历史就彻底无法事后改写,而不必自营链。性价比之选,可放 Stage 2/3 之间。
- **隐私权衡**:"公开"是对谁?**默认对社区成员内部透明**;对全世界公开会暴露"谁用了谁、花多少",
  与"私密小圈子"冲突,设为可选。
