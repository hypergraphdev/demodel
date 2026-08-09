package p2p

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"time"

	"github.com/hypergraphdev/demodel/internal/i18n"
	"github.com/hypergraphdev/demodel/internal/ledger"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
)

// InferenceProtocol 是节点之间转发推理请求用的协议 ID。
// v2:响应改为流式帧(逐 token 透传);与 v1 不兼容,需全网一起升级。
const InferenceProtocol protocol.ID = "/demodel/inference/2.0.0"

// InferReq 是发起方在 stream 上先写入的请求。
type InferReq struct {
	Model  string                `json:"model"`
	Prompt string                `json:"prompt"`
	Auth   *ledger.Authorization `json:"auth,omitempty"` // 启用积分时携带:消费者签名的支付授权
}

// inferFrame 是提供者流式返回的一帧:增量文本,或最后一帧(done + 回执),或错误。
type inferFrame struct {
	Delta   string          `json:"delta,omitempty"`
	Done    bool            `json:"done,omitempty"`
	Error   string          `json:"error,omitempty"`
	Receipt *ledger.Receipt `json:"receipt,omitempty"`
}

// LocalGenerator 抽象"本地流式出推理结果"的能力,解耦 p2p 与 ollama。
// 每段文本回调 onChunk,返回输出 token 数。实现方为 ollama.Client。
type LocalGenerator interface {
	GenerateStream(ctx context.Context, model, prompt string, onChunk func(string)) (int, error)
}

// RegisterInferenceHandler 让本节点能响应转发来的推理请求:
// 解析请求 → 边算边把 token 以帧流式写回 → 最后一帧附结算回执(启用积分时)。
func (n *Node) RegisterInferenceHandler(gen LocalGenerator) {
	n.Host.SetStreamHandler(InferenceProtocol, func(s network.Stream) {
		defer s.Close()
		enc := json.NewEncoder(s)
		// 谁在调用本机 —— 每条日志都带上,否则"别人用了我的算力"这件事在终端里完全看不见。
		caller := s.Conn().RemotePeer().String()

		var req InferReq
		if err := json.NewDecoder(s).Decode(&req); err != nil {
			log.Print(i18n.T("infer.rejected", caller, err))
			_ = enc.Encode(inferFrame{Error: "解析请求失败: " + err.Error()})
			return
		}
		if !n.Serving() {
			log.Print(i18n.T("infer.rejected", caller, "serving disabled"))
			_ = enc.Encode(inferFrame{Error: "该节点已关闭算力"})
			return
		}
		if n.CreditsOn() && req.Auth != nil && req.Auth.Provider != n.ID() {
			log.Print(i18n.T("infer.rejected", caller, "authorization targets another node"))
			_ = enc.Encode(inferFrame{Error: "授权对象与本节点不符"})
			return
		}
		if !n.TryAcquire() {
			log.Print(i18n.T("infer.rejected", caller, "busy: max concurrency reached"))
			_ = enc.Encode(inferFrame{Error: "节点繁忙,已达最大并发"})
			return
		}

		log.Print(i18n.T("infer.recv", caller, req.Model))
		start := time.Now()
		tokens, err := gen.GenerateStream(context.Background(), req.Model, req.Prompt, func(delta string) {
			_ = enc.Encode(inferFrame{Delta: delta})
		})
		n.Release()
		if err != nil {
			log.Print(i18n.T("infer.failed", caller, req.Model, err))
			_ = enc.Encode(inferFrame{Error: err.Error()})
			return
		}

		rcpt := n.issueReceipt(req, tokens)
		earned := ""
		if rcpt != nil {
			earned = i18n.T("infer.paid", rcpt.Cost)
		}
		log.Print(i18n.T("infer.done", caller, req.Model, tokens, time.Since(start).Round(time.Millisecond), earned))
		_ = enc.Encode(inferFrame{Done: true, Receipt: rcpt})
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

// RequestRemoteStream 把推理请求转发给远程节点,边收边回调 onDelta;结束返回结算回执。
func RequestRemoteStream(ctx context.Context, h host.Host, target peer.ID, req InferReq, onDelta func(string)) (*ledger.Receipt, error) {
	s, err := h.NewStream(ctx, target, InferenceProtocol)
	if err != nil {
		return nil, fmt.Errorf("连接远程节点失败: %w", err)
	}
	defer s.Close()

	if err := json.NewEncoder(s).Encode(req); err != nil {
		return nil, err
	}

	dec := json.NewDecoder(s)
	for {
		var f inferFrame
		if err := dec.Decode(&f); err != nil {
			if err == io.EOF {
				return nil, fmt.Errorf("远程流意外结束")
			}
			return nil, err
		}
		if f.Error != "" {
			return nil, fmt.Errorf("远程节点报错: %s", f.Error)
		}
		if f.Delta != "" && onDelta != nil {
			onDelta(f.Delta)
		}
		if f.Done {
			return f.Receipt, nil
		}
	}
}
