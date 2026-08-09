package p2p

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"os"

	"github.com/hypergraphdev/demodel/internal/i18n"

	"github.com/libp2p/go-libp2p/core/pnet"
)

// loadOrCreatePSK 从文件加载私有网络预共享密钥;文件不存在时随机生成一把并写入。
// 这把 swarm.key 就是"圈子的门禁卡":拷给朋友,他们才能加入你的私有网络。
func loadOrCreatePSK(path string) (pnet.PSK, error) {
	if data, err := os.ReadFile(path); err == nil {
		return pnet.DecodeV1PSK(bytes.NewReader(data))
	}

	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	// IPFS pnet 标准 swarm.key 格式。
	content := fmt.Sprintf("/key/swarm/psk/1.0.0/\n/base16/\n%s\n", hex.EncodeToString(key))
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return nil, fmt.Errorf("写入 swarm.key 失败: %w", err)
	}
	log.Print(i18n.T("p2p.psk_generated", path))
	log.Print(i18n.T("p2p.psk_share"))

	return pnet.DecodeV1PSK(bytes.NewReader([]byte(content)))
}
