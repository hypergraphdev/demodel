// Package gateway 是客户端接入点:对外提供 HTTP 接口,内部决定
// "本地算还是转发给空闲节点",从而对用户隐藏背后的去中心化网络。
package gateway

import (
	"embed"
	"encoding/json"
	"log"
	"math"
	"net/http"
	"time"

	"demodel/internal/ollama"
	"demodel/internal/p2p"

	"github.com/libp2p/go-libp2p/core/peer"
)

// adminPage 内嵌 Web 管理后台页面,随二进制一起编译,无需额外静态文件。
//
//go:embed admin.html
var adminPage embed.FS

// Server 把 P2P 节点和本地 Ollama 组合成一个对外服务。
type Server struct {
	node         *p2p.Node
	ollama       *ollama.Client
	defaultModel string
}

// New 创建网关。defaultModel 是客户端不指定模型时的默认值(如 gemma4:12b)。
func New(node *p2p.Node, oc *ollama.Client, defaultModel string) *Server {
	return &Server{node: node, ollama: oc, defaultModel: defaultModel}
}

// Start 在 addr(如 :8080)上阻塞运行 HTTP 服务。
func (s *Server) Start(addr string) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/chat", s.handleChat)
	mux.HandleFunc("/peers", s.handlePeers)
	mux.HandleFunc("/status", s.handleStatus)
	mux.HandleFunc("/", s.handleAdmin)
	log.Printf("网关已启动: http://%s/chat", addr)
	log.Printf("管理后台: http://%s/", addr)
	return http.ListenAndServe(addr, mux)
}

type chatRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
}

type chatResponse struct {
	Response string `json:"response"`
	ServedBy string `json:"served_by"` // local 或 远程节点的 PeerID,方便观察路由
}

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	var req chatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "请求体不是合法 JSON", http.StatusBadRequest)
		return
	}
	if req.Prompt == "" {
		http.Error(w, "prompt 不能为空", http.StatusBadRequest)
		return
	}
	if req.Model == "" {
		req.Model = s.defaultModel
	}

	ctx := r.Context()
	target, local := s.route(req.Model)

	var (
		text     string
		err      error
		servedBy string
	)
	if local {
		servedBy = "local"
		if !s.node.TryAcquire() {
			http.Error(w, "本节点繁忙,已达最大并发,请稍后重试", http.StatusServiceUnavailable)
			return
		}
		text, err = s.ollama.Generate(ctx, req.Model, req.Prompt)
		s.node.Release()
	} else {
		servedBy = target.String()
		text, err = p2p.RequestRemote(ctx, s.node.Host, target, p2p.InferReq{Model: req.Model, Prompt: req.Prompt})
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}

	writeJSON(w, chatResponse{Response: text, ServedBy: servedBy})
}

// route 选择由谁处理这次请求:在"能跑该模型"的节点里选负载最低的。
// 自己也是候选之一;严格小于才换人,所以同等负载下优先本地(省一次网络转发)。
func (s *Server) route(model string) (target peer.ID, local bool) {
	bestLoad := math.MaxInt
	if hasModel(s.node.Models(), model) {
		bestLoad = int(s.node.Load())
		local = true
	}

	for _, p := range s.node.Reg.Alive(time.Now()) {
		if !hasModel(p.Models, model) || p.Load >= bestLoad {
			continue
		}
		id, err := peer.Decode(p.ID)
		if err != nil {
			continue
		}
		bestLoad = p.Load
		target = id
		local = false
	}
	return target, local
}

func (s *Server) handlePeers(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, s.node.Reg.Alive(time.Now()))
}

// statusResponse 是后台首页展示的"本机状态"快照。
type statusResponse struct {
	ID           string   `json:"id"`            // 本节点 PeerID
	Private      bool     `json:"private"`       // 是否私有网络模式
	DefaultModel string   `json:"default_model"` // 不指定模型时的默认值
	Models       []string `json:"models"`        // 本机能跑的模型
	Load         int64    `json:"load"`          // 当前并发推理数
	Capacity     int      `json:"capacity"`      // 最大并发数
	PeerCount    int      `json:"peer_count"`    // 在线邻居数
	Addrs        []string `json:"addrs"`         // 可接入多地址
}

func (s *Server) handleStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, statusResponse{
		ID:           s.node.Host.ID().String(),
		Private:      s.node.Private(),
		DefaultModel: s.defaultModel,
		Models:       s.node.Models(),
		Load:         s.node.Load(),
		Capacity:     s.node.Capacity(),
		PeerCount:    len(s.node.Reg.Alive(time.Now())),
		Addrs:        s.node.FullAddrs(),
	})
}

// handleAdmin 提供内嵌的 Web 管理后台页面(仅根路径,其余路径返回 404)。
func (s *Server) handleAdmin(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	data, err := adminPage.ReadFile("admin.html")
	if err != nil {
		http.Error(w, "后台页面加载失败", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

func hasModel(models []string, want string) bool {
	for _, m := range models {
		if m == want {
			return true
		}
	}
	return false
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
