// Package config 加载积分/计费配置(可选 JSON 文件)。
// 不存在或字段缺省时用安全默认值,保证开箱即用。
package config

import (
	"encoding/json"
	"os"
)

// Config 是积分系统的配置。
type Config struct {
	Issuers        []string       `json:"issuers"`         // 受信增发方 PeerID;为空则不启用积分(免费共享)
	InitialCredits int            `json:"initial_credits"` // 新成员初始积分
	Tiers          map[string]int `json:"tiers"`           // 模型 → 单次成本(档次系数)
	DefaultTier    int            `json:"default_tier"`    // 未列出的模型默认成本
}

// Load 读取配置文件;不存在则返回默认配置(initial=100, default_tier=1)。
func Load(path string) Config {
	c := Config{InitialCredits: 100, DefaultTier: 1}
	if path != "" {
		if data, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(data, &c) // best-effort:解析失败就用默认
		}
	}
	if c.DefaultTier <= 0 {
		c.DefaultTier = 1
	}
	return c
}

// Cost 返回某模型一次推理的积分成本(Stage 1:每请求一口价 = 档次系数)。
func (c Config) Cost(model string) int {
	if t, ok := c.Tiers[model]; ok && t > 0 {
		return t
	}
	return c.DefaultTier
}
