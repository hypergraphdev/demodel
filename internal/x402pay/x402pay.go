// Package x402pay 用 x402 协议给网关的推理接口加一道"按次付费"闸门。
//
// 面向的是**外部 C 端客户端**付费调用本节点算力。节点之间的互相结算走
// internal/ledger 的签名积分账本 —— 两者对应设计上的双层信任模型:
// 对内(彼此认识)用轻量哈希链,对外(陌生人)才需要链上真金结算。
//
// 三个设计要点:
//  1. **默认关闭**。不显式开启就是免费共享,行为与之前完全一致,不强制收费。
//  2. **只拦推理接口**。元数据(/status /peers /models)与公开账本(/ledger /balance)永远免费。
//  3. **先结算,再推理**。x402 要把结算结果写进 PAYMENT-RESPONSE 响应头,而流式推理
//     一旦开始写 body 就再也发不出 header 了;况且推理"算了就没法退货",预付更合理。
//
// 协议实现委托给官方 SDK(github.com/x402-foundation/x402/go),因此 header 名
// (PAYMENT-REQUIRED / PAYMENT-SIGNATURE / PAYMENT-RESPONSE)与 PaymentRequirements
// 等结构严格跟随规范 v2,不自行发明。
package x402pay

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/hypergraphdev/demodel/internal/i18n"

	x402 "github.com/x402-foundation/x402/go"
	x402http "github.com/x402-foundation/x402/go/http"
	evmserver "github.com/x402-foundation/x402/go/mechanisms/evm/exact/server"
)

// 默认值面向测试网:不配也能拿测试币跑通全流程,不会误碰真钱。
const (
	// DefaultNetwork 是 Base Sepolia 测试网(CAIP-2)。x402 生态的 EVM 测试网就是它,
	// 以太坊主 Sepolia 不在官方支持列表里。
	DefaultNetwork = "eip155:84532"
	// DefaultFacilitator 是官方测试网 facilitator;主网为 https://facilitator.coinbase.com。
	DefaultFacilitator = "https://x402.org/facilitator"
	// DefaultPrice 是单次调用价格。Stage 1 计费口径是"每请求一口价"。
	DefaultPrice = "$0.001"

	schemeExact = "exact"
)

// Config 是收费模式的配置。Enabled 为 false 时其余字段全部无意义。
type Config struct {
	Enabled     bool
	PayTo       string // 收款 EVM 地址(0x...);启用收费时必填
	Price       string // 单次价格,如 "$0.001"
	Network     string // CAIP-2 网络标识
	Facilitator string // facilitator 服务地址
}

// Gate 是套在 HTTP handler 外面的付费闸门。
// **零值/nil 表示免费模式** —— Protect 会直接返回原 handler,不产生任何开销。
type Gate struct {
	srv *x402http.HTTPServer
	cfg Config
}

// New 构造付费闸门。cfg.Enabled 为 false 时返回 (nil, nil) —— 免费模式,
// 调用方无需分支判断,nil 上的 Protect 是安全的直通。
// protected 是需要收费的路由,格式为 "POST /chat" 这样的 "方法 路径"。
func New(ctx context.Context, cfg Config, protected []string) (*Gate, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	if cfg.PayTo == "" {
		return nil, fmt.Errorf("启用 x402 收费必须提供收款地址(-pay-to)")
	}
	if !strings.HasPrefix(cfg.PayTo, "0x") {
		return nil, fmt.Errorf("收款地址应是 0x 开头的 EVM 地址,当前为 %q", cfg.PayTo)
	}
	if cfg.Network == "" {
		cfg.Network = DefaultNetwork
	}
	if cfg.Facilitator == "" {
		cfg.Facilitator = DefaultFacilitator
	}
	if cfg.Price == "" {
		cfg.Price = DefaultPrice
	}
	if len(protected) == 0 {
		return nil, fmt.Errorf("没有指定需要收费的接口")
	}

	network := x402.Network(cfg.Network)
	routes := make(x402http.RoutesConfig, len(protected))
	for _, r := range protected {
		routes[r] = x402http.RouteConfig{
			Accepts: x402http.PaymentOptions{{
				Scheme:  schemeExact,
				PayTo:   cfg.PayTo,
				Price:   cfg.Price,
				Network: network,
			}},
			Description: "demodel 去中心化 AI 推理",
			MimeType:    "application/json",
		}
	}

	fac := x402http.NewHTTPFacilitatorClient(&x402http.FacilitatorConfig{URL: cfg.Facilitator})
	srv := x402http.NewServer(routes,
		x402.WithFacilitatorClient(fac),
		x402.WithSchemeServer(network, evmserver.NewExactEvmScheme()),
	)
	if err := srv.Initialize(ctx); err != nil {
		return nil, fmt.Errorf("初始化 x402 服务端失败: %w", err)
	}
	return &Gate{srv: srv, cfg: cfg}, nil
}

// Describe 返回一行可读的收费状态,给**启动日志**用(跟随 -lang)。
// 注意别把它塞进 API 响应:Web 后台有自己的语言设置,两者可能不一致 ——
// 接口那边用 Info() 拿结构化字段,由前端自己拼文案。
func (g *Gate) Describe() string {
	if g == nil {
		return i18n.T("billing.free")
	}
	return i18n.T("billing.on", g.cfg.Price, g.cfg.Network, g.cfg.PayTo)
}

// Info 是收费配置的结构化快照,供 /status 返回给前端自行渲染。
type Info struct {
	Price   string `json:"price"`
	Network string `json:"network"`
	PayTo   string `json:"pay_to"`
}

// Info 返回当前收费参数;免费模式返回零值。
func (g *Gate) Info() Info {
	if g == nil {
		return Info{}
	}
	return Info{Price: g.cfg.Price, Network: g.cfg.Network, PayTo: g.cfg.PayTo}
}

// Enabled 报告是否处于收费模式。
func (g *Gate) Enabled() bool { return g != nil }

// Protect 给 handler 套上付费闸门。免费模式(g == nil)直接返回原 handler。
//
// 流程:无 PAYMENT-SIGNATURE → 402 + PAYMENT-REQUIRED(报价);
// 带了 → 验签 → 结算 → 写 PAYMENT-RESPONSE → 才真正执行推理。
func (g *Gate) Protect(next http.HandlerFunc) http.HandlerFunc {
	if g == nil {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		reqCtx := x402http.HTTPRequestContext{
			Adapter:       adapter{r: r},
			Path:          r.URL.Path,
			Method:        r.Method,
			PaymentHeader: r.Header.Get("PAYMENT-SIGNATURE"),
		}
		// 该路由没配收费(如 OPTIONS 预检)就直接放过。
		if !g.srv.RequiresPayment(reqCtx) {
			next(w, r)
			return
		}

		res := g.srv.ProcessHTTPRequest(r.Context(), reqCtx, nil)
		switch res.Type {
		case x402http.ResultNoPaymentRequired:
			next(w, r)

		case x402http.ResultPaymentVerified:
			// 验签通过。**先落账再干活**:结算成功才推理,且此时还能写响应头。
			st := g.srv.ProcessSettlement(r.Context(), *res.PaymentPayload, *res.PaymentRequirements,
				nil, nil, res.DeclaredExtensions)
			if st == nil || !st.Success {
				reason := "结算失败"
				if st != nil && st.ErrorReason != "" {
					reason = st.ErrorReason
				}
				if st != nil && st.Response != nil {
					writeInstructions(w, st.Response)
					return
				}
				http.Error(w, "x402 "+reason, http.StatusPaymentRequired)
				return
			}
			for k, v := range st.Headers { // PAYMENT-RESPONSE 等
				w.Header().Set(k, v)
			}
			next(w, r)

		default: // 需要付款 / 付款有误:把 SDK 生成的 402 指令原样发出
			if res.Response != nil {
				writeInstructions(w, res.Response)
				return
			}
			http.Error(w, "需要支付", http.StatusPaymentRequired)
		}
	}
}

// writeInstructions 把 SDK 给出的响应指令落成真实 HTTP 响应
// (402 报价、付款错误、或浏览器访问时的收费页)。
func writeInstructions(w http.ResponseWriter, ins *x402http.HTTPResponseInstructions) {
	for k, v := range ins.Headers {
		w.Header().Set(k, v)
	}
	status := ins.Status
	if status == 0 {
		status = http.StatusPaymentRequired
	}
	if ins.IsHTML {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		if s, ok := ins.Body.(string); ok {
			_, _ = w.Write([]byte(s))
		}
		return
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(status)
	if ins.Body != nil {
		_ = json.NewEncoder(w).Encode(ins.Body)
	}
}

// adapter 把 *http.Request 适配成 SDK 需要的 HTTPAdapter。
// SDK 只提供了 gin 中间件,net/http 得自己接这一层。
type adapter struct{ r *http.Request }

func (a adapter) GetHeader(name string) string { return a.r.Header.Get(name) }
func (a adapter) GetMethod() string            { return a.r.Method }
func (a adapter) GetPath() string              { return a.r.URL.Path }
func (a adapter) GetAcceptHeader() string      { return a.r.Header.Get("Accept") }
func (a adapter) GetUserAgent() string         { return a.r.UserAgent() }

// GetURL 拼出完整 URL:服务端拿到的 r.URL 不带 scheme 与 host,
// 而 x402 的 resource 字段需要一个可标识资源的绝对地址。
func (a adapter) GetURL() string {
	scheme := "http"
	if a.r.TLS != nil {
		scheme = "https"
	}
	if p := a.r.Header.Get("X-Forwarded-Proto"); p != "" {
		scheme = p
	}
	host := a.r.Host
	if host == "" {
		host = "localhost"
	}
	return scheme + "://" + host + a.r.URL.RequestURI()
}
