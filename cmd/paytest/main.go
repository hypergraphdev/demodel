// paytest 是 x402 付费调用的测试客户端:扮演"C 端付费用户",
// 对开启了 -pay=x402 的 demodel 节点发起一次真实的付费推理请求。
//
// 它替你走完 x402 的完整握手:
//
//	请求 → 收到 402 + PAYMENT-REQUIRED(报价) → 用私钥签 EIP-712 授权
//	     → 带 PAYMENT-SIGNATURE 重试 → facilitator 链上结算 → 拿到推理结果
//
// 用法(私钥只从环境变量读,不做成命令行参数——参数会留在 shell history 里):
//
//	export X402_PRIVATE_KEY=0x你的测试网私钥
//	go run ./cmd/paytest -url http://127.0.0.1:8080/chat -prompt "你好"
//
// 钱包只需要 Base Sepolia 的**测试 USDC**,不需要 ETH:
// EIP-3009 的 transferWithAuthorization 由 facilitator 代付 gas。
// 测试 USDC 领取:https://faucet.circle.com (选 Base Sepolia)
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	x402 "github.com/x402-foundation/x402/go"
	x402http "github.com/x402-foundation/x402/go/http"
	evmclient "github.com/x402-foundation/x402/go/mechanisms/evm/exact/client"
	evmsigners "github.com/x402-foundation/x402/go/signers/evm"
)

func main() {
	url := flag.String("url", "http://127.0.0.1:8080/chat", "目标接口(/chat 或 /v1/chat/completions)")
	prompt := flag.String("prompt", "用一句话介绍你自己", "提示词")
	model := flag.String("model", "", "模型名,留空用节点默认值")
	flag.Parse()

	key := os.Getenv("X402_PRIVATE_KEY")
	if key == "" {
		log.Fatal("请先设置环境变量 X402_PRIVATE_KEY(0x 开头的测试网私钥)。\n" +
			"务必用专门的测试钱包,不要用有真实资产的私钥。")
	}

	signer, err := evmsigners.NewClientSignerFromPrivateKey(key)
	if err != nil {
		log.Fatalf("私钥无效: %v", err)
	}
	log.Printf("付款地址: %s", signer.Address())

	// 注册 EVM exact 方案;eip155:* 表示所有 EVM 网络都用它。
	client := x402.Newx402Client().
		Register("eip155:*", evmclient.NewExactEvmScheme(signer, nil))
	httpClient := x402http.WrapHTTPClientWithPayment(
		&http.Client{Timeout: 5 * time.Minute}, // 推理可能很慢,别用默认超时
		x402http.Newx402HTTPClient(client),
	)

	body, _ := json.Marshal(map[string]string{"model": *model, "prompt": *prompt})
	log.Printf("请求 %s …(若返回 402 会自动签名付款并重试)", *url)

	resp, err := httpClient.Post(*url, "application/json", bytes.NewReader(body))
	if err != nil {
		log.Fatalf("请求失败: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	out, _ := io.ReadAll(resp.Body)
	fmt.Printf("\nHTTP %d\n", resp.StatusCode)

	// PAYMENT-RESPONSE 里是链上结算凭据:交易哈希在这。
	if h := resp.Header.Get("PAYMENT-RESPONSE"); h != "" {
		if raw, err := base64.StdEncoding.DecodeString(h); err == nil {
			var pretty bytes.Buffer
			if json.Indent(&pretty, raw, "", "  ") == nil {
				fmt.Printf("\n结算凭据 (PAYMENT-RESPONSE):\n%s\n", pretty.String())
			}
		}
	} else if resp.StatusCode == http.StatusPaymentRequired {
		// 付款未通过。服务端会把原因写在 PAYMENT-REQUIRED 的 error 字段里 ——
		// 必须看这个才能区分"钱不够"和"实现有错(网络/签名/资产不匹配)"。
		fmt.Println("\n仍是 402 —— 付款未通过。")
		if h := resp.Header.Get("PAYMENT-REQUIRED"); h != "" {
			if raw, err := base64.StdEncoding.DecodeString(h); err == nil {
				var pr struct {
					Error   string `json:"error"`
					Accepts []struct {
						Network string `json:"network"`
						Asset   string `json:"asset"`
						Amount  string `json:"amount"`
					} `json:"accepts"`
				}
				if json.Unmarshal(raw, &pr) == nil {
					fmt.Printf("服务端给出的原因: %s\n", pr.Error)
					for _, a := range pr.Accepts {
						fmt.Printf("要求: %s 上的 %s,金额 %s(最小单位)\n", a.Network, a.Asset, a.Amount)
					}
				}
			}
		}
		fmt.Println("若原因指向余额:去 https://faucet.circle.com 领 Base Sepolia 测试 USDC。")
	}

	fmt.Printf("\n推理结果:\n%s\n", out)
}
