package ledger

import (
	"path/filepath"
	"testing"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
)

// newPeer 生成一对身份,返回私钥与对应 PeerID(Ed25519,公钥内联进 PeerID,可反解验签)。
func newPeer(t *testing.T) (crypto.PrivKey, string) {
	t.Helper()
	priv, pub, err := crypto.GenerateKeyPair(crypto.Ed25519, -1)
	if err != nil {
		t.Fatal(err)
	}
	id, err := peer.IDFromPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return priv, id.String()
}

// mkReceipt 构造一张消费者→提供者、双方签名的回执。
func mkReceipt(t *testing.T, cPriv crypto.PrivKey, cID string, pPriv crypto.PrivKey, pID string, cost int) Receipt {
	t.Helper()
	auth := Authorization{Consumer: cID, Provider: pID, Model: "m", MaxCost: cost, Nonce: NewNonce()}
	if err := auth.Sign(cPriv); err != nil {
		t.Fatal(err)
	}
	r := Receipt{Auth: auth, Cost: cost, Tokens: 100}
	if err := r.Sign(pPriv); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestGrantAndReceiptFlow(t *testing.T) {
	issPriv, issID := newPeer(t)
	cPriv, consID := newPeer(t)
	provPriv, provID := newPeer(t)

	l, err := New("", []string{issID})
	if err != nil {
		t.Fatal(err)
	}

	// 增发 100 给消费者。
	g := Grant{Issuer: issID, To: consID, Amount: 100, Reason: "初始积分", Nonce: NewNonce()}
	if err := g.Sign(issPriv); err != nil {
		t.Fatal(err)
	}
	if err := l.ApplyGrant(g); err != nil {
		t.Fatalf("ApplyGrant: %v", err)
	}
	if l.Balance(consID) != 100 {
		t.Fatalf("增发后余额应为 100,实际 %d", l.Balance(consID))
	}

	// 不透支检查。
	if !l.CanSpend(consID, 8) {
		t.Fatal("应能花 8")
	}
	if l.CanSpend(consID, 200) {
		t.Fatal("不应能花 200(不透支)")
	}

	// 一次消费:扣消费者、加提供者。
	r := mkReceipt(t, cPriv, consID, provPriv, provID, 8)
	if err := l.ApplyReceipt(r); err != nil {
		t.Fatalf("ApplyReceipt: %v", err)
	}
	if l.Balance(consID) != 92 || l.Balance(provID) != 8 {
		t.Fatalf("消费后余额应为 消费者92/提供者8,实际 %d/%d", l.Balance(consID), l.Balance(provID))
	}

	// 重复同一回执:幂等,余额不变。
	if err := l.ApplyReceipt(r); err != nil {
		t.Fatalf("重复 ApplyReceipt 不应报错: %v", err)
	}
	if l.Balance(consID) != 92 {
		t.Fatalf("重复回执后余额应不变(92),实际 %d", l.Balance(consID))
	}
}

func TestRejectBadSignature(t *testing.T) {
	_, issID := newPeer(t)
	cPriv, consID := newPeer(t)
	provPriv, provID := newPeer(t)
	_, otherID := newPeer(t)

	l, _ := New("", []string{issID})

	// 增发方不在受信名单 → 拒绝。
	bad := Grant{Issuer: otherID, To: consID, Amount: 100, Nonce: NewNonce()}
	_ = bad.Sign(provPriv) // 随便签
	if err := l.ApplyGrant(bad); err == nil {
		t.Fatal("非受信 issuer 的增发应被拒绝")
	}

	// 篡改回执金额(签名对不上 / 超过 MaxCost)→ 拒绝。
	r := mkReceipt(t, cPriv, consID, provPriv, provID, 8)
	r.Cost = 999
	if err := l.ApplyReceipt(r); err == nil {
		t.Fatal("被篡改的回执应被拒绝")
	}
}

func TestReloadFromDisk(t *testing.T) {
	issPriv, issID := newPeer(t)
	cPriv, consID := newPeer(t)
	provPriv, provID := newPeer(t)
	path := filepath.Join(t.TempDir(), "ledger.jsonl")

	l, _ := New(path, []string{issID})
	g := Grant{Issuer: issID, To: consID, Amount: 50, Nonce: NewNonce()}
	_ = g.Sign(issPriv)
	if err := l.ApplyGrant(g); err != nil {
		t.Fatal(err)
	}
	r := mkReceipt(t, cPriv, consID, provPriv, provID, 20)
	if err := l.ApplyReceipt(r); err != nil {
		t.Fatal(err)
	}

	// 重新加载:余额应一致(哈希链回放正确)。
	l2, err := New(path, []string{issID})
	if err != nil {
		t.Fatalf("重载失败: %v", err)
	}
	if l2.Balance(consID) != 30 || l2.Balance(provID) != 20 {
		t.Fatalf("重载后余额应为 消费者30/提供者20,实际 %d/%d", l2.Balance(consID), l2.Balance(provID))
	}
}
