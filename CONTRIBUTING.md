# Contributing to demodel

Thanks for considering a contribution. This is a small, opinionated codebase — the guidance below is mostly about keeping it that way.

## Getting started

```bash
git clone https://github.com/hypergraphdev/demodel.git
cd demodel
go build -o demodel .
go vet ./...
go test ./...
```

Go 1.25+ is required. [Ollama](https://ollama.com) is optional: without it the node starts in **gateway-only** mode and forwards inference to peers that do have models. That is a deliberate design property, not a degraded state — please don't "fix" it by making Ollama mandatory.

To try a real two-machine setup, follow [docs/TWO-MAC-TEST.en.md](docs/TWO-MAC-TEST.en.md).

## Before you open a PR

Run all three. CI runs the same commands and will fail the PR otherwise:

```bash
go build ./... && go vet ./... && go test ./...
```

If you touched routing, model matching, or the ledger, add a table-driven test. Those three areas have subtle failure modes that only show up across machines — see `internal/gateway/server_test.go` for the existing style.

Manually exercising `/chat` on a real node is still expected for anything touching the request path. Unit tests do not cover the P2P layer.

## Code conventions

- **Comments are written in Chinese.** The maintainers work in Chinese and the existing 2500+ lines follow this convention; mixing languages in one file is worse than either choice alone. Commit messages, docs, issues and PRs are in English or Chinese, whichever you prefer.
- Small functions, single responsibility, no speculative abstraction.
- Explain **why**, not what. A comment that restates the code earns nothing.
- Follow `gofmt`. CI checks it.

## Things that will get a PR rejected

These are load-bearing decisions, not accidents:

- **Loosening the safe defaults.** APIs bind to `127.0.0.1`, UPnP is off, `-max-concurrent` is 4, charging is off. Changing any of these defaults needs a strong argument.
- **Making local Ollama mandatory.** Gateway-only operation is a core design property.
- **Putting things on-chain that don't need to be.** The credit ledger between trusted peers deliberately uses a signed hash chain with no consensus — see [docs/INCENTIVE.md](docs/INCENTIVE.md) §3 for the reasoning. The chain appears only at the trust boundary (x402, for paying strangers).
- **Hardcoding a specific model name as a default.** A gateway-only node doesn't have it, and the network might not either.
- **Inventing protocol fields.** x402 structures and header names follow the official spec via the official SDK. Don't hand-roll them.

## Reporting bugs

Include: what you ran (the full command line), what you expected, what happened, and the relevant log lines. For networking issues, `GET /peers` and `GET /models` output from **both** machines is far more useful than a description.

If you think you've found a security issue, do not open a public issue — see [SECURITY.md](SECURITY.md).
