# demodel

> 中文文档：[README.zh-CN.md](README.zh-CN.md)

[![CI](https://github.com/hypergraphdev/demodel/actions/workflows/ci.yml/badge.svg)](https://github.com/hypergraphdev/demodel/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/hypergraphdev/demodel.svg)](https://pkg.go.dev/github.com/hypergraphdev/demodel)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

**Share the model already running on your machine — and call models you cannot run yourself.**

demodel joins your local [Ollama](https://ollama.com) to a serverless libp2p network. Every node is simultaneously a compute provider and an access gateway: point any OpenAI-compatible client at `localhost`, ask for a model, and the request runs locally if it can — otherwise it is forwarded to a peer that has it.

There is no coordinator, no broker, and nothing to sign up for.

```
client ──HTTP──> gateway ──router──> local Ollama   or   a peer that has the model
                              ^                              |
                              +────── libp2p P2P network ────+
                                  (discovery / heartbeat / forwarding)
```

## Why

The weights of trillion-parameter open models are free. The hardware that runs them is not — so capability stays concentrated, and the only practical route to a large model is a centralized API that requires sign-up, a card, KYC, and sending your data elsewhere.

Meanwhile plenty of capable hardware sits idle, and its owners would happily share it. What is missing is not compute. It is the mechanism that lets compute **move between individuals** — and, when strangers are involved, a way to settle and hold each other accountable.

## Quick start

Requires Go 1.25+.

```bash
git clone https://github.com/hypergraphdev/demodel.git
cd demodel && go build -o demodel .
./demodel
```

That's it. The node starts, joins the network, and serves:

- **Core API** on `127.0.0.1:8080`
- **Admin console** on `127.0.0.1:8081` — open it in a browser

```bash
curl -s -X POST http://127.0.0.1:8080/chat \
  -H 'Content-Type: application/json' \
  -d '{"prompt":"hello"}'
```

The response tells you which node actually did the work:

```json
{ "response": "...", "served_by": "12D3KooW…", "local": false }
```

**Ollama is optional.** Without it the node runs gateway-only: it contributes no compute but still routes your requests to peers that have models. Being able to run inference locally is not a precondition for participating.

### Use it from any OpenAI-compatible client

Point the base URL at `http://127.0.0.1:8080/v1`. The model list includes models from every reachable peer, and `stream: true` streams token by token across the network.

```bash
curl -s http://127.0.0.1:8080/v1/models
```

## What it does

- **Capability-aware routing** — picks the freest node that can run the requested model; local first, ties broken by hardware weight, then at random.
- **Model name tolerance** — ask for `qwen3.6` and it resolves to whatever tag that peer actually has. Ask for an explicit tag and it will never silently substitute another version.
- **Real streaming** — tokens are relayed frame by frame over libp2p and emitted as SSE, not buffered and replayed.
- **Private networks** — `-swarm-key` gates membership with a pre-shared key. Nodes without it can neither see nor reach you.
- **Contribution accounting** *(optional)* — signed receipts in a tamper-evident hash chain, gossiped between peers. No consensus, no mining, no chain.
- **Pay-per-call for outside clients** *(optional)* — [x402](https://github.com/x402-foundation/x402) stablecoin micropayments, off by default.

## Where the chain begins

The credit ledger between peers deliberately **does not** use a blockchain. Inside a trusted circle you only need two things: tamper evidence (a signed hash chain gives you that) and consistent balances — and a balance is a commutative sum, so it converges without ordering or consensus.

That argument stops holding the moment the network opens to strangers, where double-spending and cheating cannot be prevented without finality. So the chain appears at exactly one place: the trust boundary.

| | Between peers | Outside clients |
|---|---|---|
| Relationship | known to each other | strangers |
| Settlement | signed hash-chain credits | x402 on-chain stablecoin |
| Why | commutative sums converge on their own | strangers need finality |

Both layers are **off by default** — the node shares compute for free unless you say otherwise. Reasoning in [docs/INCENTIVE.md](docs/INCENTIVE.md); x402 setup in [docs/X402.md](docs/X402.md).

## Configuration

| Flag | Default | Purpose |
|---|---|---|
| `-http` | `127.0.0.1:8080` | Core API address |
| `-admin` | `127.0.0.1:8081` | Admin console; empty string disables it |
| `-model` | auto | Model used when the client doesn't specify one |
| `-peer` | — | Bootstrap peers (multiaddrs, comma-separated) |
| `-p2p-port` | random | Pin the libp2p port so peer addresses stay stable |
| `-swarm-key` | — | Private network pre-shared key |
| `-max-concurrent` | `4` | Concurrency cap; also signals this machine's capability tier |
| `-api-key` | — | **Required** if you bind to a non-loopback address |
| `-issuer-self` | off | Act as credit issuer (enables the ledger) |
| `-pay` | `free` | `x402` to charge outside clients per call |
| `-lang` | `en` | Log language: `en` or `zh` |

`./demodel -h` lists everything.

Defaults are deliberately conservative: loopback-only binding, UPnP off, a concurrency cap, and no charging. Please don't loosen them without reason.

## Documentation

| | |
|---|---|
| [docs/DEPLOY.md](docs/DEPLOY.md) | Deployment, networking, relays, troubleshooting, hardening |
| [docs/TWO-MAC-TEST.en.md](docs/TWO-MAC-TEST.en.md) | Two-machine field test — commands, expected output, real measurements |
| [docs/INCENTIVE.md](docs/INCENTIVE.md) | Credit ledger design RFC, including why it avoids a blockchain, and the threat model |
| [docs/X402.md](docs/X402.md) | Charging outside clients: setup, Base Sepolia, testing, honest limitations |

## Status and limitations

This is working software with real gaps. Stated plainly:

- **Provider output is not verifiable.** A peer could return junk or quietly serve a smaller model. Mitigation today is economic and reputational, not cryptographic.
- **Double-spending is not prevented** in the credit layer — that is the acknowledged cost of skipping consensus. See [INCENTIVE.md](docs/INCENTIVE.md) §8.
- **Reputation and staking are not implemented yet.** Routing currently sees only free capacity and a coarse hardware weight — not latency or historical success rate.
- **x402 is testnet-first.** Base Sepolia is the default and what has been tested; mainnet is unverified.
- **The forwarding protocol is v2 and incompatible with v1.** All nodes must upgrade together.
- **P2P layer has no unit tests.** Verification there is manual, across real machines.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Bug reports that include `/status`, `/peers` and `/models` output from every node involved get resolved much faster than prose descriptions.

## License

[MIT](LICENSE)
