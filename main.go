// demodel —— 去中心化 AI 节点 MVP。
//
// 一个二进制同时扮演两个角色:
//  1. 算力节点:把本机 Ollama 的推理能力贡献给 P2P 网络;
//  2. 接入网关:对外提供 HTTP 接口,自动把请求路由到最空闲的节点。
//
// 多台机器各跑一份,通过 libp2p 自动组网,没有任何中心服务器。
// 默认安全收敛:网关只绑本机、UPnP 关闭、推理有并发上限。
// 加 -swarm-key 进入"可信小圈子"私有网络模式:只有持同一把密钥的节点能加入。
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/hypergraphdev/demodel/internal/config"
	"github.com/hypergraphdev/demodel/internal/gateway"
	"github.com/hypergraphdev/demodel/internal/i18n"
	"github.com/hypergraphdev/demodel/internal/ledger"
	"github.com/hypergraphdev/demodel/internal/ollama"
	"github.com/hypergraphdev/demodel/internal/p2p"
	"github.com/hypergraphdev/demodel/internal/sysinfo"
	"github.com/hypergraphdev/demodel/internal/x402pay"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
)

func main() {
	httpAddr := flag.String("http", "127.0.0.1:8080", "核心服务 API 监听地址(/chat /peers /status,默认仅本机可访问)")
	adminAddr := flag.String("admin", "127.0.0.1:8081", "Web 管理后台监听地址,独立端口;设为空串则关闭后台")
	ollamaURL := flag.String("ollama", "http://localhost:11434", "本地 Ollama API 地址")
	model := flag.String("model", "", "客户端不指定模型时用哪个;留空=自动选(本机优先,纯网关则取全网可用的第一个)")
	peers := flag.String("peer", "", "要主动连接的 bootstrap 节点多地址,多个用逗号分隔")
	relays := flag.String("relay", "", "静态中继节点多地址(对称NAT兜底),多个用逗号分隔")
	swarmKey := flag.String("swarm-key", "", "私有网络密钥文件路径;指定即启用'可信小圈子'模式(不存在会自动生成)")
	upnp := flag.Bool("upnp", false, "是否启用 UPnP 自动开放路由器端口(默认关)")
	maxConc := flag.Int("max-concurrent", 4, "本机最大并发推理数,防 DoS")
	identity := flag.String("identity", "node.key", "持久身份私钥文件路径;PeerID 跨重启不变(不存在会自动生成;设空串则每次随机)")
	p2pPort := flag.Int("p2p-port", 0, "固定 libp2p 监听端口(配合公网/中继时地址才稳定);0=随机")
	relayServer := flag.Bool("relay-server", false, "作为公网中继为他人转发连接(部署在公网 VPS 上时开启)")
	apiKey := flag.String("api-key", "", "HTTP API 鉴权密钥;非空时 /chat 等接口需带 X-API-Key 或 Bearer(暴露公网时必设)")
	configPath := flag.String("config", "demodel.json", "积分/计费配置文件(可选,不存在则用默认)")
	ledgerPath := flag.String("ledger", "ledger.jsonl", "积分账本文件路径")
	issuers := flag.String("issuer", "", "受信发行方 PeerID,多个逗号分隔(配了才启用积分)")
	issuerSelf := flag.Bool("issuer-self", false, "本节点作为发行方:给成员发初始积分、后台可加分")
	// x402 对外收费(默认关闭 = 免费共享,不强制收费)
	payMode := flag.String("pay", "free", "对外收费模式:free=免费共享(默认) | x402=按次收稳定币")
	payTo := flag.String("pay-to", "", "x402 收款 EVM 地址(0x...);-pay=x402 时必填")
	payPrice := flag.String("pay-price", x402pay.DefaultPrice, "x402 单次调用价格,如 $0.001")
	payNetwork := flag.String("pay-network", x402pay.DefaultNetwork, "x402 网络(CAIP-2),默认 Base Sepolia 测试网")
	payFacilitator := flag.String("pay-facilitator", x402pay.DefaultFacilitator, "x402 facilitator 地址(负责验签与链上结算)")
	lang := flag.String("lang", "en", "log language / 日志语言: en | zh")
	flag.Parse()
	i18n.Set(*lang) // 必须在任何日志之前

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	oc := ollama.New(*ollamaURL)

	// 启动时问一次 Ollama 本机有哪些模型,作为向网络广播的"能力清单"。
	// 去中心化的核心:本机能否推理不是前提。Ollama 连不上时以"纯网关"模式启动,
	// 自己不贡献算力,但仍能把请求转发给网络里能跑该模型的远程节点。
	models, err := oc.Models(ctx)
	if err != nil {
		log.Print(i18n.T("boot.ollama_unavailable", *ollamaURL, err))
		models = nil
	} else {
		log.Print(i18n.T("boot.local_models", models))
	}

	hw := sysinfo.Detect()
	log.Print(i18n.T("boot.hardware", hw.Label, hw.Power))

	// 积分系统(可选):有持久身份才能签名;配了受信发行方才真正启用。
	cfg := config.Load(*configPath)
	trusted := append(splitNonEmpty(*issuers), cfg.Issuers...)
	var priv crypto.PrivKey
	var led *ledger.Ledger
	if *identity != "" {
		priv, err = p2p.LoadOrCreateIdentity(*identity)
		if err != nil {
			log.Fatal(i18n.T("boot.identity_failed", err))
		}
		if pid, e := peer.IDFromPublicKey(priv.GetPublic()); e == nil && *issuerSelf {
			trusted = append(trusted, pid.String())
		}
		led, err = ledger.New(*ledgerPath, trusted)
		if err != nil {
			log.Fatal(i18n.T("boot.ledger_failed", err))
		}
		if led.Enabled() {
			log.Print(i18n.T("boot.credits_on", cfg.InitialCredits, trusted))
		}
	}

	node, err := p2p.NewNode(ctx, p2p.Config{
		Models:         models,
		Peers:          splitNonEmpty(*peers),
		Relays:         splitNonEmpty(*relays),
		SwarmKeyPath:   *swarmKey,
		EnableUPnP:     *upnp,
		MaxConcurrent:  *maxConc,
		Hardware:       hw.Label,
		Power:          hw.Power,
		IdentityPath:   *identity,
		P2PPort:        *p2pPort,
		RelayServer:    *relayServer,
		Priv:           priv,
		Ledger:         led,
		Cost:           cfg.Cost,
		IssuerSelf:     *issuerSelf,
		InitialCredits: cfg.InitialCredits,
	})
	if err != nil {
		log.Fatal(i18n.T("boot.node_failed", err))
	}
	log.Print(i18n.T("boot.node_id", node.Host.ID()))
	for _, a := range node.FullAddrs() {
		log.Print(i18n.T("boot.addr", a))
	}

	// 若指定了 bootstrap 节点,主动连接组网(mDNS 不可用时的可靠组网方式)。
	if addrs := splitNonEmpty(*peers); len(addrs) > 0 {
		node.Bootstrap(ctx, addrs)
	}

	// 注册推理处理器:让本节点能响应其他节点转发来的请求。
	node.RegisterInferenceHandler(oc)

	// 安全提醒:把服务绑到非本机地址却没设 API Key,等于把算力裸奔到网络上。
	if *apiKey == "" && (!strings.HasPrefix(*httpAddr, "127.0.0.1") || (*adminAddr != "" && !strings.HasPrefix(*adminAddr, "127.0.0.1"))) {
		log.Print(i18n.T("boot.no_apikey"))
	}

	// 对外收费闸门:默认 free —— 免费共享,与之前行为完全一致。
	// 只有显式 -pay=x402 才启用按次付费,且只作用于推理接口。
	gate, err := x402pay.New(ctx, x402pay.Config{
		Enabled:     strings.EqualFold(*payMode, "x402"),
		PayTo:       *payTo,
		Price:       *payPrice,
		Network:     *payNetwork,
		Facilitator: *payFacilitator,
	}, gateway.PaidRoutes)
	if err != nil {
		log.Fatal(i18n.T("boot.x402_failed", err))
	}
	log.Print(i18n.T("boot.billing", gate.Describe()))

	srv := gateway.New(node, oc, *model, *apiKey, gate)

	// 核心服务 API 与管理后台分两个端口、各跑一个 goroutine,主 goroutine 等退出信号。
	go func() {
		if err := srv.StartAPI(*httpAddr); err != nil {
			log.Fatal(i18n.T("boot.api_exit", err))
		}
	}()
	if *adminAddr != "" {
		go func() {
			// 后台 UI 是辅助功能:它起不来(如端口被占)只记日志,绝不能拖垮核心节点联网。
			if err := srv.StartAdmin(*adminAddr); err != nil {
				log.Print(i18n.T("boot.admin_failed", err))
			}
		}()
	}

	log.Print(i18n.T("boot.ready"))
	<-ctx.Done()
	log.Print(i18n.T("boot.shutdown"))
	_ = os.Stdout.Sync()
}

// splitNonEmpty 按逗号切分并去掉空白项,空字符串返回 nil。
func splitNonEmpty(s string) []string {
	out := make([]string, 0)
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
