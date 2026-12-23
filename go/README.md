# BoostPlugins proxy (Go)

An OpenAI-compatible proxy that spends more compute at answer time, without
changing the model — a Go port of the Python proxy in
`src/boostplugins/proxy.py` (plus `_core.py` routing/check logic). Zero
third-party dependencies; standard library only.

```
client -> BoostPlugins proxy 127.0.0.1:1235 -> upstream 127.0.0.1:1234 (LM Studio, vLLM, ...)
```

For every model the upstream serves, the proxy also lists virtual models
named `<model>@<strategy>`. Choosing one applies that strategy; the plain
model name is passed through untouched (including streaming).

## Build & run

```sh
cd go
go build -o boostplugins ./cmd/boostplugins
./boostplugins            # reads the environment below
./boostplugins --help
./boostplugins --version
```

Cross-compile for Apple Silicon: `GOOS=darwin GOARCH=arm64 go build ./...`

Then point any OpenAI client at `http://127.0.0.1:1235/v1` and pick a model
named `<model>@<strategy>`, e.g. `your-model@auto`.

## Strategies

| Strategy | Behaviour |
|---|---|
| `auto` | Routes per request: check > code > math > cot (same `route()` as `_core.py`). Routing to math/code returns 501 (see parity). |
| `cot` | Step-by-step reasoning system prompt, `Final answer:` line. |
| `sc<N>` | Self-consistency: N independent reasoned answers (temperature 0.7 unless set), majority vote on the final answer; open-ended questions get a pick call. N is clamped to 2..64. |
| `verify` | Draft → model checks the draft for errors → corrected final answer. |
| `think` | Native thinking switch (Gemma: `<\|think\|>` system turn; Qwen: `/think`); other models fall back to `cot`. Prefix to combine: `think-sc5`, `think-verify`. |
| `check` | Verifiable constraints in the request (word counts, commas, case, ends-with phrase, quotes, JSON, bullets, P.S., `<<title>>`, `***` paragraphs, `*highlights*`, keywords) are checked by code; up to 2 repair rounds, keeping a rewrite only if it is no worse. |
| `math`, `code`, `code<N>`, `code-quick` | **501 in the Go proxy** — they need the Python sandbox/test harness. Use the Python proxy. |

Strategy results return as `chat.completion` (or SSE chunks when
`stream=true`) with summed `usage` and `boost{strategy, secs}`.

## Environment

| Variable | Default | Meaning |
|---|---|---|
| `BOOST_HOST` | `127.0.0.1` | Address to bind (use `0.0.0.0` in a container) |
| `BOOST_PORT` | `1235` | Port to listen on |
| `LMS_URL` | `http://127.0.0.1:1234` | Upstream OpenAI-compatible server |
| `BOOST_STRATEGIES` | `auto,math,code,check,cot,sc5,think` | Virtual strategies listed in `/v1/models` |
| `BOOST_PARALLEL` | `4` | Concurrent upstream calls per question (max 64) |
| `BOOST_API_KEY` | _(unset)_ | If set, clients must send it as `Authorization: Bearer …` (or `x-api-key`). `/health` stays open. |
| `LMS_API_KEY` | _(unset)_ | If set, sent to the upstream as a Bearer token |
| `BOOST_TIMEOUT_SECS` | `900` | Per-request upstream timeout |
| `BOOST_MAX_BODY_MB` | `10` | Max request body size in MiB (413 beyond) |
| `BOOST_RATE_LIMIT_RPM` | `0` (off) | Per-client-IP token-bucket limit, requests/minute |

The first five match the Python proxy exactly; the rest are Go additions.

## Parity matrix vs the Python proxy

| Area | Python (`proxy.py` + `_core.py`) | Go | Notes |
|---|---|---|---|
| Listen / upstream defaults | `127.0.0.1:1235` → `http://127.0.0.1:1234` | same | |
| `/health` | `{status: true, strategies}` | same | |
| `/v1/models` | base models + `@strategy` variants, embed models skipped | same | embed match is case-insensitive in Go |
| Plain model passthrough | raw, chunked streaming | raw, flush-per-chunk streaming | Go also strips hop-by-hop headers |
| `cot` / `verify` / `sc<N>` prompts | `COT_SYSTEM`, `VERIFY_PROMPT`, `PICK_PROMPT` | byte-identical | |
| Final-answer extraction | `FINAL_RE` / `NUM_RE`, think-block + Harmony stripping | same regexes (RE2-adapted) | `(?![a-z])` lookahead becomes a consumed tail |
| `think` (gemma/qwen/fallback, combos) | yes | yes | `max_tokens` floor 4096 preserved |
| `auto` routing | check > code > math > cot | same `route()` port | |
| `check` constraints/violations/repair | `find_constraints` / `violations`, 2 rounds, keep better-or-equal | faithful port, same violation wording | word counting is Unicode-aware in both |
| `math` | program-aided, Python sandbox | **501** | parity gap, see migration |
| `code` / `code<N>` / `code-quick` | generate–test–select–repair | **501** | parity gap, see migration |
| Usage summing | integer fields only | same | |
| SSE for strategy results | 400-char chunks + `[DONE]` | 400-rune chunks + `[DONE]` | |
| Upstream errors | status + first 500 chars in an error object | status + body capped at 64 KiB, passed through | |
| Auth / rate limit / body limit | none | optional, off by default | Go hardening |
| Shutdown | Ctrl-C | SIGINT/SIGTERM graceful (60s drain) | |

Known small deviations: `sc<N>` is clamped to 64 samples (Python is
unbounded); a non-string system/user content where Python would raise a
type error falls back gracefully (separate system message / cot); unknown
strategy and malformed requests return JSON 400s instead of dropping the
connection.

## Security notes

- Binds `127.0.0.1` by default. If you bind `0.0.0.0`, set `BOOST_API_KEY`
  (compared in constant time) and consider `BOOST_RATE_LIMIT_RPM`.
- Client credentials are never forwarded upstream: `Authorization` /
  `x-api-key` are stripped, and only `LMS_API_KEY` (if set) is sent on.
  This matters when `BOOST_API_KEY` is the proxy's own secret.
- Request bodies are capped (`BOOST_MAX_BODY_MB`); upstream error bodies
  are capped at 64 KiB when passed through.
- Logs contain method, path (no query string), status and duration only —
  never prompts, bodies, or keys. The startup line redacts any userinfo in
  `LMS_URL`.
- Rate limiting keys on the TCP peer address; `X-Forwarded-For` is not
  trusted. Put a real front end in charge of limits if you proxy further.
- No `WriteTimeout` is set (it would kill long generations/streams);
  `ReadHeaderTimeout` bounds slow-loris header trickle, and every upstream
  call carries the `BOOST_TIMEOUT_SECS` context timeout.

## Migration path

The Go proxy covers everything except `math`/`code`, which execute
model-written Python in `_core.py`'s sandbox. Planned bridge: have the Go
proxy forward `@math`/`@code*` (and `auto` requests routed there) to a
Python proxy sidecar instead of returning 501, e.g. via a
`BOOST_PYTHON_BRIDGE_URL` setting, so one endpoint serves all strategies
while the sandbox stays in Python. Until then, run the Python proxy for
math/code workloads, or point those virtual models at it directly.
