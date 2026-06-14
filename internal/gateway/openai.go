package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"demodel/internal/ledger"
)

// 一组最小可用的 OpenAI 兼容类型(/v1/chat/completions、/v1/models)。
// 目标:Cursor / Open WebUI / openai SDK 等填上 baseURL + api-key 即可直接用。

type oaiMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type oaiChatRequest struct {
	Model    string       `json:"model"`
	Messages []oaiMessage `json:"messages"`
	Stream   bool         `json:"stream"`
}

type oaiChoice struct {
	Index        int        `json:"index"`
	Message      oaiMessage `json:"message"`
	FinishReason string     `json:"finish_reason"`
}

type oaiUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type oaiChatResponse struct {
	ID      string      `json:"id"`
	Object  string      `json:"object"`
	Created int64       `json:"created"`
	Model   string      `json:"model"`
	Choices []oaiChoice `json:"choices"`
	Usage   oaiUsage    `json:"usage"`
}

// handleOpenAIChat 兼容 POST /v1/chat/completions(支持 stream)。
func (s *Server) handleOpenAIChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "仅支持 POST", http.StatusMethodNotAllowed)
		return
	}
	var req oaiChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		oaiError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	if len(req.Messages) == 0 {
		oaiError(w, http.StatusBadRequest, "messages 不能为空")
		return
	}
	if req.Model == "" {
		req.Model = s.defaultModel
	}

	c, code, err := s.complete(r.Context(), req.Model, flattenMessages(req.Messages))
	if err != nil {
		oaiError(w, code, err.Error())
		return
	}

	id := "chatcmpl-" + ledger.NewNonce()
	created := time.Now().Unix()
	if req.Stream {
		s.streamOpenAI(w, id, created, req.Model, c.text)
		return
	}
	writeJSON(w, oaiChatResponse{
		ID:      id,
		Object:  "chat.completion",
		Created: created,
		Model:   req.Model,
		Choices: []oaiChoice{{Index: 0, Message: oaiMessage{Role: "assistant", Content: c.text}, FinishReason: "stop"}},
		Usage:   oaiUsage{CompletionTokens: c.tokens, TotalTokens: c.tokens},
	})
}

// --- 流式(SSE)---
// 注:底层推理目前是非流式的,这里把已得到的完整结果以 SSE 形式发出(角色块 + 内容块 + 结束),
// 让要求 stream 的客户端正常工作。逐 token 真流式留待后续。

type oaiDelta struct {
	Role    string `json:"role,omitempty"`
	Content string `json:"content,omitempty"`
}

type oaiChunkChoice struct {
	Index        int      `json:"index"`
	Delta        oaiDelta `json:"delta"`
	FinishReason *string  `json:"finish_reason"`
}

type oaiChunk struct {
	ID      string           `json:"id"`
	Object  string           `json:"object"`
	Created int64            `json:"created"`
	Model   string           `json:"model"`
	Choices []oaiChunkChoice `json:"choices"`
}

func (s *Server) streamOpenAI(w http.ResponseWriter, id string, created int64, model, text string) {
	flusher, ok := w.(http.Flusher)
	if !ok { // 不支持流式则退回普通 JSON
		writeJSON(w, oaiChatResponse{
			ID: id, Object: "chat.completion", Created: created, Model: model,
			Choices: []oaiChoice{{Index: 0, Message: oaiMessage{Role: "assistant", Content: text}, FinishReason: "stop"}},
		})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	send := func(delta oaiDelta, finish *string) {
		chunk := oaiChunk{ID: id, Object: "chat.completion.chunk", Created: created, Model: model,
			Choices: []oaiChunkChoice{{Index: 0, Delta: delta, FinishReason: finish}}}
		b, _ := json.Marshal(chunk)
		fmt.Fprintf(w, "data: %s\n\n", b)
		flusher.Flush()
	}
	send(oaiDelta{Role: "assistant"}, nil)
	send(oaiDelta{Content: text}, nil)
	stop := "stop"
	send(oaiDelta{}, &stop)
	fmt.Fprint(w, "data: [DONE]\n\n")
	flusher.Flush()
}

// handleOpenAIModels 兼容 GET /v1/models:返回网络中可用的模型(本机 ∪ 邻居)。
func (s *Server) handleOpenAIModels(w http.ResponseWriter, _ *http.Request) {
	type model struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Created int64  `json:"created"`
		OwnedBy string `json:"owned_by"`
	}
	data := make([]model, 0)
	for _, m := range s.availableModels() {
		data = append(data, model{ID: m, Object: "model", OwnedBy: "demodel"})
	}
	writeJSON(w, map[string]any{"object": "list", "data": data})
}

// availableModels 返回本机与所有在线邻居能跑的模型并集(排序去重)。
func (s *Server) availableModels() []string {
	set := make(map[string]bool)
	for _, m := range s.node.Models() {
		set[m] = true
	}
	for _, p := range s.node.Reg.Alive(time.Now()) {
		for _, m := range p.Models {
			set[m] = true
		}
	}
	out := make([]string, 0, len(set))
	for m := range set {
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}

// flattenMessages 把多轮消息拍平成单条 prompt(底层走 Ollama /api/generate)。
// 单条消息直接用其内容;多条则按角色拼接,末尾留 "Assistant:" 提示续写。
func flattenMessages(msgs []oaiMessage) string {
	if len(msgs) == 1 {
		return msgs[0].Content
	}
	var b strings.Builder
	for _, m := range msgs {
		switch m.Role {
		case "system":
			b.WriteString(m.Content + "\n\n")
		case "assistant":
			b.WriteString("Assistant: " + m.Content + "\n")
		default:
			b.WriteString("User: " + m.Content + "\n")
		}
	}
	b.WriteString("Assistant:")
	return b.String()
}

// oaiError 以 OpenAI 的错误结构返回。
func oaiError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{"message": msg, "type": "demodel_error"},
	})
}
