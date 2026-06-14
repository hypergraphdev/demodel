package p2p

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
)

// InferenceProtocol 是节点之间转发推理请求用的自定义协议 ID。
const InferenceProtocol protocol.ID = "/demodel/inference/1.0.0"

// InferReq / InferResp 是节点间转发推理时在 stream 上传输的消息。
type InferReq struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
}

type InferResp struct {
	Response string `json:"response"`
	Error    string `json:"error,omitempty"`
}

// LocalGenerator 抽象"本地出推理结果"的能力,解耦 p2p 与 ollama。
// 实现方为 ollama.Client(只要满足这个方法签名即可)。
type LocalGenerator interface {
	Generate(ctx context.Context, model, prompt string) (string, error)
}

// RegisterInferenceHandler 让本节点能响应其他节点转发来的推理请求:
// 收到 stream → 解析请求 → 调本地模型 → 写回结果。
// 转发来的请求同样计入本地负载,这样网络看到的空闲度才准确。
func (n *Node) RegisterInferenceHandler(gen LocalGenerator) {
	n.Host.SetStreamHandler(InferenceProtocol, func(s network.Stream) {
		defer s.Close()

		var req InferReq
		if err := json.NewDecoder(s).Decode(&req); err != nil {
			writeResp(s, InferResp{Error: "解析请求失败: " + err.Error()})
			return
		}

		// 本机已关闭算力:不替别人算,直接拒绝转发来的请求。
		if !n.Serving() {
			writeResp(s, InferResp{Error: "该节点已关闭算力"})
			return
		}

		// 限流:已达最大并发则拒绝,防止被刷爆。
		if !n.TryAcquire() {
			writeResp(s, InferResp{Error: "节点繁忙,已达最大并发"})
			return
		}
		text, err := gen.Generate(context.Background(), req.Model, req.Prompt)
		n.Release()
		if err != nil {
			writeResp(s, InferResp{Error: err.Error()})
			return
		}
		writeResp(s, InferResp{Response: text})
	})
}

// RequestRemote 把一次推理请求转发给指定的远程节点,并等待结果。
func RequestRemote(ctx context.Context, h host.Host, target peer.ID, req InferReq) (string, error) {
	s, err := h.NewStream(ctx, target, InferenceProtocol)
	if err != nil {
		return "", fmt.Errorf("连接远程节点失败: %w", err)
	}
	defer s.Close()

	if err := json.NewEncoder(s).Encode(req); err != nil {
		return "", err
	}

	var resp InferResp
	if err := json.NewDecoder(s).Decode(&resp); err != nil {
		return "", err
	}
	if resp.Error != "" {
		return "", fmt.Errorf("远程节点报错: %s", resp.Error)
	}
	return resp.Response, nil
}

func writeResp(s network.Stream, resp InferResp) {
	_ = json.NewEncoder(s).Encode(resp)
}
