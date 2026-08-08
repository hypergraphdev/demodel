package gateway

import "testing"

// TestMatchModel 覆盖跨机器路由最容易踩的坑:客户端只写 "qwen3",
// 而各台机器装的 tag 各不相同。匹配错会直接变成 503 或调用到错误的模型。
func TestMatchModel(t *testing.T) {
	cases := []struct {
		name   string
		models []string
		want   string
		expect string
	}{
		{"完全相同优先", []string{"qwen3:14b", "qwen3:8b"}, "qwen3:14b", "qwen3:14b"},
		{"裸名补 latest", []string{"qwen3:14b", "qwen3:latest"}, "qwen3", "qwen3:latest"},
		{"无 latest 时取字典序最小,保证每次一致", []string{"qwen3:8b", "qwen3:14b"}, "qwen3", "qwen3:14b"},
		{"裸名唯一候选", []string{"gemma4:12b"}, "gemma4", "gemma4:12b"},
		{"指定了 tag 就不许换版本", []string{"qwen3:8b"}, "qwen3:14b", ""},
		{"全网没有该模型", []string{"gemma4:12b"}, "llama3", ""},
		{"空模型列表(纯网关模式)", nil, "qwen3", ""},
		{"前缀相近但不是同一模型", []string{"qwen3-coder:7b"}, "qwen3", ""},
		{"模型名本身不带 tag 且精确命中", []string{"qwen3"}, "qwen3", "qwen3"},
		{"多模型共存互不干扰", []string{"gemma4:12b", "qwen3:14b"}, "gemma4", "gemma4:12b"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := matchModel(c.models, c.want); got != c.expect {
				t.Errorf("matchModel(%v, %q) = %q, 期望 %q", c.models, c.want, got, c.expect)
			}
		})
	}
}
