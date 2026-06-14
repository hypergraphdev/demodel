package p2p

import (
	"os"

	"github.com/libp2p/go-libp2p/core/crypto"
)

// loadOrCreateIdentity 加载本机的持久身份私钥;文件不存在则生成一把并落盘。
// 持久身份让节点的 PeerID 跨重启保持不变,这样分享出去的接入地址才稳定,
// 出差远程连家里、VPS 中继注册等都不会因重启换 ID 而失效。
//
// 注意:身份私钥等同于"节点身份证",绝不可入库(已在 .gitignore)。
func loadOrCreateIdentity(path string) (crypto.PrivKey, error) {
	if data, err := os.ReadFile(path); err == nil {
		return crypto.UnmarshalPrivateKey(data)
	}

	priv, _, err := crypto.GenerateKeyPair(crypto.Ed25519, -1)
	if err != nil {
		return nil, err
	}
	data, err := crypto.MarshalPrivateKey(priv)
	if err != nil {
		return nil, err
	}
	// 0600:仅本人可读写,避免私钥泄露。
	if err := os.WriteFile(path, data, 0600); err != nil {
		return nil, err
	}
	return priv, nil
}
