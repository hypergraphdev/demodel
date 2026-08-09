package gateway

import (
	"sort"
	"testing"

	"github.com/libp2p/go-libp2p/core/peer"
)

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

// TestPickModel 覆盖"客户端不指定模型"时的默认值选取。
// 这里曾经硬编码 gemma4:12b —— 纯网关节点本机没有它、网络里也未必有,
// 于是所有不带 model 的请求一律 503,而"本机不必装 Ollama"恰恰是本项目的设计前提。
func TestPickModel(t *testing.T) {
	cases := []struct {
		name       string
		local, all []string
		expect     string
	}{
		{"本机有模型:取排序后第一个,结果稳定", []string{"qwen3.6:latest", "gemma4:12b"}, []string{"gemma4:12b", "qwen3.6:latest"}, "gemma4:12b"},
		{"纯网关:本机无模型,取全网第一个", nil, []string{"gemma4:31b", "qwen3.6:latest"}, "gemma4:31b"},
		{"纯网关且尚未连上任何节点", nil, nil, ""},
		{"本机单模型", []string{"gemma4:12b"}, []string{"gemma4:12b", "qwen3.6:latest"}, "gemma4:12b"},
		{"本机优先于远程(即便远程字典序更靠前)", []string{"zephyr:7b"}, []string{"aaa:1b", "zephyr:7b"}, "zephyr:7b"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := pickModel(c.local, c.all); got != c.expect {
				t.Errorf("pickModel(%v, %v) = %q, 期望 %q", c.local, c.all, got, c.expect)
			}
		})
	}
}

// TestBestCandidates 覆盖"多个节点都有同一模型时选谁"。
// 关键是并列者要**全部**返回,由调用方随机取 —— 否则条件相同的几台机器
// 会永远只有同一台被选中。
func TestBestCandidates(t *testing.T) {
	c := func(name string, free, power int) candidate {
		return candidate{id: peer.ID(name), resolved: "m", free: free, power: power}
	}
	names := func(cs []candidate) []string {
		out := make([]string, 0, len(cs))
		for _, x := range cs {
			out = append(out, string(x.id))
		}
		sort.Strings(out)
		return out
	}
	cases := []struct {
		name   string
		in     []candidate
		expect []string
	}{
		{"空闲度最高者胜出", []candidate{c("a", 1, 90), c("b", 3, 10)}, []string{"b"}},
		{"空闲度相同则比 power", []candidate{c("a", 2, 10), c("b", 2, 50)}, []string{"b"}},
		{"完全并列:全部返回供随机", []candidate{c("a", 2, 10), c("b", 2, 10), c("c", 1, 99)}, []string{"a", "b"}},
		{"满载的一律排除", []candidate{c("a", 0, 99), c("b", -1, 99)}, nil},
		{"无候选", nil, nil},
		{"只有一个可用", []candidate{c("a", 4, 42)}, []string{"a"}},
		{"更优者出现在后面也能覆盖前面的", []candidate{c("a", 1, 99), c("b", 5, 1)}, []string{"b"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := names(bestCandidates(tc.in))
			if len(got) != len(tc.expect) {
				t.Fatalf("bestCandidates = %v, 期望 %v", got, tc.expect)
			}
			for i := range got {
				if got[i] != tc.expect[i] {
					t.Errorf("bestCandidates = %v, 期望 %v", got, tc.expect)
				}
			}
		})
	}
}

// TestInflight 验证在途计数的增减与归零清理(别让 map 随节点来去无限增长)。
func TestInflight(t *testing.T) {
	f := newInflight()
	if f.get("x") != 0 {
		t.Fatal("初始应为 0")
	}
	f.add("x")
	f.add("x")
	if f.get("x") != 2 {
		t.Errorf("两次 add 后应为 2,实际 %d", f.get("x"))
	}
	f.done("x")
	if f.get("x") != 1 {
		t.Errorf("done 一次后应为 1,实际 %d", f.get("x"))
	}
	f.done("x")
	if f.get("x") != 0 {
		t.Errorf("归零后应为 0,实际 %d", f.get("x"))
	}
	if len(f.n) != 0 {
		t.Errorf("归零后应从 map 删除,残留 %v", f.n)
	}
	f.done("never-added") // 不应 panic 也不该出现负数
	if f.get("never-added") != 0 {
		t.Error("对未登记的节点 done 不应产生负数")
	}
}
