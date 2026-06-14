// demodel —— 去中心化 AI 节点 MVP。
//
// 一个二进制同时扮演两个角色:
//  1. 算力节点:把本机 Ollama(gemma4:12b)的推理能力贡献给 P2P 网络;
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

	"demodel/internal/gateway"
	"demodel/internal/ollama"
	"demodel/internal/p2p"
)

func main() {
	httpAddr := flag.String("http", "127.0.0.1:8080", "网关 HTTP 监听地址(默认仅本机可访问)")
	ollamaURL := flag.String("ollama", "http://localhost:11434", "本地 Ollama API 地址")
	model := flag.String("model", "gemma4:12b", "默认模型")
	peers := flag.String("peer", "", "要主动连接的 bootstrap 节点多地址,多个用逗号分隔")
	relays := flag.String("relay", "", "静态中继节点多地址(对称NAT兜底),多个用逗号分隔")
	swarmKey := flag.String("swarm-key", "", "私有网络密钥文件路径;指定即启用'可信小圈子'模式(不存在会自动生成)")
	upnp := flag.Bool("upnp", false, "是否启用 UPnP 自动开放路由器端口(默认关)")
	maxConc := flag.Int("max-concurrent", 4, "本机最大并发推理数,防 DoS")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	oc := ollama.New(*ollamaURL)

	// 启动时问一次 Ollama 本机有哪些模型,作为向网络广播的"能力清单"。
	models, err := oc.Models(ctx)
	if err != nil {
		log.Fatalf("无法连接本地 Ollama(%s): %v", *ollamaURL, err)
	}
	log.Printf("本机模型: %v", models)

	node, err := p2p.NewNode(ctx, p2p.Config{
		Models:        models,
		Peers:         splitNonEmpty(*peers),
		Relays:        splitNonEmpty(*relays),
		SwarmKeyPath:  *swarmKey,
		EnableUPnP:    *upnp,
		MaxConcurrent: *maxConc,
	})
	if err != nil {
		log.Fatalf("启动 P2P 节点失败: %v", err)
	}
	log.Printf("节点 ID: %s", node.Host.ID())
	for _, a := range node.FullAddrs() {
		log.Printf("可接入地址: %s", a)
	}

	// 若指定了 bootstrap 节点,主动连接组网(mDNS 不可用时的可靠组网方式)。
	if addrs := splitNonEmpty(*peers); len(addrs) > 0 {
		node.Bootstrap(ctx, addrs)
	}

	// 注册推理处理器:让本节点能响应其他节点转发来的请求。
	node.RegisterInferenceHandler(oc)

	srv := gateway.New(node, oc, *model)

	// HTTP 服务在独立 goroutine 跑,主 goroutine 等退出信号。
	go func() {
		if err := srv.Start(*httpAddr); err != nil {
			log.Fatalf("网关退出: %v", err)
		}
	}()

	log.Println("已就绪。Ctrl+C 退出。")
	<-ctx.Done()
	log.Println("正在关闭…")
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
