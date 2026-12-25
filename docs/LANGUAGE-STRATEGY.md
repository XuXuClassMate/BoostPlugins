# Language Strategy

Status: decided. This document records the decision and the reasoning behind
it, including the parts that are inconvenient. It is not a claim that the
chosen split is optimal for every project — only that it fits what
BoostPlugins actually is.

## What BoostPlugins is, in one paragraph

BoostPlugins is a set of inference-time capability plugins (`math`, `code`,
`check`) plus an OpenAI-compatible proxy, for use in front of an
OpenAI-compatible model server. The current release is v0.1.2, pure Python
standard library, Python >= 3.10, zero dependencies. It is not on PyPI yet;
distribution today is a wheel attached to GitHub Releases and a Docker Hub
image. The core (`src/boostplugins/_core.py`, roughly 1,085 lines) contains
an AST-allowlist sandbox that executes model-written Python (via
`python -I`, macOS `sandbox-exec` where available, and POSIX resource
limits), `plugin_math` (program-aided language modeling with a boxed final
answer), `plugin_code` (CodeT-style dual execution with k=5 candidates),
`plugin_check` (a regex-based constraint finder, violation reporting, and
repair rounds), and `route()`. The Python proxy (`proxy.py`, roughly 339
lines) is a `ThreadingHTTPServer` implementing the strategies `auto`,
`cot`, `sc<N>`, `verify`, `think`, `math`, `code`, and `check`, exposed
also as virtual models of the form `<model>@<strategy>`, configured through
`BOOST_HOST`/`BOOST_PORT`, `LMS_URL`, `BOOST_STRATEGIES`, and
`BOOST_PARALLEL`.

Two facts drive everything below:

1. The product's essence is executing model-written Python under an AST
   allowlist sandbox, plus Python AST work for extracting and selecting
   tests in the code plugin. That is inherently Python-shaped.
2. The proxy is a long-lived resident process. That part is not inherently
   Python-shaped, and it is where Python is weakest: memory footprint,
   startup, and single-binary distribution.

BoostPlugins originated from the boost feature in NestGate. NestGate now
also has a Go boost proxy (implementing `cot`/`verify`/`sc`/`think`, with
`math`/`code`/`check` returning 501 there). So the question is not
hypothetical: there are already two implementations of overlapping surface,
and the strategy has to say which one owns what.

## The decision: hybrid

**Python remains the canonical core. Go is adopted for the resident proxy
shell. TypeScript is rejected as a primary language.**

- **Python (canonical core).** The sandbox, `math`, `code`, `check`, and
  routing logic stay in Python, standard library only. The Python proxy
  remains the full-featured reference implementation: every strategy works
  there, including `math` and `code`.
- **Go (resident proxy shell).** A Go binary serves as the always-on proxy:
  single static binary, low memory, standard-library HTTP, streaming. It
  implements auto-routing, `cot`, `sc`, `verify`, `think`, and `check`
  natively. `math` and `code` are explicitly delegated: the Go binary
  returns **501** for them until a Python bridge lands. That 501 is a
  documented, deliberate gap, not a silent fallback and not a degraded
  imitation.
- **TypeScript (rejected as primary).** A Node/Deno/Bun runtime adds weight
  without buying anything this product needs: no sandbox advantage for
  executing model-written Python (it would still spawn Python), no
  distribution advantage over a Go binary, and a second ecosystem to
  maintain. TypeScript would only re-enter the picture if a JavaScript SDK
  is demanded by users later — as an SDK, not as the core.

Why not a full port to Go or TypeScript? Because the port would not remove
Python. `math` and `code` execute model-written Python; any host language
still has to spawn a Python interpreter for them, and would additionally
have to re-implement — and re-audit — the AST-allowlist sandbox and the
Python AST test extraction/selection logic in a language where Python's
`ast` module is not available. The result would be two sandboxes to keep
safe instead of one, plus the loss of zero-dependency embeddability: today
the core can be vendored or imported anywhere Python >= 3.10 exists, with
nothing to install. A full port trades that away and still ships Python.

Why not stay Python-only? Because the resident proxy is the one component
that runs all day, and it is exactly where a single Go binary is plainly
better: lower idle memory, no interpreter/version management on the host,
trivial copying to another machine, and standard-library HTTP with
streaming. The strategies the Go shell implements natively
(`auto`/`cot`/`sc`/`verify`/`think`/`check`) are orchestration and text
checking; they do not need the sandbox. Keeping them Python-only out of
purity would ignore a real operational difference. Note the honest limit
of this argument: proxy overhead is small next to model inference time.
The Go shell is about footprint and distribution, not about making answers
faster in any way a user would measure end-to-end.

## Criteria

Ratings are qualitative and relative to this codebase, not benchmarks. No
performance numbers are claimed here because none have been measured for
this comparison; inventing some would be exactly the kind of inflation
this project tries to avoid in its benchmark reporting.

| Criterion | Stay Python-only | Go proxy shell + Python core (chosen) | TypeScript primary |
| --- | --- | --- | --- |
| Performance | Adequate; dominated by model latency. Threading HTTP server is fine at personal/small-team scale. | Better proxy concurrency and streaming behaviour; still dominated by model latency. No end-to-end speedup is claimed. | Adequate, similar to Python for this workload; no advantage that matters here. |
| Security | One sandbox to audit (AST allowlist + `python -I` + `sandbox-exec` + rlimits). Smallest trusted surface. | Same single Python sandbox; Go shell must not grow a second code-execution path. `math`/`code` stay 501 until the bridge reuses the audited sandbox. | Would need to spawn Python anyway, plus re-implement AST checks outside Python — a second, weaker sandbox story. |
| Resource use | Interpreter resident memory; fine on a workstation, noticeable on a small always-on box. | Lowest idle footprint for the resident process; Python only runs when the core/bridge is invoked. | Runtime resident memory comparable to or larger than Python; no win. |
| Distribution | Wheel via Releases + Docker today; not on PyPI yet. Needs a suitable Python on the host. | Single binary for the shell (copy and run); Python core still distributed as wheel/Docker. Two artifacts to release. | Needs a JS runtime or a bundled binary; npm presence does not help the sandbox problem. |
| Embeddability | Best: zero-dependency stdlib module, importable/vendored anywhere Python >= 3.10 runs. | Core keeps that property; the shell is a separate process, not embeddable as a library. | Embeddable in JS apps, which is not where this core's users are; loses Python embeddability. |
| Maintenance | One language, one implementation. Simplest. | Two languages, but a narrow seam: orchestration in Go, capability logic in Python. Risk is strategy drift between the shells; the parity matrix below exists to make drift visible. | Two ecosystems if Python remains for the sandbox (it must), with the seam in a worse place. |

The maintenance row is the real cost of the chosen option, and it should
not be waved away. Hybrid means every strategy change has to be thought
about twice, and the parity matrix is a standing obligation, not a
one-time table. The judgement is that the seam is narrow enough — request
orchestration versus capability execution — for that cost to stay bounded,
and that the alternative (duplicating the sandbox) is worse.

## Parity matrix

"Go shell" means the Go resident proxy described above. The NestGate Go
boost proxy today implements `cot`/`verify`/`sc`/`think` and returns 501
for `math`/`code`/`check`; `check` moving to native in the Go shell is
part of this strategy, and until it lands the honest status for `check`
in Go is "planned native, 501 in the current NestGate build".

| Strategy | Python core + proxy | Go proxy shell |
| --- | --- | --- |
| `auto` (routing) | Implemented | Implemented (native routing) |
| `cot` | Implemented | Implemented |
| `sc<N>` (self-consistency) | Implemented | Implemented |
| `verify` | Implemented | Implemented |
| `think` | Implemented | Implemented |
| `check` | Implemented (`plugin_check`) | Native implementation planned; 501 in the current NestGate Go build |
| `math` | Implemented (`plugin_math`, sandboxed) | **501** — delegated to Python; no native implementation until the Python bridge lands |
| `code` | Implemented (`plugin_code`, sandboxed) | **501** — delegated to Python; no native implementation until the Python bridge lands |
| Virtual models `<model>@<strategy>` | Implemented | Implemented for the strategies the shell serves; `@math`/`@code` return 501 |

Rules that keep this matrix honest:

- A 501 must say so plainly in the response; the Go shell must never
  silently substitute a weaker strategy (for example answering a `math`
  request with plain `cot`) and present it as the requested one.
- A strategy is only marked implemented in Go when it behaves the same as
  the Python reference on the shared test cases, not merely when it
  returns something plausible.
- When the Python bridge lands, `math`/`code` in Go must call the same
  audited Python sandbox. A Go-side re-implementation of code execution
  would reopen the two-sandboxes problem and needs its own security
  review and an update to this document before it ships.

## Migration and compatibility policy

- **No breaking change for Python users.** The Python package, its proxy,
  strategy names, virtual-model syntax, and environment variables
  (`BOOST_HOST`/`BOOST_PORT`, `LMS_URL`, `BOOST_STRATEGIES`,
  `BOOST_PARALLEL`) remain supported. The Go shell is additive.
- **Python stays the reference.** If the two shells disagree on strategy
  behaviour, the Python implementation defines correct behaviour until a
  deliberate, documented change says otherwise.
- **Zero-dependency rule for the core.** The Python core remains standard
  library only. Adding a dependency would need a justification strong
  enough to amend this document, because embeddability is a load-bearing
  part of the decision.
- **Versioning.** The Python package and the Go shell version
  independently, but each release notes which parity-matrix state it
  corresponds to, so users are not left guessing which strategies a given
  binary actually serves.
- **Deprecation, if ever needed, is announced before it happens.** If a
  future decision retires the Python proxy (for example once the Go shell
  plus bridge reaches full parity), that would be announced in the
  changelog with a migration path, not done silently. No such retirement
  is currently planned.
- **NestGate relationship.** BoostPlugins is the standalone library +
  proxy; NestGate consumes it rather than forking the capability logic,
  and the Go shell is shared rather than duplicated. See
  [ROADMAP.md](ROADMAP.md).

## What would change this decision

- **A Python bridge that proves unreliable or too slow in practice.** If
  delegating `math`/`code` from Go turns out to be operationally painful,
  the fallback is Python-proxy-only for those strategies (status quo),
  not a rushed Go sandbox.
- **Demand for a JavaScript SDK.** That would justify a TypeScript client
  SDK talking to the proxy — still not a TypeScript core.
- **The sandbox stops being central.** If future capabilities no longer
  execute model-written Python, the main argument for a Python core
  weakens and a fuller Go port becomes a legitimate question again.
- **Maintenance drift.** If the parity matrix keeps slipping — strategies
  behaving differently across shells despite the rules above — that is
  evidence the seam is not as narrow as assumed, and consolidating on one
  shell should be reconsidered.
- **Distribution pressure.** If most users turn out to run only the proxy
  and never embed the library, the embeddability argument weakens; if
  most embed the library, the Go shell matters less. Either observation,
  backed by actual usage rather than speculation, should feed a revision.

## 中文摘要

**决定：混合方案（hybrid）。** Python 继续作为权威核心（canonical
core），Go 只做常驻代理外壳（resident proxy shell），TypeScript 不作为
主语言。

理由：这个产品的本质是在 AST 白名单沙箱里执行模型写的 Python 代码，
以及用 Python AST 做代码插件的测试提取与选择。无论用 Go 还是
TypeScript 全量重写，`math`/`code` 仍然必须启动 Python 解释器来执行，
同时还得在没有 Python `ast` 模块的环境里重写并重新审计一遍沙箱——
等于维护两个沙箱，还丢掉现在「零依赖、可直接嵌入任何 Python >= 3.10
环境」的特性。反过来，纯 Python 也不理想：代理是全天常驻的进程，
Go 的单二进制、低内存、标准库 HTTP 与流式支持在这一层有实实在在的
优势（但要说清楚：端到端延迟主要由模型推理决定，Go 外壳解决的是
占用与分发问题，不承诺让回答变快）。

分工：Go 外壳原生实现 `auto` 路由、`cot`、`sc`、`verify`、`think`、
`check`；`math` 和 `code` 明确委托给 Python，在 Python bridge 落地
之前 Go 二进制对它们返回 **501**，不做静默降级、不冒充已实现。
Python 代理保持全功能参考实现，现有策略名、虚拟模型
`<model>@<strategy>` 和环境变量都不变。TypeScript 运行时更重、沙箱
方面没有任何优势，只有将来用户明确需要 JS SDK 时才考虑，而且是
做 SDK、不是做核心。

代价也要说清楚：混合方案意味着两种语言、策略行为要在两个外壳之间
保持一致，上面的 parity matrix（一致性矩阵）是长期义务而非一次性
表格。如果将来沙箱不再是产品核心、或两个外壳的行为持续漂移、
或实际使用数据显示用户只用代理不用库，这个决定都应该重新评估。
