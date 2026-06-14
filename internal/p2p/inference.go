package p2p

import (
	"context"
	"encoding/json"
	"fmt"

	"demodel/internal/ledger"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
)

// InferenceProtocol 是节点之间转发推理请求用的自定义协议 ID。
const InferenceProtocol protocol.ID = "/demodel/inference/1.0.0"

// InferReq / InferResp 是节点间转发推理时在 stream 上传输的消息。
type InferReq struct {
	Model  string                `json:"model"`
	Prompt string                `json:"prompt"`
	Auth   *ledger.Authorization `json:"auth,omitempty"` // 启用积分时携带:消费者签名的支付授权
}

type InferResp struct {
	Response string          `json:"response"`
	Error    string          `json:"error,omitempty"`
	Receipt  *ledger.Receipt `json:"receipt,omitempty"` // 启用积分时返回:提供者签名的结算回执
}

// LocalGenerator 抽象"本地出推理结果"的能力,解耦 p2p 与 ollama。
// 返回文本与输出 token 数(计量用)。实现方为 ollama.Client。
type LocalGenerator interface {
	Generate(ctx context.Context, model, prompt string) (string, int, error)
}

// RegisterInferenceHandler 让本节点能响应其他节点转发来的推理请求:
// 收到 stream → 解析请求 → 调本地模型 → (启用积分时)签发结算回执 → 写回结果。
func (n *Node) RegisterInferenceHandler(gen LocalGenerator) {
	n.Host.SetStreamHandler(InferenceProtocol, func(s network.Stream) {
		defer s.Close()

		var req InferReq
		if err := json.NewDecoder(s).Decode(&req); err != nil {
			writeResp(s, InferResp{Error: "解析请求失败: " + err.Error()})
			return
		}

		// 本机已关闭算力:不替别人算。
		if !n.Serving() {
			writeResp(s, InferResp{Error: "该节点已关闭算力"})
			return
		}

		// 启用积分时,校验这张授权确实是开给本机的。
		if n.CreditsOn() && req.Auth != nil && req.Auth.Provider != n.ID() {
			writeResp(s, InferResp{Error: "授权对象与本节点不符"})
			return
		}

		// 限流:已达最大并发则拒绝。
		if !n.TryAcquire() {
			writeResp(s, InferResp{Error: "节点繁忙,已达最大并发"})
			return
		}
		text, tokens, err := gen.Generate(context.Background(), req.Model, req.Prompt)
		n.Release()
		if err != nil {
			writeResp(s, InferResp{Error: err.Error()})
			return
		}

		writeResp(s, InferResp{Response: text, Receipt: n.issueReceipt(req, tokens)})
	})
}

// issueReceipt 在启用积分且带了合法授权时,生成并入账一张提供者签名的回执;否则返回 nil。
func (n *Node) issueReceipt(req InferReq, tokens int) *ledger.Receipt {
	if !n.CreditsOn() || req.Auth == nil {
		return nil
	}
	cost := n.Cost(req.Model)
	if cost > req.Auth.MaxCost {
		cost = req.Auth.MaxCost // 不超过消费者授权上限
	}
	r := ledger.Receipt{Auth: *req.Auth, Cost: cost, Tokens: tokens}
	if err := r.Sign(n.priv); err != nil {
		return nil
	}
	if err := n.led.ApplyReceipt(r); err != nil {
		return nil
	}
	n.broadcastLedger(ledgerMsg{Receipt: &r})
	return &r
}

// RequestRemote 把一次推理请求转发给指定的远程节点,返回结果与(可能的)结算回执。
func RequestRemote(ctx context.Context, h host.Host, target peer.ID, req InferReq) (string, *ledger.Receipt, error) {
	s, err := h.NewStream(ctx, target, InferenceProtocol)
	if err != nil {
		return "", nil, fmt.Errorf("连接远程节点失败: %w", err)
	}
	defer s.Close()

	if err := json.NewEncoder(s).Encode(req); err != nil {
		return "", nil, err
	}

	var resp InferResp
	if err := json.NewDecoder(s).Decode(&resp); err != nil {
		return "", nil, err
	}
	if resp.Error != "" {
		return "", nil, fmt.Errorf("远程节点报错: %s", resp.Error)
	}
	return resp.Response, resp.Receipt, nil
}

func writeResp(s network.Stream, resp InferResp) {
	_ = json.NewEncoder(s).Encode(resp)
}
