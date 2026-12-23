# Roadmap / 路线图

This roadmap lists direction, not promises. There are no dates: this is a
small project, and a date invented for appearance would be worse than no
date. Statuses are marked honestly:

- **Done / 已完成** — shipped and usable today.
- **In progress / 进行中** — actively being worked on, not yet shipped.
- **Planned / 计划中** — agreed direction, not started or not yet real.

Background for the language split referenced below:
[LANGUAGE-STRATEGY.md](LANGUAGE-STRATEGY.md). Benchmark rules referenced
below: [BENCHMARK-METHOD.md](BENCHMARK-METHOD.md).

## Now / 现在

### Done / 已完成

- **Core capability plugins.** `math` (program-aided, boxed answer),
  `code` (CodeT dual execution, k=5), and `check` (constraint finding,
  violation reporting, repair rounds), plus `route()` for auto-routing.
  Pure Python standard library, Python >= 3.10, zero dependencies.
- **Sandboxed execution.** Model-written Python runs under an AST
  allowlist, `python -I`, macOS `sandbox-exec` where available, and POSIX
  resource limits.
- **Python OpenAI-compatible proxy.** Strategies `auto`, `cot`, `sc<N>`,
  `verify`, `think`, `math`, `code`, `check`; virtual models
  `<model>@<strategy>`; configuration via `BOOST_HOST`/`BOOST_PORT`,
  `LMS_URL`, `BOOST_STRATEGIES`, `BOOST_PARALLEL`.
- **Releases.** v0.1.2, distributed as a wheel on GitHub Releases and a
  Docker Hub image. Not on PyPI yet (see Next).
- **Paired benchmark reporting.** Existing results in
  [../BENCHMARKS.md](../BENCHMARKS.md) use a paired design with McNemar
  testing and honest noise reporting, on one small model. One model is a
  real limitation and is stated as such wherever the numbers appear.

### In progress / 进行中

- **Plugin metadata and registry.** Adding explicit cost and applicability
  metadata (`COST`, `WHEN`) to each capability and a registry that exposes
  it, so routing and documentation stop relying on tribal knowledge. The
  contract is specified in [PLUGINS.md](PLUGINS.md); until the metadata
  lands in code, that document describes the target contract.
- **Documentation set.** Language strategy, this roadmap, the plugin
  contract, and the benchmark methodology addendum. (This batch of
  documents is part of that work; it counts as done when merged, not
  before.)
- **NestGate de-duplication, first step.** Agreeing the boundary:
  BoostPlugins is the standalone library + proxy, NestGate consumes it,
  and the Go proxy shell is shared instead of maintained twice. The
  agreement is the in-progress part; the code movement follows in Next.

## Next / 接下来

### Planned / 计划中

- **Publish to PyPI.** Today installation means a wheel URL from Releases
  or Docker. PyPI publication is planned so `pip install` works normally;
  until it happens, docs must keep saying it is not on PyPI.
- **Go proxy shell parity.** The Go resident proxy implements
  auto-routing, `cot`, `sc`, `verify`, `think`, and `check` natively.
  (NestGate's current Go boost proxy covers `cot`/`verify`/`sc`/`think`
  with `math`/`code`/`check` at 501, so native `check` in Go is part of
  this item.) `math` and `code` return an explicit 501 in the Go binary
  until the Python bridge below lands; the Python proxy remains
  full-featured meanwhile.
- **Python bridge for `math`/`code` in the Go shell.** Delegate those two
  strategies from Go to the existing audited Python sandbox — not a
  second, Go-side code-execution implementation. Until this ships and is
  verified against the Python reference behaviour, the 501 stays.
- **Benchmark registry and cost reporting.** A structured registry of
  benchmark runs (model, dataset, strategy, paired counts, significance,
  and cost: extra calls, tokens, latency) so results are comparable
  across runs instead of scattered in prose. Cost reporting becomes
  required for future runs; see [BENCHMARK-METHOD.md](BENCHMARK-METHOD.md).
- **NestGate de-duplication, code step.** Remove duplicated boost logic
  between the two repos: capability logic lives in BoostPlugins, NestGate
  consumes it, and the Go shell is one shared implementation. Done when
  a strategy fix lands in exactly one place.

## Later / 以后

### Planned / 计划中

- **Authentication for an exposed proxy.** The proxy is currently meant
  for trusted/local use. Before anyone is encouraged to expose it beyond
  that, it needs real authentication — passkey-based auth is the
  direction under consideration, alongside a plain shared-secret option
  for simple deployments. Until then, documentation must keep saying:
  do not expose the proxy to untrusted networks. This item gates any
  "hosted"/remote-use story.
- **More capabilities — only with paired evidence.** New plugins or
  strategies are welcome in principle, but a capability becomes
  default-on only after a paired benchmark against the current baseline
  shows it helps, with discordant pairs and cost reported (see
  [BENCHMARK-METHOD.md](BENCHMARK-METHOD.md)). "It felt better in a few
  chats" is enough to experiment behind a flag, not enough to enable by
  default. Capabilities that cannot be measured this way stay opt-in and
  are labelled as such.
- **More models in benchmarks.** Current published numbers come from one
  small model. Extending paired runs to additional models (and saying
  plainly where a strategy stops helping) is planned, subject to compute
  and time; no specific models or dates are promised here.
- **JavaScript SDK, only if demanded.** TypeScript is rejected as a
  primary language (see [LANGUAGE-STRATEGY.md](LANGUAGE-STRATEGY.md)).
  If users actually ask for a JS client, a thin SDK over the proxy API
  is the shape it would take — not a port of the core.

## Explicitly not planned / 明确不做

- **A full Go or TypeScript port of the core.** It would still spawn
  Python for `math`/`code` and would duplicate the audited sandbox. See
  the language strategy for the full reasoning and for what evidence
  would reopen the question.
- **Silent degradation.** No strategy may quietly substitute a weaker
  one and present the result as the requested strategy. Unimplemented
  means an explicit error (501 in the Go shell), every time.
- **Marketing numbers.** No benchmark claim without the paired counts,
  significance, model, and cost behind it. If a result is noise, it is
  reported as noise.

## 中文摘要

现在（Now）：`math`/`code`/`check` 三个插件、AST 白名单沙箱、Python
版 OpenAI 兼容代理和 v0.1.2（Releases wheel + Docker，尚未上 PyPI）
已完成；插件元数据/注册表、文档集、与 NestGate 的去重边界划分进行中。
接下来（Next）：发布到 PyPI；Go 代理外壳补齐原生 `check` 并通过
Python bridge 委托 `math`/`code`（在此之前 Go 版对这两项明确返回
501）；基准测试注册表与成本报告；NestGate 去重的代码落地。以后
（Later）：代理对外暴露前先做认证（考虑 passkey）；新能力只有在
配对基准证明有效后才默认开启；在更多模型上跑配对测试；JS SDK
仅在用户确实需要时才做。明确不做：核心的 Go/TS 全量移植、静默降级、
没有配对数据支撑的宣传数字。本路线图不承诺日期，状态以实际合并
为准。
