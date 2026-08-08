# 实测截图

`docs/TWO-MAC-TEST.md` 的「实测记录」一节引用了这些图。按下面的文件名保存即可生效
(尚未放入时,文档仍可正常阅读 —— 每张图旁边都有文字说明)。

| 文件名 | 内容 |
|---|---|
| `boot-mac-a.png` | Mac A 启动日志:英文输出、`[credits] enabled`、DHT 经 rendezvous 发现 Mac B |
| `boot-mac-b.png` | Mac B 启动日志:`Local models: [qwen3.6:latest gemma4:31b gemma4:12b]`、`Apple M5 Pro · 48GB (power=54)` |
| `admin-overview.png` | 后台概览:Credits `99` + issuer 标记、External billing `free (x402 off)` |
| `admin-network.png` | 网络节点表:两台机器,本机标注 `this node` |
| `admin-chat-remote.png` | 聊天测试:选 `qwen3.6:latest`,结果 `Served by [remote] … · 11481 ms` |
| `admin-ledger.png` | 积分账本:两条 grant + 一条 `spend −1 · qwen3.6:latest (263 tok)` |

> 截图里的 PeerID、局域网 IP 属于公开信息(节点身份的公钥哈希),不是密钥,可以放心公开。
> 但**不要**截到 `node.key`、`swarm.key` 的内容或 `X402_PRIVATE_KEY` 所在的终端。
