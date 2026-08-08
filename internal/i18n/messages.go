package i18n

// 两张表的 key 必须完全一致,参数个数与顺序也必须一致。
// 分组:boot.* 启动装配 / p2p.* 组网 / ledger.* 账本 / gw.* 网关 / infer.* 转发推理 / pay.* 付费客户端

var en = map[string]string{
	// 启动装配
	"boot.ollama_unavailable": "[warn] local Ollama unavailable (%s): %v — starting in gateway-only mode; inference will be forwarded to remote nodes",
	"boot.local_models":       "Local models: %v",
	"boot.hardware":           "Local hardware: %s (power=%d)",
	"boot.identity_failed":    "Failed to load identity key: %v",
	"boot.ledger_failed":      "Failed to load ledger: %v",
	"boot.credits_on":         "[credits] enabled · initial=%d · trusted issuers=%v",
	"boot.node_failed":        "Failed to start P2P node: %v",
	"boot.node_id":            "Node ID: %s",
	"boot.addr":               "Reachable address: %s",
	"boot.no_apikey":          "[warn] service is bound to a non-local address without -api-key; anyone can use your compute. Set -api-key.",
	"boot.x402_failed":        "Failed to initialize x402 charging: %v",
	"boot.billing":            "External billing: %s",
	"boot.api_exit":           "Core service exited: %v",
	"boot.admin_failed":       "[warn] admin console failed to start (node networking and inference are unaffected): %v",
	"boot.ready":              "Ready. Press Ctrl+C to exit.",
	"boot.shutdown":           "Shutting down…",

	// 组网
	"p2p.relay_on":          "[relay] public relay service enabled; will forward connections for other nodes",
	"p2p.psk_on":            "[security] private network enabled (PSK): %s — only nodes holding the same swarm.key can join",
	"p2p.bootstrap_bad":     "[bootstrap] invalid address %q: %v",
	"p2p.bootstrap_parse":   "[bootstrap] failed to parse address %q: %v",
	"p2p.bootstrap_failed":  "[bootstrap] failed to connect %s: %v",
	"p2p.bootstrap_ok":      "[bootstrap] connected %s",
	"p2p.heartbeat":         "[heartbeat] status from node %s (load=%d)",
	"p2p.heartbeat_failed":  "Failed to broadcast heartbeat: %v",
	"p2p.mdns_found":        "[mDNS] found node %s, connecting",
	"p2p.mdns_failed":       "[mDNS] failed to connect %s: %v",
	"p2p.mdns_ok":           "[mDNS] connected %s",
	"p2p.dht_bootstrap_err": "[DHT] bootstrap failed: %v",
	"p2p.dht_joined":        "[DHT] joined bootstrap %s",
	"p2p.dht_private":       "[DHT] joined private network entry %s",
	"p2p.dht_find_failed":   "[DHT] peer lookup failed: %v",
	"p2p.dht_rendezvous":    "[DHT] discovered and connected node %s via rendezvous",
	"p2p.psk_generated":     "[security] new private network key generated: %s",
	"p2p.psk_share":         "[security] copy this file securely to people you trust; they join with -swarm-key",

	// 账本
	"ledger.broadcast_failed": "[ledger] broadcast failed: %v",
	"ledger.grant_failed":     "[ledger] initial grant to %s failed: %v",
	"ledger.granted":          "[ledger] issuer granted %d to %s (%s)",

	// 网关
	"gw.api_started":   "Core API started: http://%s/chat",
	"gw.admin_started": "Admin console started: http://%s/",
	"gw.serving_on":    "[admin] local compute enabled",
	"gw.serving_off":   "[admin] local compute disabled (this node is now gateway-only; requests will be forwarded)",

	// 别人调用本机
	"infer.recv":     "[serve] %s requested model %s",
	"infer.done":     "[serve] %s ← done: model=%s tokens=%d in %s%s",
	"infer.paid":     " · earned %d credits",
	"infer.rejected": "[serve] %s rejected: %s",
	"infer.failed":   "[serve] %s failed: model=%s err=%v",

	// 计费状态(启动日志)
	"billing.free": "free (x402 disabled)",
	"billing.on":   "x402 · %s · %s · payTo %s",

	// 付费测试客户端
	"pay.no_key":      "Set X402_PRIVATE_KEY first (a 0x-prefixed testnet private key).\nUse a throwaway test wallet — never a key holding real assets.",
	"pay.bad_key":     "Invalid private key: %v",
	"pay.payer":       "Payer address: %s",
	"pay.requesting":  "Requesting %s … (on 402 it will sign and retry automatically)",
	"pay.req_failed":  "Request failed: %v",
	"pay.settled":     "\nSettlement receipt (PAYMENT-RESPONSE):\n%s\n",
	"pay.still_402":   "\nStill 402 — payment did not go through.",
	"pay.reason":      "Reason from server: %s\n",
	"pay.requires":    "Requires: %s on %s, amount %s (smallest unit)\n",
	"pay.faucet_hint": "If the reason points at balance: get Base Sepolia test USDC at https://faucet.circle.com",
	"pay.result":      "\nInference result:\n%s\n",
}

var zh = map[string]string{
	// 启动装配
	"boot.ollama_unavailable": "[警告] 本机 Ollama 不可用(%s): %v —— 以纯网关模式启动,推理将转发给远程节点",
	"boot.local_models":       "本机模型: %v",
	"boot.hardware":           "本机硬件: %s (power=%d)",
	"boot.identity_failed":    "加载身份密钥失败: %v",
	"boot.ledger_failed":      "加载账本失败: %v",
	"boot.credits_on":         "[积分] 已启用 · 初始积分=%d · 受信发行方=%v",
	"boot.node_failed":        "启动 P2P 节点失败: %v",
	"boot.node_id":            "节点 ID: %s",
	"boot.addr":               "可接入地址: %s",
	"boot.no_apikey":          "[警告] 服务绑定到了非本机地址但未设 -api-key,任何人都能调用你的算力。建议设置 -api-key。",
	"boot.x402_failed":        "初始化 x402 收费失败: %v",
	"boot.billing":            "对外计费: %s",
	"boot.api_exit":           "核心服务退出: %v",
	"boot.admin_failed":       "[警告] 管理后台启动失败(不影响节点联网与推理): %v",
	"boot.ready":              "已就绪。Ctrl+C 退出。",
	"boot.shutdown":           "正在关闭…",

	// 组网
	"p2p.relay_on":          "[中继] 已启用公网中继服务,可为其他节点转发连接",
	"p2p.psk_on":            "[安全] 已启用私有网络(PSK): %s —— 只有持同一把 swarm.key 的节点能加入",
	"p2p.bootstrap_bad":     "[bootstrap] 非法地址 %q: %v",
	"p2p.bootstrap_parse":   "[bootstrap] 解析地址 %q 失败: %v",
	"p2p.bootstrap_failed":  "[bootstrap] 连接 %s 失败: %v",
	"p2p.bootstrap_ok":      "[bootstrap] 已连接 %s",
	"p2p.heartbeat":         "[心跳] 收到节点 %s 的状态 (负载=%d)",
	"p2p.heartbeat_failed":  "广播心跳失败: %v",
	"p2p.mdns_found":        "[mDNS] 发现节点 %s,尝试连接",
	"p2p.mdns_failed":       "[mDNS] 连接 %s 失败: %v",
	"p2p.mdns_ok":           "[mDNS] 已连接 %s",
	"p2p.dht_bootstrap_err": "[DHT] bootstrap 失败: %v",
	"p2p.dht_joined":        "[DHT] 已接入 bootstrap %s",
	"p2p.dht_private":       "[DHT] 已接入私有网络入口 %s",
	"p2p.dht_find_failed":   "[DHT] 查找节点失败: %v",
	"p2p.dht_rendezvous":    "[DHT] 通过暗号发现并连接节点 %s",
	"p2p.psk_generated":     "[安全] 已生成新的私有网络密钥: %s",
	"p2p.psk_share":         "[安全] 把这个文件安全地拷给你信任的人,他们用 -swarm-key 指向它即可加入",

	// 账本
	"ledger.broadcast_failed": "[账本] 广播失败: %v",
	"ledger.grant_failed":     "[账本] 初始增发失败 %s: %v",
	"ledger.granted":          "[账本] 发行方增发 %d 给 %s(%s)",

	// 网关
	"gw.api_started":   "核心服务 API 已启动: http://%s/chat",
	"gw.admin_started": "管理后台已启动: http://%s/",
	"gw.serving_on":    "[管理] 本机算力已开启",
	"gw.serving_off":   "[管理] 本机算力已关闭(本机退化为纯网关,请求将转发远程)",

	// 别人调用本机
	"infer.recv":     "[受理] %s 请求模型 %s",
	"infer.done":     "[受理] %s ← 完成: 模型=%s tokens=%d 耗时 %s%s",
	"infer.paid":     " · 赚得 %d 积分",
	"infer.rejected": "[受理] %s 被拒: %s",
	"infer.failed":   "[受理] %s 失败: 模型=%s 错误=%v",

	// 计费状态(启动日志)
	"billing.free": "免费(未启用 x402)",
	"billing.on":   "x402 收费 · %s · %s · 收款 %s",

	// 付费测试客户端
	"pay.no_key":      "请先设置环境变量 X402_PRIVATE_KEY(0x 开头的测试网私钥)。\n务必用专门的测试钱包,不要用有真实资产的私钥。",
	"pay.bad_key":     "私钥无效: %v",
	"pay.payer":       "付款地址: %s",
	"pay.requesting":  "请求 %s …(若返回 402 会自动签名付款并重试)",
	"pay.req_failed":  "请求失败: %v",
	"pay.settled":     "\n结算凭据 (PAYMENT-RESPONSE):\n%s\n",
	"pay.still_402":   "\n仍是 402 —— 付款未通过。",
	"pay.reason":      "服务端给出的原因: %s\n",
	"pay.requires":    "要求: %s 上的 %s,金额 %s(最小单位)\n",
	"pay.faucet_hint": "若原因指向余额:去 https://faucet.circle.com 领 Base Sepolia 测试 USDC。",
	"pay.result":      "\n推理结果:\n%s\n",
}
