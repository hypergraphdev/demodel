# Two-Mac Networking Field Test

> 中文版:[TWO-MAC-TEST.md](TWO-MAC-TEST.md)

Goal: run a **different model on each of two Macs**, join them into one P2P network, and verify that a model the local machine does not have is automatically forwarded to the machine that does.

| | Mac A | Mac B |
|---|---|---|
| Role | bootstrap (start first) | joins A |
| Model | `gemma4:12b` | `qwen3.6:latest` etc. |
| Expected | asking for qwen3.6 forwards to B | asking for gemma4 forwards to A |

> The two machines **must hold different models**. Otherwise the local-first routing policy keeps every request at home and you never exercise forwarding.
> Pick sizes by memory — put the large model on the machine with more RAM.

**Every expected output below comes from one real run** (see [Field Results](#8-field-results)), not from a constructed example.

---

## 1. Preparation (both machines)

```bash
ollama --version && ollama list
```

Pull the models. A already has gemma4, so only B needs one A lacks:

```bash
ollama pull qwen3.6      # what the real run used; size it to your RAM
```

Build. Both machines are Apple Silicon, so you can build on A and copy the binary to B:

```bash
go build -o demodel .
```

**Write down the exact model names** (first column of `ollama list`) — you will need them.

You may drop the tag: `qwen3.6` resolves to `qwen3.6:latest`. But **the separator is strictly a colon** — `qwen3` will *not* match `qwen3.6:latest` (it looks for something starting with `qwen3:`) and you get a 503. When in doubt, use the full name from `ollama list`.

---

## 2. Start Mac A (bootstrap)

```bash
./demodel -p2p-port 4001
```

Pinning `-p2p-port` matters: leave it out and the port is random, so B's `-peer` address breaks on every restart.

In the startup log find the **LAN address** line (starts with `192.168.`, not `127.0.0.1`):

```
Reachable address: /ip4/192.168.0.2/tcp/4001/p2p/12D3KooW...
```

Copy that whole line; it is referred to below as `<A_ADDR>`.

Confirm the models were detected:

```
Local models: [gemma4:12b]
Local hardware: Apple M4 Pro · 24GB (power=42)
```

> Logs default to English. Add `-lang zh` for Chinese — the setting is per-node, so the two machines may differ without affecting each other.

---

## 3. Start Mac B (join)

```bash
./demodel -p2p-port 4001 -peer <A_ADDR>
```

This line means the handshake succeeded:

```
[bootstrap] connected 12D3KooW...
```

macOS will ask once whether `demodel` may accept incoming connections — you **must allow it**, otherwise A cannot connect back to B.

---

## 4. Verify the network formed

Run on both machines; each should **see the other**:

```bash
curl -s http://127.0.0.1:8080/models | python3 -m json.tool
```

Expected on A (both machines' models listed; qwen3.6's provider is B, with `local: false`):

```json
[
  { "model": "gemma4:12b",     "providers": [ { "local": true,  "free": 4 },
                                              { "local": false, "free": 4 } ] },
  { "model": "gemma4:31b",     "providers": [ { "local": false, "free": 4, "hardware": "Apple M5 Pro · 48GB" } ] },
  { "model": "qwen3.6:latest", "providers": [ { "local": false, "free": 4, "hardware": "Apple M5 Pro · 48GB" } ] }
]
```

Both machines here hold `gemma4:12b`, so it has two providers — routing then picks the one with more free capacity and breaks ties on `power`, which means asking for it **may or may not** forward. To test forwarding deterministically, ask for a model only the other machine has.

The admin console (`http://127.0.0.1:8081/`) shows the same thing under **Network**, with the local machine listed first and tagged `this node`.

If you only see your own models, wait 5–15 seconds (heartbeat is 5s, peer TTL is 15s), then see [Troubleshooting](#7-troubleshooting).

---

## 5. Verify cross-node inference

**On Mac A, ask for a model only B has:**

```bash
curl -s -X POST http://127.0.0.1:8080/chat -H 'Content-Type: application/json' -d '{"model":"qwen3.6","prompt":"who are you"}'
```

Two fields in the response are what matter:

- `"local": false` — not computed here
- `"served_by": "12D3KooW..."` — must equal **B's PeerID**

At the same time B's terminal prints that it accepted the request:

```
[serve] 12D3KooW…（A's PeerID） requested model qwen3.6:latest
[serve] 12D3KooW…（A's PeerID） ← done: model=qwen3.6:latest tokens=263 in 11.481s
```

**Only when both sides line up has forwarding genuinely worked.**

**Now test the reverse** — on Mac B, ask for gemma4:

```bash
curl -s -X POST http://127.0.0.1:8080/chat -H 'Content-Type: application/json' -d '{"model":"gemma4","prompt":"hello"}'
```

### Forcing remote execution (gateway-only mode)

Under local-first routing, asking for a model you already have never forwards. To verify "everything is outsourced once local compute is off", on A:

```bash
curl -s -X POST http://127.0.0.1:8080/serving -H 'Content-Type: application/json' -d '{"enabled":false}'
```

A is now a pure gateway. Asking for `gemma4` will then return 503 if A is the only machine holding it. Turn it back on afterwards:

```bash
curl -s -X POST http://127.0.0.1:8080/serving -H 'Content-Type: application/json' -d '{"enabled":true}'
```

### Connecting an OpenAI-compatible client

Any client that accepts a custom base URL (Cursor, Open WebUI, the openai SDK) can point at `http://127.0.0.1:8080/v1`. The model list contains models from both machines; whichever you pick determines where it runs:

```bash
curl -s http://127.0.0.1:8080/v1/models
curl -s -X POST http://127.0.0.1:8080/v1/chat/completions -H 'Content-Type: application/json' \
  -d '{"model":"qwen3.6","messages":[{"role":"user","content":"hello"}],"stream":true}'
```

---

## 6. Optional: turn on the advanced layers

### Private network (only your own people can join)

Generate a key on A and start with it:

```bash
./demodel -p2p-port 4001 -swarm-key ./swarm.key
```

Copy `swarm.key` **securely** to B (not over a public channel) and start B with the same key. Nodes without that key can neither see nor reach you.

> Note: private mode listens on TCP only (PSK is incompatible with QUIC) and does not join the public DHT, so bootstrapping relies entirely on `-peer`.
> `swarm.key` and `node.key` are in `.gitignore` — **never commit them**.

### Credits (exercise the ledger)

A acts as issuer; B trusts A:

```bash
# Mac A
./demodel -p2p-port 4001 -issuer-self

# Mac B（<A_PEER_ID> is the node ID from A's startup log）
./demodel -p2p-port 4001 -peer <A_ADDR> -issuer <A_PEER_ID>
```

Then watch balances move in opposite directions after a cross-node call. The ledger is public — no authentication required:

```bash
curl -s http://127.0.0.1:8080/balance | python3 -m json.tool
curl -s http://127.0.0.1:8080/ledger  | python3 -m json.tool
```

> **An empty ledger is usually not a fault.** Credits are opt-in: without `-issuer`/`-issuer-self` the system is never enabled at all. And **local inference is free by design** — only cross-node work produces entries. The admin console distinguishes these two cases for you.

### Charging external clients (x402)

Off by default — the node shares compute for free. To charge per call, see [X402.md](X402.md).

---

## 7. Troubleshooting

| Symptom | Cause and fix |
|---|---|
| `/peers` stays empty | mDNS does not fire on some macOS versions. Do not rely on auto-discovery — bootstrap explicitly with `-peer` |
| `[bootstrap] failed to connect` | You used the `127.0.0.1` line. Use the `192.168.` LAN address |
| B sees A but A cannot see B | B's inbound connections are blocked by the macOS firewall. System Settings → Network → Firewall, allow `demodel` |
| B cannot reach A after a restart | A was started without `-p2p-port`, so the port changed. Pin it on both machines |
| Forwarding returns 502 | The peer just dropped but has not been evicted yet (15s TTL). Retry — this is known behaviour, not a bug |
| A model returns 503 | B is not up yet, or the name does not match. **Note `qwen3` will not match `qwen3.6:latest`** (the separator is strictly a colon). Check `ollama list` on B, then A's `/models` |
| Both hold the same model, forwarding never happens | Local-first is by design. Turn local compute off via `/serving`, or simply hold different models |
| Cannot connect after upgrading | The forwarding protocol is v2 and is not compatible with v1 — **both machines must be updated together** |

---

## 8. Field Results

Measured 8 August 2026. Two Macs on the same LAN; the full flow completed.

| | Mac A | Mac B |
|---|---|---|
| Hardware | Apple M4 Pro · 24GB (power=42) | Apple M5 Pro · 48GB (power=54) |
| Address | 192.168.0.2 | 192.168.0.3 |
| Models | `gemma4:12b` | `qwen3.6:latest`, `gemma4:31b`, `gemma4:12b` |
| Role | `-issuer-self` (issuer) | `-issuer <A's PeerID>` |

Startup logs from both machines (A is the issuer; B loads three models):

![Mac A startup log](images/boot-mac-a.png)
![Mac B startup log](images/boot-mac-b.png)

Commands used (p2p port pinned on both):

```bash
# Mac A (issuer)
./demodel -p2p-port 4001 -issuer-self
# Mac B
./demodel -p2p-port 4001 -issuer <A_PEER_ID> -peer <A_ADDR>
```

**Results:**

1. **Discovery** — the two nodes found each other through a DHT rendezvous (log: `[DHT] discovered and connected node … via rendezvous`). Each machine's Network tab lists the other, with the local one tagged `this node`.

   ![Network nodes](images/admin-network.png)

2. **Cross-node inference** — from A's console, selecting `qwen3.6:latest` (held only by B) and asking "who are you" returned `Served by [remote] 12D3KooW…HE1PWw · 11481 ms`, and the answer was indeed Qwen introducing itself. In other words, **a model the local machine cannot run was computed by the other machine and streamed back**.

   ![Cross-node inference](images/admin-chat-remote.png)

3. **Settlement closed the loop** — three ledger entries appeared:

   | Type | From → To | Amount | Detail |
   |---|---|---|---|
   | grant | A → A | +100 | initial credits |
   | grant | A → B | +100 | initial credits |
   | spend | A → B | −1 | `qwen3.6:latest` (263 tok) |

   A's balance moved from 100 to **99**. That `spend` entry is the evidence the whole design rests on: one cross-machine call produced a receipt **signed by both parties**, appended to the hash-chain ledger and gossiped to both machines.

   ![Credit ledger](images/admin-ledger.png)
   ![Node overview](images/admin-overview.png)

> Note the control case: calling `gemma4:12b` on A (which A holds locally) produces **no ledger entry at all** — local inference is not billed. That is by design, not a defect.

## 9. What this test proves

Mapping onto the three claims in the design documents:

1. **Complementary capability** — the models on both machines merge into a single access point; the client never needs to know which machine holds what.
2. **No centre** — no server brokered anything. A and B shook hands and forwarded directly.
3. **Settleable** (with credits on) — every cross-machine call leaves a receipt signed by both parties in a hash-chain ledger that anyone can independently recompute.

Point 3 is the empirical backing for the argument in [INCENTIVE.md](INCENTIVE.md) that a trusted circle does not need a chain: between two machines you own, signed receipts plus a hash chain are sufficient, with no consensus involved. **Only when the network opens to strangers does a real chain become necessary** — which is what [X402.md](X402.md) covers.
