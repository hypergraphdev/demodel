package p2p

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sync/atomic"
	"time"

	"github.com/hypergraphdev/demodel/internal/i18n"
	"github.com/hypergraphdev/demodel/internal/ledger"

	"github.com/libp2p/go-libp2p"
	dht "github.com/libp2p/go-libp2p-kad-dht"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/routing"
	"github.com/libp2p/go-libp2p/p2p/discovery/mdns"
	"github.com/multiformats/go-multiaddr"

	pubsub "github.com/libp2p/go-libp2p-pubsub"
)

const (
	serviceTag    = "demodel"          // mDNS 服务名,同名节点才会互相发现
	announceTopic = "demodel/announce" // PubSub 心跳主题
)

// Config 是创建节点的配置。
type Config struct {
	Models        []string // 本机能跑的模型,会随心跳广播
	Peers         []string // bootstrap 节点多地址(私有网络下也用来给 DHT 引种)
	Relays        []string // 可选:静态中继节点多地址,用于对称 NAT 兜底
	SwarmKeyPath  string   // 私有网络预共享密钥文件路径;非空即启用私有网络
	EnableUPnP    bool     // 是否启用 UPnP/NAT-PMP 自动开放端口(默认关,避免偷偷开防火墙)
	MaxConcurrent int      // 本机最大并发推理数,防 DoS;<=0 时取默认值
	Hardware      string   // 本机硬件画像(随心跳广播,供后台展示与路由择优)
	Power         int      // 本机性能权重 0-100(路由平局时优先选更强的机器)
	IdentityPath  string   // 持久身份私钥文件路径;非空则 PeerID 跨重启不变
	P2PPort       int      // 固定 libp2p 监听端口(TCP,非私有时 QUIC 同号);0=随机
	RelayServer   bool     // 是否作为公网中继为他人转发(部署在公网 VPS 上时开启)

	// 积分系统(可选):配了受信 issuer 才启用,否则免费共享。
	Priv           crypto.PrivKey   // 节点身份私钥(签名回执/授权/增发);nil 则按 IdentityPath 加载
	Ledger         *ledger.Ledger   // 共享积分账本
	Cost           func(string) int // 模型 → 单次成本
	IssuerSelf     bool             // 本节点是否为发行方(自动给成员发初始积分)
	InitialCredits int              // 新成员初始积分
}

// Node 把 libp2p host、节点发现、心跳广播、在线注册表打包成一个去中心化节点。
type Node struct {
	Host     host.Host
	Reg      *Registry
	dht      *dht.IpfsDHT
	topic    *pubsub.Topic
	models   []string
	sem      chan struct{} // 并发推理令牌桶,容量即最大并发数
	private  bool          // 是否运行在 PSK 私有网络
	hardware string        // 本机硬件画像
	power    int           // 本机性能权重 0-100
	serving  atomic.Bool   // 本机是否对外提供算力;关闭后退化为纯网关(只转发,不本地算)

	priv           crypto.PrivKey // 身份私钥(签名用)
	led            *ledger.Ledger // 积分账本(可能为 nil)
	cost           func(string) int
	issuerSelf     bool
	initialCredits int
	ledgerTopic    *pubsub.Topic   // 账本 gossip 主题
	granted        map[string]bool // issuer 内存记:已给谁发过初始分(防本进程内重复签发)
}

// NewNode 启动一个 libp2p 节点。提供 SwarmKeyPath 时进入"可信小圈子"私有网络模式:
// 只有持同一把 swarm.key 的节点能加入,生人既看不到也连不上。
func NewNode(ctx context.Context, cfg Config) (*Node, error) {
	maxConc := cfg.MaxConcurrent
	if maxConc <= 0 {
		maxConc = 4
	}

	// 监听地址:TCP 必有;QUIC 仅在非私有网络时开(PSK 私有网络与 QUIC 不兼容)。
	// P2PPort=0 时端口随机;指定后固定端口(配合 VPS 中继 / 防火墙放行,地址才稳定)。
	listen := []string{fmt.Sprintf("/ip4/0.0.0.0/tcp/%d", cfg.P2PPort)}
	private := cfg.SwarmKeyPath != ""
	if !private {
		listen = append(listen, fmt.Sprintf("/ip4/0.0.0.0/udp/%d/quic-v1", cfg.P2PPort))
	}

	opts := []libp2p.Option{
		libp2p.ListenAddrStrings(listen...),
		libp2p.EnableNATService(),   // 帮别的节点探测其公网可达性
		libp2p.EnableHolePunching(), // DCUtR 打洞,建立 NAT 后的直连
		libp2p.EnableRelay(),        // 允许借助中继转发(仅客户端,不替别人转发)
	}

	// 持久身份:优先用传入的私钥(main 已加载),否则按路径加载。让 PeerID 跨重启不变。
	priv := cfg.Priv
	if priv == nil && cfg.IdentityPath != "" {
		p, err := LoadOrCreateIdentity(cfg.IdentityPath)
		if err != nil {
			return nil, fmt.Errorf("加载身份密钥失败: %w", err)
		}
		priv = p
	}
	if priv != nil {
		opts = append(opts, libp2p.Identity(priv))
	}

	// 公网中继:部署在 VPS 上时开启,为 NAT 后的家用节点转发,实现"出差连家里"。
	if cfg.RelayServer {
		opts = append(opts, libp2p.EnableRelayService())
		log.Print(i18n.T("p2p.relay_on"))
	}

	// UPnP 默认关闭:不自动在路由器上开洞,需要时显式开启。
	if cfg.EnableUPnP {
		opts = append(opts, libp2p.NATPortMap())
	}

	// 私有网络:加载预共享密钥,只有同密钥的节点能握手成功。
	if private {
		psk, err := loadOrCreatePSK(cfg.SwarmKeyPath)
		if err != nil {
			return nil, err
		}
		opts = append(opts, libp2p.PrivateNetwork(psk))
		log.Print(i18n.T("p2p.psk_on", cfg.SwarmKeyPath))
	}

	// 若提供了静态中继,启用 AutoRelay 在不可达时自动申请中继地址。
	if relays := parseAddrInfos(cfg.Relays); len(relays) > 0 {
		opts = append(opts, libp2p.EnableAutoRelayWithStaticRelays(relays))
	}

	// 用 libp2p.Routing 内联构造 DHT,使 host 用它做节点路由 / AutoRelay 找中继。
	var kad *dht.IpfsDHT
	opts = append(opts, libp2p.Routing(func(h host.Host) (routing.PeerRouting, error) {
		var e error
		kad, e = dht.New(ctx, h, dht.Mode(dht.ModeAuto))
		return kad, e
	}))

	h, err := libp2p.New(opts...)
	if err != nil {
		return nil, err
	}

	ps, err := pubsub.NewGossipSub(ctx, h)
	if err != nil {
		return nil, err
	}
	topic, err := ps.Join(announceTopic)
	if err != nil {
		return nil, err
	}
	sub, err := topic.Subscribe()
	if err != nil {
		return nil, err
	}

	// 账本 gossip 主题:广播/接收签名回执与增发。
	ledgerTopic, err := ps.Join(ledgerTopicName)
	if err != nil {
		return nil, err
	}
	ledgerSub, err := ledgerTopic.Subscribe()
	if err != nil {
		return nil, err
	}

	n := &Node{
		Host:           h,
		Reg:            NewRegistry(15 * time.Second),
		dht:            kad,
		topic:          topic,
		models:         cfg.Models,
		sem:            make(chan struct{}, maxConc),
		private:        private,
		hardware:       cfg.Hardware,
		power:          cfg.Power,
		priv:           priv,
		led:            cfg.Ledger,
		cost:           cfg.Cost,
		issuerSelf:     cfg.IssuerSelf,
		initialCredits: cfg.InitialCredits,
		granted:        make(map[string]bool),
		ledgerTopic:    ledgerTopic,
	}
	n.serving.Store(true) // 默认对外提供算力

	// 开启 mDNS:发现同网段的其他 demodel 节点并自动连接。
	disc := mdns.NewMdnsService(h, serviceTag, &mdnsNotifee{h: h})
	if err := disc.Start(); err != nil {
		return nil, err
	}

	// DHT 发现:公网模式蹭公共 bootstrap;私有模式只用自己人的 -peer 引种。
	n.startDHTDiscovery(ctx, cfg.Peers)

	go n.listenLoop(ctx, sub)
	go n.announceLoop(ctx)
	go n.pruneLoop(ctx)

	// 启用了积分(配了受信 issuer)才跑账本同步与发行循环。
	if n.led != nil && n.led.Enabled() {
		n.registerLedgerSync()
		go n.ledgerLoop(ctx, ledgerSub)
		go n.ledgerSyncLoop(ctx)
		if n.issuerSelf {
			go n.issuerLoop(ctx)
		}
	}

	return n, nil
}

// parseAddrInfos 把多地址字符串解析成 AddrInfo,忽略非法项。
func parseAddrInfos(addrs []string) []peer.AddrInfo {
	out := make([]peer.AddrInfo, 0, len(addrs))
	for _, s := range addrs {
		ma, err := multiaddr.NewMultiaddr(s)
		if err != nil {
			continue
		}
		pi, err := peer.AddrInfoFromP2pAddr(ma)
		if err != nil {
			continue
		}
		out = append(out, *pi)
	}
	return out
}

// TryAcquire 申请一个推理令牌:成功返回 true 并占用一个并发额度;
// 已满则返回 false(用于拒绝超额请求,防 DoS)。配对调用 Release 释放。
func (n *Node) TryAcquire() bool {
	select {
	case n.sem <- struct{}{}:
		return true
	default:
		return false
	}
}

// Release 释放一个推理令牌。
func (n *Node) Release() {
	<-n.sem
}

// FullAddrs 返回带 /p2p/<ID> 的完整多地址,可作为 bootstrap 接入点分享给别人。
func (n *Node) FullAddrs() []string {
	info := peer.AddrInfo{ID: n.Host.ID(), Addrs: n.Host.Addrs()}
	addrs, _ := peer.AddrInfoToP2pAddrs(&info)
	out := make([]string, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, a.String())
	}
	return out
}

// Bootstrap 主动连接一批已知节点的多地址(真实 P2P 网络的标准组网方式)。
func (n *Node) Bootstrap(ctx context.Context, addrs []string) {
	for _, s := range addrs {
		ma, err := multiaddr.NewMultiaddr(s)
		if err != nil {
			log.Print(i18n.T("p2p.bootstrap_bad", s, err))
			continue
		}
		pi, err := peer.AddrInfoFromP2pAddr(ma)
		if err != nil {
			log.Print(i18n.T("p2p.bootstrap_parse", s, err))
			continue
		}
		if err := n.Host.Connect(ctx, *pi); err != nil {
			log.Print(i18n.T("p2p.bootstrap_failed", pi.ID, err))
			continue
		}
		log.Print(i18n.T("p2p.bootstrap_ok", pi.ID))
	}
}

// Models 返回本机对外可用的模型列表。关闭算力后返回空——这样路由不会选本机、
// 心跳也不再向网络宣告本机能跑这些模型,本机自然退化为纯网关。
func (n *Node) Models() []string {
	if !n.serving.Load() {
		return nil
	}
	return n.models
}

// SetServing 运行时切换本机是否对外提供算力(后台开关用)。
func (n *Node) SetServing(v bool) {
	n.serving.Store(v)
}

// Serving 返回本机当前是否对外提供算力。
func (n *Node) Serving() bool {
	return n.serving.Load()
}

// Load 返回本地当前正在处理的推理数(= 已占用的令牌数),供路由决策对比空闲度。
func (n *Node) Load() int64 {
	return int64(len(n.sem))
}

// Capacity 返回本机最大并发推理数(令牌桶容量),供后台展示空闲度。
func (n *Node) Capacity() int {
	return cap(n.sem)
}

// Private 返回是否运行在 PSK 私有网络模式,供后台展示运行模式。
func (n *Node) Private() bool {
	return n.private
}

// Hardware 返回本机硬件画像。
func (n *Node) Hardware() string {
	return n.hardware
}

// Power 返回本机性能权重。
func (n *Node) Power() int {
	return n.power
}

// listenLoop 持续接收其他节点的心跳,更新在线注册表(忽略自己发的)。
func (n *Node) listenLoop(ctx context.Context, sub *pubsub.Subscription) {
	self := n.Host.ID()
	for {
		msg, err := sub.Next(ctx)
		if err != nil {
			return // ctx 取消时退出
		}
		if msg.ReceivedFrom == self {
			continue
		}
		var info PeerInfo
		if err := json.Unmarshal(msg.Data, &info); err != nil {
			continue
		}
		log.Print(i18n.T("p2p.heartbeat", info.ID, info.Load))
		n.Reg.Upsert(info, time.Now())
	}
}

// announceLoop 每 5 秒广播一次自己的状态(ID、模型、负载)。
func (n *Node) announceLoop(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// 用 Models() 而非裸 n.models:关闭算力后这里返回空,
			// 于是不再向网络宣告本机模型,别人也就不会把请求路由过来。
			info := PeerInfo{
				ID:       n.Host.ID().String(),
				Models:   n.Models(),
				Load:     int(n.Load()),
				Capacity: n.Capacity(),
				Hardware: n.hardware,
				Power:    n.power,
			}
			data, err := json.Marshal(info)
			if err != nil {
				continue
			}
			if err := n.topic.Publish(ctx, data); err != nil {
				log.Print(i18n.T("p2p.heartbeat_failed", err))
			}
		}
	}
}

// pruneLoop 定期清理掉线节点。
func (n *Node) pruneLoop(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n.Reg.Prune(time.Now())
		}
	}
}

// mdnsNotifee 在发现新节点时主动建立连接。
type mdnsNotifee struct {
	h host.Host
}

func (m *mdnsNotifee) HandlePeerFound(pi peer.AddrInfo) {
	log.Print(i18n.T("p2p.mdns_found", pi.ID))
	if err := m.h.Connect(context.Background(), pi); err != nil {
		log.Print(i18n.T("p2p.mdns_failed", pi.ID, err))
		return
	}
	log.Print(i18n.T("p2p.mdns_ok", pi.ID))
}
