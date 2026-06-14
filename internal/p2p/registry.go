package p2p

import (
	"sync"
	"time"
)

// PeerInfo 是网络中一个节点的可见状态,通过 PubSub 心跳广播得到。
type PeerInfo struct {
	ID       string    `json:"id"`       // libp2p PeerID
	Models   []string  `json:"models"`   // 该节点能跑的模型
	Load     int       `json:"load"`     // 当前正在处理的请求数(越小越空闲)
	Capacity int       `json:"capacity"` // 最大并发数;空闲度 = capacity-load
	Hardware string    `json:"hardware"` // 硬件画像,如 "Apple M3 Pro · 48GB"
	Power    int       `json:"power"`    // 粗略性能权重 0-100,路由平局时择优
	LastSeen time.Time `json:"-"`        // 本地记录的最后心跳时间,用于剔除掉线节点
}

// Registry 维护"当前在线节点"的快照,线程安全。
// 它是路由决策的数据来源:谁在线、谁空闲、谁能跑某模型。
type Registry struct {
	mu    sync.RWMutex
	peers map[string]PeerInfo
	ttl   time.Duration // 超过 ttl 没收到心跳即视为掉线
}

// NewRegistry 创建注册表,ttl 是节点失联判定时间。
func NewRegistry(ttl time.Duration) *Registry {
	return &Registry{
		peers: make(map[string]PeerInfo),
		ttl:   ttl,
	}
}

// Upsert 收到一条心跳时插入/更新节点状态。
func (r *Registry) Upsert(info PeerInfo, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	info.LastSeen = now
	r.peers[info.ID] = info
}

// Alive 返回所有仍在线的节点(已过滤掉线),按需可加排序。
func (r *Registry) Alive(now time.Time) []PeerInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]PeerInfo, 0, len(r.peers))
	for _, p := range r.peers {
		if now.Sub(p.LastSeen) <= r.ttl {
			out = append(out, p)
		}
	}
	return out
}

// Prune 删除已掉线的节点,定期调用以防内存堆积。
func (r *Registry) Prune(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, p := range r.peers {
		if now.Sub(p.LastSeen) > r.ttl {
			delete(r.peers, id)
		}
	}
}
