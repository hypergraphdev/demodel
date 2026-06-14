// Package ollama 封装对本地 Ollama HTTP API 的调用。
// 节点的"算力"最终都落到这里:调本机的 gemma4:12b 出推理结果。
package ollama

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Client 是一个极简的 Ollama 调用器。
type Client struct {
	baseURL string
	http    *http.Client
}

// New 创建一个指向 baseURL(如 http://localhost:11434)的客户端。
func New(baseURL string) *Client {
	return &Client{
		baseURL: baseURL,
		http:    &http.Client{Timeout: 5 * time.Minute},
	}
}

type generateRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
	Stream bool   `json:"stream"`
}

type generateResponse struct {
	Response  string `json:"response"`
	Done      bool   `json:"done"`       // 流式时标记最后一帧
	EvalCount int    `json:"eval_count"` // 输出 token 数,用于计量(在最后一帧)
}

// GenerateStream 流式推理:每产生一段文本就回调 onChunk,返回输出 token 数。
// Ollama 以 NDJSON 逐帧返回(stream=true),最后一帧带 done 与 eval_count。
func (c *Client) GenerateStream(ctx context.Context, model, prompt string, onChunk func(string)) (int, error) {
	body, err := json.Marshal(generateRequest{Model: model, Prompt: prompt, Stream: true})
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/generate", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("调用 ollama 失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		return 0, fmt.Errorf("ollama 返回 %d: %s", resp.StatusCode, string(data))
	}

	dec := json.NewDecoder(resp.Body)
	tokens := 0
	for {
		var msg generateResponse
		if err := dec.Decode(&msg); err != nil {
			if err == io.EOF {
				break
			}
			return tokens, err
		}
		if msg.Response != "" && onChunk != nil {
			onChunk(msg.Response)
		}
		if msg.EvalCount > 0 {
			tokens = msg.EvalCount
		}
		if msg.Done {
			break
		}
	}
	return tokens, nil
}

// Generate 用指定模型对 prompt 做一次非流式推理,返回完整文本与输出 token 数。
func (c *Client) Generate(ctx context.Context, model, prompt string) (string, int, error) {
	body, err := json.Marshal(generateRequest{Model: model, Prompt: prompt, Stream: false})
	if err != nil {
		return "", 0, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/generate", bytes.NewReader(body))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("调用 ollama 失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		return "", 0, fmt.Errorf("ollama 返回 %d: %s", resp.StatusCode, string(data))
	}

	var out generateResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", 0, err
	}
	return out.Response, out.EvalCount, nil
}

// Models 返回本机已安装的模型名列表,用于向网络广播"我能跑什么"。
func (c *Client) Models(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/tags", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var out struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(out.Models))
	for _, m := range out.Models {
		names = append(names, m.Name)
	}
	return names, nil
}
