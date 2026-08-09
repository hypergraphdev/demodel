// Package gateway 是客户端接入点:对外提供 HTTP 接口,内部决定
// "本地算还是转发给空闲节点",从而对用户隐藏背后的去中心化网络。
package gateway

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hypergraphdev/demodel/internal/i18n"
	"github.com/hypergraphdev/demodel/internal/ledger"
	"github.com/hypergraphdev/demodel/internal/ollama"
	"github.com/hypergraphdev/demodel/internal/p2p"
	"github.com/hypergraphdev/demodel/internal/x402pay"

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
	apiKey       string        // 非空则数据接口需鉴权(出差/暴露公网时必备)
	pay          *x402pay.Gate // nil = 免费模式(默认),非 nil 则推理接口按次收费
	flight       *inflight     // 已转发未返回的请求数,补偿心跳延迟
}

// New 创建网关。defaultModel 为空表示自动选(见 resolveDefaultModel);非空则固定用它。
// apiKey 非空时,/chat /peers /status /serving 需带 X-API-Key 或 Bearer 鉴权。
// pay 为 nil 表示免费共享(默认);非 nil 时推理接口走 x402 按次付费。
func New(node *p2p.Node, oc *ollama.Client, defaultModel, apiKey string, pay *x402pay.Gate) *Server {
	return &Server{node: node, ollama: oc, defaultModel: defaultModel, apiKey: apiKey, pay: pay, flight: newInflight()}
}

// auth 包一层鉴权:apiKey 为空时直接放行(默认仅本机可访问,向后兼容);
// 非空时要求 X-API-Key: <key> 或 Authorization: Bearer <key>。
func (s *Server) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.apiKey != "" {
			ok := r.Header.Get("X-API-Key") == s.apiKey ||
				r.Header.Get("Authorization") == "Bearer "+s.apiKey
			if !ok {
				http.Error(w, "未授权:缺少或错误的 API Key", http.StatusUnauthorized)
				return
			}
		}
		h(w, r)
	}
}

// PaidRoutes 是启用 x402 后需要付费的接口(格式 "方法 路径")。
// 只有真正消耗算力的推理接口收费;元数据与公开账本永远免费。
var PaidRoutes = []string{"POST /chat", "POST /v1/chat/completions"}

// apiMux 注册对外的核心 API 路由(供客户端与后台页面调用)。
// 鉴权在外、付费在内:先确认你有权访问,再确认你付了钱。
func (s *Server) apiMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/chat", s.auth(s.pay.Protect(s.handleChat)))
	mux.HandleFunc("/peers", s.auth(s.handlePeers))
	mux.HandleFunc("/models", s.auth(s.handleModels))
	mux.HandleFunc("/status", s.auth(s.handleStatus))
	mux.HandleFunc("/serving", s.auth(s.handleServing))
	mux.HandleFunc("/balance", s.handleBalance) // 账本公开,不鉴权
	mux.HandleFunc("/ledger", s.handleLedger)   // 账本公开,不鉴权
	mux.HandleFunc("/grant", s.auth(s.handleGrant))
	// OpenAI 兼容接口:现成客户端(Cursor/Open WebUI 等)填 baseURL + api-key 即可用。
	mux.HandleFunc("/v1/chat/completions", s.auth(s.pay.Protect(s.handleOpenAIChat)))
	mux.HandleFunc("/v1/models", s.auth(s.handleOpenAIModels))
	return mux
}

// StartAPI 在 addr(如 127.0.0.1:8080)上阻塞提供核心服务 API(/chat /peers /status)。
func (s *Server) StartAPI(addr string) error {
	log.Print(i18n.T("gw.api_started", addr))
	return http.ListenAndServe(addr, s.apiMux())
}

// StartAdmin 在独立端口提供 Web 管理后台:复用同一套 API,额外挂上后台页面。
// 后台与核心服务分端口,既便于单独关闭(-admin=""),也避免多份后台相互混淆。
func (s *Server) StartAdmin(addr string) error {
	mux := s.apiMux()
	mux.HandleFunc("/", s.handleAdmin)
	log.Print(i18n.T("gw.admin_started", addr))
	return http.ListenAndServe(addr, mux)
}

type chatRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
}

type chatResponse struct {
	Response string `json:"response"`
	ServedBy string `json:"served_by"` // 处理该请求的节点 PeerID(本机或远程),方便观察路由
	Local    bool   `json:"local"`     // 是否由本机处理(便于后台标注"本机/远程")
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
		req.Model = s.resolveDefaultModel()
		if req.Model == "" {
			http.Error(w, "网络中还没有任何可用模型:本机未运行 Ollama,也没有连上能提供模型的节点", http.StatusServiceUnavailable)
			return
		}
	}

	c, code, err := s.complete(r.Context(), req.Model, req.Prompt)
	if err != nil {
		http.Error(w, err.Error(), code)
		return
	}
	writeJSON(w, chatResponse{Response: c.text, ServedBy: c.servedBy, Local: c.local})
}

// completion 是一次推理的结果:文本 + 由谁处理 + 输出 token 数。
type completion struct {
	text     string
	servedBy string
	local    bool
	tokens   int
}

// streamResult 是一次流式推理结束后的元信息(文本已通过回调逐段送出)。
type streamResult struct {
	servedBy string
	local    bool
	tokens   int
}

// complete 非流式:在 completeStream 基础上把分段文本拼起来。被 /chat 与非流式 /v1 复用。
func (s *Server) complete(ctx context.Context, model, prompt string) (completion, int, error) {
	var sb strings.Builder
	res, code, err := s.completeStream(ctx, model, prompt, func(d string) { sb.WriteString(d) })
	if err != nil {
		return completion{}, code, err
	}
	return completion{text: sb.String(), servedBy: res.servedBy, local: res.local, tokens: res.tokens}, http.StatusOK, nil
}

// completeStream 路由并流式执行一次推理(本地优先 / 否则转发),每段文本回调 onDelta。
// 路由/积分/限流等前置错误在任何 delta 之前返回(调用方可据此安全地决定是否已开始 SSE)。
func (s *Server) completeStream(ctx context.Context, model, prompt string, onDelta func(string)) (streamResult, int, error) {
	target, resolved, local := s.route(model)
	if !local && target == "" {
		// 区分"全网空空如也"与"有模型但没有你要的这个" —— 两者的排查方向完全不同
		if avail := s.availableModels(); len(avail) == 0 {
			return streamResult{}, http.StatusServiceUnavailable,
				fmt.Errorf("网络中还没有任何可用模型:本机未运行 Ollama,也没有连上能提供模型的节点")
		} else {
			return streamResult{}, http.StatusServiceUnavailable,
				fmt.Errorf("网络中暂无能跑 %s 的节点;当前可用: %v", model, avail)
		}
	}

	if local {
		if !s.node.TryAcquire() {
			return streamResult{}, http.StatusServiceUnavailable, fmt.Errorf("本节点繁忙,已达最大并发,请稍后重试")
		}
		tokens, err := s.ollama.GenerateStream(ctx, resolved, prompt, onDelta) // 本地自算不计费
		s.node.Release()
		if err != nil {
			return streamResult{}, http.StatusBadGateway, err
		}
		return streamResult{servedBy: s.node.ID(), local: true, tokens: tokens}, http.StatusOK, nil
	}

	servedBy := target.String()
	// 启用积分时:够付才放行(不透支),带上消费者签名的支付授权。
	var auth *ledger.Authorization
	if s.node.CreditsOn() {
		cost := s.node.Cost(resolved)
		selfID := s.node.ID()
		if !s.node.Ledger().CanSpend(selfID, cost) {
			return streamResult{}, http.StatusPaymentRequired, fmt.Errorf("积分不足:本次需 %d,余额 %d", cost, s.node.Ledger().Balance(selfID))
		}
		a := &ledger.Authorization{Consumer: selfID, Provider: servedBy, Model: resolved, MaxCost: cost, Nonce: ledger.NewNonce()}
		if err := a.Sign(s.node.Priv()); err != nil {
			return streamResult{}, http.StatusInternalServerError, fmt.Errorf("签名授权失败: %w", err)
		}
		auth = a
	}
	// 在途 +1,返回(无论成败)时 -1 —— 这段窗口正是心跳看不见的部分
	s.flight.add(servedBy)
	defer s.flight.done(servedBy)
	rcpt, err := p2p.RequestRemoteStream(ctx, s.node.Host, target, p2p.InferReq{Model: resolved, Prompt: prompt, Auth: auth}, onDelta)
	if err != nil {
		return streamResult{}, http.StatusBadGateway, err
	}
	tokens := 0
	if rcpt != nil { // 入账消费记录并广播(本机扣分、对方加分)
		_ = s.node.Ledger().ApplyReceipt(*rcpt)
		s.node.BroadcastReceipt(*rcpt)
		tokens = rcpt.Tokens
	}
	return streamResult{servedBy: servedBy, local: false, tokens: tokens}, http.StatusOK, nil
}

// route 选择由谁处理这次请求(能力感知,本地优先):
//  1. 本机能跑该模型且还有空闲槽位 → 本机直接算,省一次网络转发,延迟最低(适合"常驻秒回")。
//  2. 否则(本机没装该模型 / 已满 / 关了算力)→ 在能跑该模型的远程节点里,
//     选空闲度最高的;空闲度相同则选性能更强的(power 高);**仍并列则随机**。
//     空闲度 = capacity - load - 本地在途数,减去在途是为了补偿 5 秒心跳的盲区。
//  3. 远程也都满了但本机能跑(只是满)→ 回落本机,让它返回"繁忙"(比"无节点"更准确)。
//
// 这样:小模型本机秒回;本机装不下的大模型自动转给大内存机器;本机被打满时溢出到最空闲的强机(如 4090)。
//
// 同时返回 resolved —— 目标机器上该模型的实际名字(见 matchModel)。客户端写 "qwen3"、
// 对端装的是 "qwen3:14b" 时,必须拿这个实际名去调用,否则对端 Ollama 找不到模型。
// 返回 target 为空且 local=false 表示全网都没有能跑该模型的节点。
func (s *Server) route(model string) (target peer.ID, resolved string, local bool) {
	localName := matchModel(s.node.Models(), model)
	if localName != "" && s.node.Capacity()-int(s.node.Load()) > 0 {
		return target, localName, true // 本机有空闲,直接本地算
	}

	cands := make([]candidate, 0, 4)
	for _, p := range s.node.Reg.Alive(time.Now()) {
		name := matchModel(p.Models, model)
		if name == "" {
			continue
		}
		id, err := peer.Decode(p.ID)
		if err != nil {
			continue
		}
		// 扣掉本地在途:心跳还没反映出来的那部分负载
		cands = append(cands, candidate{
			id: id, resolved: name, power: p.Power,
			free: p.Capacity - p.Load - s.flight.get(p.ID),
		})
	}
	if best := bestCandidates(cands); len(best) > 0 {
		c := best[rand.IntN(len(best))] // 并列者之间随机,避免总打同一台
		return c.id, c.resolved, false
	}
	// 无空闲远程:本机能跑就回落本机(返回繁忙),否则无节点
	return target, localName, localName != ""
}

func (s *Server) handlePeers(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, s.node.Reg.Alive(time.Now()))
}

// modelProvider 是某个模型的一个可用提供方(本机或远程节点)。
type modelProvider struct {
	ID       string `json:"id"`
	Local    bool   `json:"local"`
	Load     int    `json:"load"`
	Capacity int    `json:"capacity"`
	Free     int    `json:"free"` // 空闲度,路由就是按它择优
	Hardware string `json:"hardware"`
	Power    int    `json:"power"`
}

type modelEntry struct {
	Model     string          `json:"model"`
	Providers []modelProvider `json:"providers"`
}

// handleModels 返回全网模型分布:哪些模型可用、各自由哪些节点提供、还剩多少空闲。
// 多机联调时用它一眼看清"谁装了什么",不必自己去比对 /peers 的原始数据。
func (s *Server) handleModels(w http.ResponseWriter, _ *http.Request) {
	byModel := make(map[string][]modelProvider)
	for _, m := range s.node.Models() {
		byModel[m] = append(byModel[m], modelProvider{
			ID:       s.node.ID(),
			Local:    true,
			Load:     int(s.node.Load()),
			Capacity: s.node.Capacity(),
			Free:     s.node.Capacity() - int(s.node.Load()),
			Hardware: s.node.Hardware(),
			Power:    s.node.Power(),
		})
	}
	for _, p := range s.node.Reg.Alive(time.Now()) {
		for _, m := range p.Models {
			byModel[m] = append(byModel[m], modelProvider{
				ID:       p.ID,
				Load:     p.Load,
				Capacity: p.Capacity,
				Free:     p.Capacity - p.Load,
				Hardware: p.Hardware,
				Power:    p.Power,
			})
		}
	}
	names := make([]string, 0, len(byModel))
	for m := range byModel {
		names = append(names, m)
	}
	sort.Strings(names) // 排序输出,便于两台机器上肉眼比对
	out := make([]modelEntry, 0, len(names))
	for _, m := range names {
		out = append(out, modelEntry{Model: m, Providers: byModel[m]})
	}
	writeJSON(w, out)
}

// statusResponse 是后台首页展示的"本机状态"快照。
type statusResponse struct {
	ID           string       `json:"id"`            // 本节点 PeerID
	Private      bool         `json:"private"`       // 是否私有网络模式
	Serving      bool         `json:"serving"`       // 本机是否对外提供算力
	Hardware     string       `json:"hardware"`      // 本机硬件画像
	Power        int          `json:"power"`         // 本机性能权重
	CreditsOn    bool         `json:"credits_on"`    // 是否启用积分系统(节点间结算)
	Issuer       bool         `json:"issuer"`        // 本机是否为发行方
	Balance      int          `json:"balance"`       // 本机积分余额
	Paid         bool         `json:"paid"`          // 对外是否按次收费(x402)
	Pay          x402pay.Info `json:"pay"`           // 收费参数(价格/网络/收款地址);文案由前端按自己的语言拼
	DefaultModel string       `json:"default_model"` // 不指定模型时的默认值
	Models       []string     `json:"models"`        // 本机当前对外可用的模型(关闭算力后为空)
	Load         int64        `json:"load"`          // 当前并发推理数
	Capacity     int          `json:"capacity"`      // 最大并发数
	PeerCount    int          `json:"peer_count"`    // 在线邻居数
	Addrs        []string     `json:"addrs"`         // 可接入多地址
}

func (s *Server) handleStatus(w http.ResponseWriter, _ *http.Request) {
	balance := 0
	if s.node.Ledger() != nil {
		balance = s.node.Ledger().Balance(s.node.ID())
	}
	writeJSON(w, statusResponse{
		ID:           s.node.Host.ID().String(),
		Private:      s.node.Private(),
		Serving:      s.node.Serving(),
		Hardware:     s.node.Hardware(),
		Power:        s.node.Power(),
		CreditsOn:    s.node.CreditsOn(),
		Issuer:       s.node.IsIssuer(),
		Balance:      balance,
		Paid:         s.pay.Enabled(),
		Pay:          s.pay.Info(),
		DefaultModel: s.resolveDefaultModel(),
		Models:       s.node.Models(),
		Load:         s.node.Load(),
		Capacity:     s.node.Capacity(),
		PeerCount:    len(s.node.Reg.Alive(time.Now())),
		Addrs:        s.node.FullAddrs(),
	})
}

// handleBalance 返回本机余额与全网余额表(公开)。
func (s *Server) handleBalance(w http.ResponseWriter, _ *http.Request) {
	if s.node.Ledger() == nil {
		writeJSON(w, map[string]any{"enabled": false})
		return
	}
	writeJSON(w, map[string]any{
		"enabled":  s.node.CreditsOn(),
		"id":       s.node.ID(),
		"balance":  s.node.Ledger().Balance(s.node.ID()),
		"balances": s.node.Ledger().Balances(),
	})
}

// handleLedger 返回全量账本流水(公开,人人可下载、可独立验签重算)。
func (s *Server) handleLedger(w http.ResponseWriter, _ *http.Request) {
	if s.node.Ledger() == nil {
		writeJSON(w, []any{})
		return
	}
	writeJSON(w, s.node.Ledger().Entries())
}

type grantRequest struct {
	To     string `json:"to"`
	Amount int    `json:"amount"`
	Reason string `json:"reason"`
}

// handleGrant 由发行方手动增发(后台"加分");仅发行方可用。
func (s *Server) handleGrant(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "仅支持 POST", http.StatusMethodNotAllowed)
		return
	}
	if !s.node.IsIssuer() {
		http.Error(w, "本节点不是发行方,无权增发", http.StatusForbidden)
		return
	}
	var req grantRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "请求体不是合法 JSON", http.StatusBadRequest)
		return
	}
	if req.To == "" || req.Amount <= 0 {
		http.Error(w, "to 不能为空且 amount 必须为正", http.StatusBadRequest)
		return
	}
	if req.Reason == "" {
		req.Reason = ledger.ReasonManual
	}
	if err := s.node.Grant(req.To, req.Amount, req.Reason); err != nil {
		http.Error(w, "增发失败: "+err.Error(), http.StatusInternalServerError)
		return
	}
	log.Print(i18n.T("ledger.granted", req.Amount, req.To, req.Reason))
	writeJSON(w, map[string]bool{"ok": true})
}

type servingRequest struct {
	Enabled bool `json:"enabled"`
}

// handleServing 运行时开关本机算力:关闭后本机不再本地推理也不再替别人算,
// /chat 请求会被强制转发给网络里能跑该模型的远程节点(方便测试去中心化推理)。
func (s *Server) handleServing(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "仅支持 POST", http.StatusMethodNotAllowed)
		return
	}
	var req servingRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "请求体不是合法 JSON", http.StatusBadRequest)
		return
	}
	s.node.SetServing(req.Enabled)
	if req.Enabled {
		log.Print(i18n.T("gw.serving_on"))
	} else {
		log.Print(i18n.T("gw.serving_off"))
	}
	writeJSON(w, map[string]bool{"serving": req.Enabled})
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

// inflight 记录"已转发出去但还没返回"的请求数,按目标节点计。
//
// 为什么需要它:节点的 load 来自 5 秒一次的心跳。在这 5 秒的盲区里,
// 所有新请求看到的都是同一个"最空闲"节点,于是全部涌过去 —— 等心跳更新时
// 那台早就过载了。本地在途计数把这段盲区补上,让连续几个请求能自然分散开。
type inflight struct {
	mu sync.Mutex
	n  map[string]int
}

func newInflight() *inflight { return &inflight{n: make(map[string]int)} }

func (f *inflight) add(id string) {
	f.mu.Lock()
	f.n[id]++
	f.mu.Unlock()
}

func (f *inflight) done(id string) {
	f.mu.Lock()
	if f.n[id] <= 1 {
		delete(f.n, id) // 归零就删掉,别让 map 随节点来去无限增长
	} else {
		f.n[id]--
	}
	f.mu.Unlock()
}

func (f *inflight) get(id string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n[id]
}

// candidate 是一个能跑目标模型的远程节点。
type candidate struct {
	id       peer.ID
	resolved string // 该节点上这个模型的实际名字
	free     int    // 空闲度(已扣除本地在途计数)
	power    int
}

// bestCandidates 返回并列最优的候选:空闲度最高,平局再比 power。
// 返回的是**全部并列者**而不是单个 —— 调用方从中随机取一个,
// 避免条件相同的几台机器里总是同一台被选中。
//
// 之前这里靠 Go map 遍历顺序的随机性来"打散",那是运行时实现的副作用,
// 既不明确也只在完全平局时才生效。
func bestCandidates(cands []candidate) []candidate {
	var best []candidate
	bestFree, bestPower := 0, -1
	for _, c := range cands {
		if c.free <= 0 {
			continue
		}
		switch {
		case c.free > bestFree || (c.free == bestFree && c.power > bestPower):
			bestFree, bestPower = c.free, c.power
			best = []candidate{c}
		case c.free == bestFree && c.power == bestPower:
			best = append(best, c)
		}
	}
	return best
}

// pickModel 在客户端没指定模型时挑一个默认值:
// 本机有模型就用本机的(排序后取第一个,保证每次结果一致,省一次网络转发),
// 本机没有(纯网关)就用全网可用模型的第一个;都没有返回空串。
//
// 之所以不硬编码某个具体模型名:纯网关节点本机没有任何模型,
// 硬编码的默认值它自己跑不了、网络里也未必有,结果是所有不指定模型的请求都 503。
func pickModel(local, all []string) string {
	if len(local) > 0 {
		s := append([]string(nil), local...)
		sort.Strings(s)
		return s[0]
	}
	if len(all) > 0 {
		return all[0] // availableModels() 已排序去重
	}
	return ""
}

// resolveDefaultModel 返回本次请求该用的默认模型。
// 显式配了 -model 就尊重它;否则按 pickModel 自动挑。
func (s *Server) resolveDefaultModel() string {
	if s.defaultModel != "" {
		return s.defaultModel
	}
	return pickModel(s.node.Models(), s.availableModels())
}

// matchModel 在一批模型里找出与 want 对应的实际模型名,返回空串表示跑不了。
//
// Ollama 的模型名带 tag(如 qwen3:14b),而客户端常常只写 qwen3。跨机器时两台
// 装的 tag 往往不同,精确匹配会直接判定"全网没有该模型"。匹配顺序:
// 完全相同 → want:latest → 以 "want:" 开头(取字典序最小,保证每次结果一致)。
// want 已带 tag 时只认精确匹配——用户指定了版本,不能悄悄换成别的版本。
func matchModel(models []string, want string) string {
	for _, m := range models {
		if m == want {
			return m
		}
	}
	if strings.Contains(want, ":") {
		return ""
	}
	prefix := want + ":"
	best := ""
	for _, m := range models {
		if m == want+":latest" {
			return m
		}
		if strings.HasPrefix(m, prefix) && (best == "" || m < best) {
			best = m
		}
	}
	return best
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
