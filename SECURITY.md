# Security Policy

## Reporting a vulnerability

Please **do not open a public issue** for security problems.

Use GitHub's [private vulnerability reporting](https://github.com/hypergraphdev/demodel/security/advisories/new) instead. Include what you found, how to reproduce it, and what an attacker could achieve. We aim to acknowledge within a few days.

## What this project does and does not defend against

Being explicit about the threat model matters more than a promise of security. The full analysis is in [docs/INCENTIVE.md](docs/INCENTIVE.md) §8; the short version:

**Defended:**

- Freeloading and request flooding — every cross-node call costs credits, and there is a per-node concurrency cap.
- Ledger tampering — entries are signed and hash-chained; altering one breaks every hash after it.
- Consumers refusing to pay — providers hold a pre-signed authorization voucher before doing the work.
- Uninvited peers, in private mode — a pre-shared key (`-swarm-key`) gates membership.

**Not defended (by design, at this stage):**

- **Double-spending.** Without consensus, a consumer can authorize two providers concurrently beyond their balance. Trusted-circle deployments absorb this through reconciliation; open networks need a real chain.
- **Providers returning garbage or silently swapping in a smaller model.** There is no verifiable computation. Mitigation is economic (staking/slashing) and reputational, not cryptographic.
- **Sybil attacks** in public mode. Invitation-only private networks avoid this; open ones do not.

## Operational security

- **`node.key` is the node's identity** and `swarm.key` is your network's admission key. Both are gitignored. Never commit or share them over public channels.
- **Binding to a non-loopback address without `-api-key` exposes your compute to anyone.** The node logs a warning when you do this; take it seriously.
- **x402 charging is off by default.** When enabling it, use a dedicated wallet. `X402_PRIVATE_KEY` is read from the environment only — never pass a key as a command-line argument, where it lands in your shell history.
- The default network for x402 is **Base Sepolia (testnet)**. Mainnet configuration is untested.
