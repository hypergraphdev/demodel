// Package ledger 是可信社区算力池的积分账本:签名回执 + 受控增发 + 哈希链防篡改。
//
// 设计要点(详见 docs/INCENTIVE.md):
//   - 积分是可交换累加(余额=Σ收−Σ支),与顺序无关 → 只需 gossip 同一组签名记录,
//     余额自然最终一致,无需区块链共识。
//   - 每条记录(Receipt/Grant)自带签名,任何人可独立验真、重算余额(公开可审计)。
//   - 本机把接受的记录写进哈希链日志(Entry.PrevHash 链接),改一条则后续哈希全失配。
//   - 增发(Grant)必须由受信 issuer 签名,杜绝凭空印分。
package ledger

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
)

// Authorization 消费者预先签名的支付授权(voucher):我最多花 MaxCost 分给 Provider。
type Authorization struct {
	Consumer string `json:"consumer"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	MaxCost  int    `json:"max_cost"`
	Nonce    string `json:"nonce"`
	Sig      []byte `json:"sig"`
}

// Receipt 提供者凭授权兑现后的结算记录(provider 签名)。
type Receipt struct {
	Auth   Authorization `json:"auth"`
	Cost   int           `json:"cost"`
	Tokens int           `json:"tokens"`
	Sig    []byte        `json:"sig"`
}

// 增发原因用**语言中立的标识符**,不要写人类语言。
// Reason 会被签名、进哈希链、gossip 到全网并永久保存 —— 若按各节点的语言写,
// 同一笔 Grant 在不同节点上内容就不同,签名将无法互相验证。展示层负责翻译。
const (
	ReasonInitial = "initial" // 新成员初始积分
	ReasonManual  = "manual"  // 发行方在后台手动加分
)

// Grant 受信 issuer 签名的增发记录(初始积分 / 后台加分)。
type Grant struct {
	Issuer string `json:"issuer"`
	To     string `json:"to"`
	Amount int    `json:"amount"`
	Reason string `json:"reason"`
	Nonce  string `json:"nonce"`
	Sig    []byte `json:"sig"`
}

// Entry 是本机哈希链日志的一条:承载一个 Receipt 或一个 Grant。
type Entry struct {
	Receipt  *Receipt `json:"receipt,omitempty"`
	Grant    *Grant   `json:"grant,omitempty"`
	PrevHash string   `json:"prev_hash"`
	Hash     string   `json:"hash"`
}

var (
	ErrBadSig     = errors.New("签名校验失败")
	ErrBadAmount  = errors.New("金额非法")
	ErrUntrusted  = errors.New("增发方不在受信 issuer 名单内")
	ErrChain      = errors.New("哈希链断裂(PrevHash 不连续)")
	ErrHash       = errors.New("哈希校验失败(疑似篡改)")
	ErrEmptyEntry = errors.New("空账本条目")
)

// NewNonce 生成一个随机 nonce(16 字节 hex),用于防重放/去重。
func NewNonce() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// ---- 签名:用节点的 libp2p 身份私钥签,PeerID 反解公钥验 ----

func (a *Authorization) Sign(priv crypto.PrivKey) error { return sign(&a.Sig, priv, a.payload()) }
func (r *Receipt) Sign(priv crypto.PrivKey) error       { return sign(&r.Sig, priv, r.payload()) }
func (g *Grant) Sign(priv crypto.PrivKey) error         { return sign(&g.Sig, priv, g.payload()) }

func (a Authorization) payload() []byte { a.Sig = nil; return mustJSON(a) }
func (r Receipt) payload() []byte       { r.Sig = nil; return mustJSON(r) } // 含已签名的 Auth,绑定二者
func (g Grant) payload() []byte         { g.Sig = nil; return mustJSON(g) }

func sign(dst *[]byte, priv crypto.PrivKey, data []byte) error {
	sig, err := priv.Sign(data)
	if err != nil {
		return err
	}
	*dst = sig
	return nil
}

// verifySig 用 peerID 反解出的公钥校验签名。
func verifySig(peerID string, data, sig []byte) error {
	pid, err := peer.Decode(peerID)
	if err != nil {
		return err
	}
	pub, err := pid.ExtractPublicKey()
	if err != nil {
		return err
	}
	ok, err := pub.Verify(data, sig)
	if err != nil || !ok {
		return ErrBadSig
	}
	return nil
}

// ---- 账本 ----

// Ledger 线程安全的积分账本。
type Ledger struct {
	mu       sync.Mutex
	path     string
	trusted  map[string]bool // 受信 issuer PeerID
	balances map[string]int
	seen     map[string]bool // 已见 nonce,去重
	entries  []Entry
	lastHash string
}

// New 创建/加载账本。path 为空则只在内存里跑(不落盘);issuers 是受信增发方 PeerID。
func New(path string, issuers []string) (*Ledger, error) {
	l := &Ledger{
		path:     path,
		trusted:  make(map[string]bool),
		balances: make(map[string]int),
		seen:     make(map[string]bool),
	}
	for _, id := range issuers {
		if id != "" {
			l.trusted[id] = true
		}
	}
	if path != "" {
		if data, err := os.ReadFile(path); err == nil {
			for i, line := range strings.Split(string(data), "\n") {
				if strings.TrimSpace(line) == "" {
					continue
				}
				var e Entry
				if err := json.Unmarshal([]byte(line), &e); err != nil {
					return nil, fmt.Errorf("账本第 %d 行解析失败: %w", i+1, err)
				}
				if err := l.replay(e); err != nil {
					return nil, fmt.Errorf("账本第 %d 行校验失败: %w", i+1, err)
				}
			}
		}
	}
	return l, nil
}

// Enabled 是否启用积分(配了受信 issuer 才算启用,否则免费共享)。
func (l *Ledger) Enabled() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.trusted) > 0
}

// Balance 返回某节点的积分余额。
func (l *Ledger) Balance(id string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.balances[id]
}

// CanSpend 判断 consumer 是否够付 cost(不透支:余额 ≥ cost)。
func (l *Ledger) CanSpend(consumer string, cost int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.balances[consumer] >= cost
}

// Entries 返回全部账本条目的快照(供公开查询 /ledger)。
func (l *Ledger) Entries() []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Entry, len(l.entries))
	copy(out, l.entries)
	return out
}

// Balances 返回全部余额快照。
func (l *Ledger) Balances() map[string]int {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make(map[string]int, len(l.balances))
	for k, v := range l.balances {
		out[k] = v
	}
	return out
}

// ApplyReceipt 校验并入账一条回执(本机产生或 gossip 收到);重复 nonce 幂等跳过。
func (l *Ledger) ApplyReceipt(r Receipt) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	nonce, err := l.checkReceipt(r)
	if err != nil {
		return err
	}
	if l.seen[nonce] {
		return nil
	}
	e := Entry{Receipt: &r, PrevHash: l.lastHash}
	e.Hash = hashOf(e)
	return l.commit(e, nonce, true)
}

// ApplyGrant 校验并入账一条增发(必须受信 issuer 签名);重复 nonce 幂等跳过。
func (l *Ledger) ApplyGrant(g Grant) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	nonce, err := l.checkGrant(g)
	if err != nil {
		return err
	}
	if l.seen[nonce] {
		return nil
	}
	e := Entry{Grant: &g, PrevHash: l.lastHash}
	e.Hash = hashOf(e)
	return l.commit(e, nonce, true)
}

// replay 加载磁盘上的条目:额外校验哈希链连续性与哈希(防篡改)。
func (l *Ledger) replay(e Entry) error {
	if e.PrevHash != l.lastHash {
		return ErrChain
	}
	if hashOf(e) != e.Hash {
		return ErrHash
	}
	var nonce string
	var err error
	switch {
	case e.Receipt != nil:
		nonce, err = l.checkReceipt(*e.Receipt)
	case e.Grant != nil:
		nonce, err = l.checkGrant(*e.Grant)
	default:
		return ErrEmptyEntry
	}
	if err != nil {
		return err
	}
	return l.commit(e, nonce, false)
}

// commit 在已校验后更新余额、记 nonce、入哈希链;persist 为 true 时追加落盘。
func (l *Ledger) commit(e Entry, nonce string, persist bool) error {
	if persist && l.path != "" {
		if err := appendLine(l.path, e); err != nil {
			return err
		}
	}
	if e.Receipt != nil {
		l.balances[e.Receipt.Auth.Provider] += e.Receipt.Cost
		l.balances[e.Receipt.Auth.Consumer] -= e.Receipt.Cost
	} else {
		l.balances[e.Grant.To] += e.Grant.Amount
	}
	l.seen[nonce] = true
	l.entries = append(l.entries, e)
	l.lastHash = e.Hash
	return nil
}

// checkReceipt 校验回执签名与金额,返回其去重 nonce。
func (l *Ledger) checkReceipt(r Receipt) (string, error) {
	if err := verifySig(r.Auth.Consumer, r.Auth.payload(), r.Auth.Sig); err != nil {
		return "", fmt.Errorf("授权签名: %w", err)
	}
	if err := verifySig(r.Auth.Provider, r.payload(), r.Sig); err != nil {
		return "", fmt.Errorf("回执签名: %w", err)
	}
	if r.Cost <= 0 || r.Cost > r.Auth.MaxCost {
		return "", ErrBadAmount
	}
	return r.Auth.Nonce, nil
}

// checkGrant 校验增发来自受信 issuer 且签名有效。
func (l *Ledger) checkGrant(g Grant) (string, error) {
	if !l.trusted[g.Issuer] {
		return "", ErrUntrusted
	}
	if g.Amount <= 0 {
		return "", ErrBadAmount
	}
	if err := verifySig(g.Issuer, g.payload(), g.Sig); err != nil {
		return "", err
	}
	return g.Nonce, nil
}

// ---- 工具 ----

func hashOf(e Entry) string {
	e.Hash = ""
	sum := sha256.Sum256(mustJSON(e))
	return hex.EncodeToString(sum[:])
}

func appendLine(path string, e Entry) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	line := append(mustJSON(e), '\n')
	_, err = f.Write(line)
	return err
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
