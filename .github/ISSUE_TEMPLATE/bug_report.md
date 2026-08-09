---
name: Bug report
about: Something behaves differently from what the docs describe
labels: bug
---

**What you ran**

The full command line for every node involved, e.g.
```
./demodel -p2p-port 4001 -issuer-self
```

**Expected / Actual**

**Logs**

Relevant lines from each node. `[bootstrap]`, `[DHT]`, `[serve]` and any warnings are the useful ones.

**Network state** (for anything involving more than one machine — please include output from *both* sides)

```
curl -s http://127.0.0.1:8080/status
curl -s http://127.0.0.1:8080/peers
curl -s http://127.0.0.1:8080/models
```

**Environment**

- OS / arch:
- Go version:
- Ollama running? Which models (`ollama list`)?

<!--
Two things that look like bugs but are not:
- An empty credit ledger. Credits are opt-in (-issuer/-issuer-self) and local
  inference is never billed — only cross-node calls produce entries.
- A 502 right after a peer goes offline. Peers have a 15s TTL and may still be
  selected during that window.
-->
