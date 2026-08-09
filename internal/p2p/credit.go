package p2p

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/hypergraphdev/demodel/internal/i18n"
	"github.com/hypergraphdev/demodel/internal/ledger"

	pubsub "github.com/libp2p/go-libp2p-pubsub"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
)

const (
	ledgerTopicName             = "demodel/ledger"             // 账本 gossip 主题(实时广播新记录)
	ledgerSyncProto protocol.ID = "/demodel/ledger-sync/1.0.0" // 账本追平协议(拉取全量,补晚加入者错过的历史)
)

// ledgerMsg 是账本 gossip 的消息体:一条回执或一条增发。
type ledgerMsg struct {
	Receipt *ledger.Receipt `json:"receipt,omitempty"`
	Grant   *ledger.Grant   `json:"grant,omitempty"`
}

// --- 访问器 ---

func (n *Node) ID() string             { return n.Host.ID().String() }
func (n *Node) Priv() crypto.PrivKey   { return n.priv }
func (n *Node) Ledger() *ledger.Ledger { return n.led }
func (n *Node) IsIssuer() bool         { return n.issuerSelf }

// CreditsOn 是否启用积分(配了受信 issuer)。未启用时按免费共享处理。
func (n *Node) CreditsOn() bool { return n.led != nil && n.led.Enabled() }

// Cost 返回某模型一次推理的积分成本。
func (n *Node) Cost(model string) int {
	if n.cost != nil {
		return n.cost(model)
	}
	return 1
}

// --- gossip ---

// ledgerLoop 持续接收别人广播的回执/增发,校验入账(忽略自己发的——本地已入账)。
func (n *Node) ledgerLoop(ctx context.Context, sub *pubsub.Subscription) {
	self := n.Host.ID()
	for {
		msg, err := sub.Next(ctx)
		if err != nil {
			return // ctx 取消时退出
		}
		if msg.ReceivedFrom == self {
			continue
		}
		var m ledgerMsg
		if err := json.Unmarshal(msg.Data, &m); err != nil {
			continue
		}
		if m.Receipt != nil {
			_ = n.led.ApplyReceipt(*m.Receipt) // 校验失败/重复自动忽略
		}
		if m.Grant != nil {
			_ = n.led.ApplyGrant(*m.Grant)
		}
	}
}

// broadcastLedger 把一条账本消息广播出去。
func (n *Node) broadcastLedger(m ledgerMsg) {
	data, err := json.Marshal(m)
	if err != nil {
		return
	}
	if err := n.ledgerTopic.Publish(context.Background(), data); err != nil {
		log.Print(i18n.T("ledger.broadcast_failed", err))
	}
}

// BroadcastReceipt / BroadcastGrant 供网关/发行方调用。
func (n *Node) BroadcastReceipt(r ledger.Receipt) { n.broadcastLedger(ledgerMsg{Receipt: &r}) }
func (n *Node) BroadcastGrant(g ledger.Grant)     { n.broadcastLedger(ledgerMsg{Grant: &g}) }

// --- 账本追平(anti-entropy):实时 gossip 只发给当时在线者,晚加入的节点会错过历史;
// 故定期向邻居拉全量账本并合并(回执/增发幂等去重,合并必收敛),保证最终人人余额一致。 ---

// registerLedgerSync 响应别人的"给我你的全量账本"请求。
func (n *Node) registerLedgerSync() {
	n.Host.SetStreamHandler(ledgerSyncProto, func(s network.Stream) {
		defer s.Close()
		_ = json.NewEncoder(s).Encode(n.led.Entries())
	})
}

// ledgerSyncLoop 周期性向在线邻居拉取账本并合并。
func (n *Node) ledgerSyncLoop(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, p := range n.Reg.Alive(time.Now()) {
				n.syncLedgerFrom(ctx, p.ID)
			}
		}
	}
}

// syncLedgerFrom 从某节点拉取全量账本并逐条合并(各条自带签名,本地重新校验)。
func (n *Node) syncLedgerFrom(ctx context.Context, peerID string) {
	pid, err := peer.Decode(peerID)
	if err != nil {
		return
	}
	s, err := n.Host.NewStream(ctx, pid, ledgerSyncProto)
	if err != nil {
		return
	}
	defer s.Close()
	var entries []ledger.Entry
	if err := json.NewDecoder(s).Decode(&entries); err != nil {
		return
	}
	for _, e := range entries {
		if e.Receipt != nil {
			_ = n.led.ApplyReceipt(*e.Receipt)
		}
		if e.Grant != nil {
			_ = n.led.ApplyGrant(*e.Grant)
		}
	}
}

// --- 发行方:给成员发初始积分 ---

// issuerLoop 周期性给"自己 + 所有在线成员"补发初始积分(幂等:nonce 固定,重复无副作用)。
func (n *Node) issuerLoop(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	n.ensureInitialGrant(n.ID()) // 先给自己
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n.ensureInitialGrant(n.ID())
			for _, p := range n.Reg.Alive(time.Now()) {
				n.ensureInitialGrant(p.ID)
			}
		}
	}
}

// ensureInitialGrant 给 toID 发一次初始积分。nonce 固定为 "initial-<id>",
// 账本按 nonce 去重 ⇒ 跨重启也只发一次。本进程内用 granted 集合避免重复签名。
func (n *Node) ensureInitialGrant(toID string) {
	if n.initialCredits <= 0 || n.granted[toID] {
		return
	}
	n.granted[toID] = true
	g := ledger.Grant{
		Issuer: n.ID(),
		To:     toID,
		Amount: n.initialCredits,
		Reason: ledger.ReasonInitial,
		Nonce:  "initial-" + toID,
	}
	if err := g.Sign(n.priv); err != nil {
		return
	}
	if err := n.led.ApplyGrant(g); err != nil {
		log.Print(i18n.T("ledger.grant_failed", toID, err))
		return
	}
	n.broadcastLedger(ledgerMsg{Grant: &g})
}

// Grant 由发行方手动增发(后台"加分");随机 nonce。
func (n *Node) Grant(toID string, amount int, reason string) error {
	g := ledger.Grant{
		Issuer: n.ID(),
		To:     toID,
		Amount: amount,
		Reason: reason,
		Nonce:  ledger.NewNonce(),
	}
	if err := g.Sign(n.priv); err != nil {
		return err
	}
	if err := n.led.ApplyGrant(g); err != nil {
		return err
	}
	n.broadcastLedger(ledgerMsg{Grant: &g})
	return nil
}
