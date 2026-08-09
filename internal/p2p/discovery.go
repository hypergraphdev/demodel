package p2p

import (
	"context"
	"log"
	"time"

	"github.com/hypergraphdev/demodel/internal/i18n"

	dht "github.com/libp2p/go-libp2p-kad-dht"
	"github.com/libp2p/go-libp2p/core/peer"
	drouting "github.com/libp2p/go-libp2p/p2p/discovery/routing"
	dutil "github.com/libp2p/go-libp2p/p2p/discovery/util"
)

// rendezvous 是本网络在全球 DHT 上的"接头暗号":
// 所有 demodel 节点都用它登记与查找,从而跨公网互相发现,无需中心目录。
const rendezvous = "demodel-network-v1"

// startDHTDiscovery 接入 DHT 并持续发现 / 连接同 rendezvous 的节点。
// 公网模式蹭 IPFS 公共 bootstrap;私有模式只从自己人(ownPeers)引种,绝不连公共大网。
func (n *Node) startDHTDiscovery(ctx context.Context, ownPeers []string) {
	if n.private {
		// 私有网络:用持同一把密钥的自己人做 DHT 入口。
		connectAddrs(ctx, n, ownPeers)
	} else {
		// 公网模式:连接 IPFS 默认 bootstrap 节点接入全球 DHT。
		connectBootstrap(ctx, n)
	}

	if err := n.dht.Bootstrap(ctx); err != nil {
		log.Print(i18n.T("p2p.dht_bootstrap_err", err))
	}

	// 登记自己 + 周期性查找别人。
	rd := drouting.NewRoutingDiscovery(n.dht)
	dutil.Advertise(ctx, rd, rendezvous)

	go n.findPeersLoop(ctx, rd)
}

// connectBootstrap 并发连接 IPFS 默认 bootstrap 节点(仅公网模式)。
func connectBootstrap(ctx context.Context, n *Node) {
	for _, addr := range dht.DefaultBootstrapPeers {
		pi, err := peer.AddrInfoFromP2pAddr(addr)
		if err != nil {
			continue
		}
		go func(ai peer.AddrInfo) {
			if err := n.Host.Connect(ctx, ai); err == nil {
				log.Print(i18n.T("p2p.dht_joined", ai.ID))
			}
		}(*pi)
	}
}

// connectAddrs 连接一批指定多地址,作为私有网络的 DHT 入口。
func connectAddrs(ctx context.Context, n *Node, addrs []string) {
	for _, pi := range parseAddrInfos(addrs) {
		go func(ai peer.AddrInfo) {
			if err := n.Host.Connect(ctx, ai); err == nil {
				log.Print(i18n.T("p2p.dht_private", ai.ID))
			}
		}(pi)
	}
}

// findPeersLoop 每 30 秒在 DHT 里查一次"还有谁也在 demodel 网络",并连上。
func (n *Node) findPeersLoop(ctx context.Context, rd *drouting.RoutingDiscovery) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n.discoverOnce(ctx, rd)
		}
	}
}

func (n *Node) discoverOnce(ctx context.Context, rd *drouting.RoutingDiscovery) {
	peers, err := rd.FindPeers(ctx, rendezvous)
	if err != nil {
		log.Print(i18n.T("p2p.dht_find_failed", err))
		return
	}
	self := n.Host.ID()
	for pi := range peers {
		if pi.ID == self || len(pi.Addrs) == 0 {
			continue
		}
		if n.Host.Network().Connectedness(pi.ID).String() == "Connected" {
			continue
		}
		if err := n.Host.Connect(ctx, pi); err != nil {
			continue
		}
		log.Print(i18n.T("p2p.dht_rendezvous", pi.ID))
	}
}
