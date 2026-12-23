# BoostPlugins

**Model-agnostic, inference-time capability plugins for any OpenAI-compatible LLM.**

English · [简体中文](README.zh-CN.md)

**BoostPlugins** spends a little more compute *at answer time* to do the things small local
models are bad at — arithmetic, code that actually runs, and following picky instructions
— **without changing the model**. It is an inference-time harness, not a fine-tune: no
training, no weights, no adapters. Pure Python standard library, zero required
dependencies.

It began as the "Boost" proxy inside [NestGate](https://github.com/InnoNestX/NestGate) and
is published here as a small standalone library so anyone can drop it in front of their own
model.

## The three capabilities

| Capability | What it does |
|---|---|
| **math** | The model writes ONE Python program that computes the answer and prints it; a sandbox runs it; the model answers from the printed result (program-aided reasoning / PAL). |
| **code** | Generate several candidate solutions; run each against the request's own examples **and** tests the model writes separately; keep the candidate the evidence supports most (dual-execution agreement, CodeT-style); send failing cases back for a repair. |
| **check** | Find the verifiable constraints in a request (length, case, punctuation, JSON, lists, required endings, keyword rules…); check the draft against them in code; send any violations back to the model to fix. |

Plus universal strategies in the bundled proxy: `auto` (route per request), `cot`,
`sc<N>` (self-consistency), `verify` (draft → self-check → final), and `think` (switch on a
model's native reasoning mode).

## Does it actually help?

Measured on **one** model — `gemma-4-e4b` class, 4-bit MLX, served by LM Studio on Apple
Silicon. Paired runs, same items for plain vs. boosted. **Your results will vary by model
and benchmark** — treat these as "what this harness did for one small local model", not a
universal claim.

| Capability | Benchmark | Plain | Boosted | Δ |
|---|---|---:|---:|---:|
| code | HumanEval+ (164) | 79.3% | 86.6% `@code` | **+7.3pp** |
| code | MBPP+ (377) | 67.9% | 74.8% `@code-quick` | **+6.9pp** |
| code | LiveCodeBench (175) | 36.0% | 35.4% | ~flat |
| check | IFEval prompt-level (120) | 80.0% | 86.7% `@check` | **+6.7pp** |
| check | IFEval instruction-level | 85.3% | 89.5% | **+4.2pp** |
| math | MATH500 (200) | 26.5% | 83.5% `@math` | **+57pp** |
| math | GSM8K (200) | 92.5% | 92.5% | saturated |

Honest notes:

- **code** gains are the most robust (significant on HumanEval+/MBPP+ under a McNemar
  paired test). On harder competitive problems (LiveCodeBench) there was no gain — the
  harness mostly fixed truncated outputs rather than raising the pass rate.
- **check** figures are a single paired run (not yet significance-tested).
- **math** (0.1.2): `@math` now ends its answer with the final result in `\boxed{}`. A trace
  diagnostic of the old `@math` showed that 93 of its 124 MATH500 misses were programs that had
  computed the **correct** answer, which was then lost in presentation (no `\boxed{}`, a stray
  `**`, `3/2` instead of `\frac{3}{2}`). On the same 200 questions and machine, `@math` went
  **38.0% → 83.5%** (97 questions gained, 6 lost; McNemar p ≈ 3×10⁻²²). The plain baseline
  (26.5%) was measured earlier with the same prompt and harness; the plain model also often
  skips the requested `\boxed{}`, so part of the gap is answer-format compliance rather than
  raw reasoning. GSM8K was already saturated, so boosting does nothing there.
- Self-consistency (`sc5`) and an extended-constraint variant were also tried and did
  **not** net-help this model — they are not enabled by default. We report what we measured.

Full methodology, run-to-run noise, per-failure attribution, and every lever that did
**not** help are documented in **[BENCHMARKS.md](BENCHMARKS.md)**.

## Install

```bash
pip install https://github.com/XuXuClassMate/BoostPlugins/releases/download/v0.1.2/boostplugins-0.1.2-py3-none-any.whl
```

Not on PyPI yet — install a wheel from [Releases](https://github.com/XuXuClassMate/BoostPlugins/releases), or the latest source with
`pip install git+https://github.com/XuXuClassMate/BoostPlugins`. The project is called **BoostPlugins**; the Python package, `import`
name and command stay lowercase `boostplugins`.

Requires Python 3.10+. No dependencies. (The `code`/`math` sandbox is strongest on macOS;
see [SECURITY.md](SECURITY.md).)

## Use it — two ways

### 1) As a drop-in proxy (any OpenAI client)

Start a local OpenAI-compatible server (LM Studio, vLLM, llama.cpp server, …) on `:1234`,
then:

```bash
boostplugins          # listens on 127.0.0.1:1235, upstream http://127.0.0.1:1234
```

Point any OpenAI client at the proxy and append `@<strategy>` to the model name:

```python
from openai import OpenAI
client = OpenAI(base_url="http://127.0.0.1:1235/v1", api_key="not-needed")
r = client.chat.completions.create(
    model="your-local-model@auto",
    messages=[{"role": "user", "content": "Write a Python function is_prime(n) and 3 tests."}],
)
print(r.choices[0].message.content)
```

Or run it from Docker Hub (multi-arch):

```bash
docker run --rm -p 1235:1235 --add-host=host.docker.internal:host-gateway \
  -e LMS_URL=http://host.docker.internal:1234 xuxuclassmate/boostplugins:0.1.2
```

Configure with the environment: `BOOST_HOST` (bind address, default `127.0.0.1`; set `0.0.0.0`
to expose it, e.g. in a container), `BOOST_PORT`, `LMS_URL`, `BOOST_STRATEGIES`, `BOOST_PARALLEL`. Run `boostplugins --help` for details.

### 2) As a library (call a capability with your own model)

```python
import boostplugins

# `complete(body, messages, **over) -> (text, usage)` wraps your model.
text, usage = boostplugins.plugin_math(complete, body, msgs, fallback)

# route() picks a capability for a request:
boostplugins.route("If 3 apples cost $1.20, how much do 7 cost?")  # -> "math"
```

See [`examples/`](examples/) for a runnable `complete` backed by any OpenAI-compatible
endpoint.

## How it is laid out (and how to extend it)

```
boostplugins/
  _core.py                 the audited engine (sandbox + all capability logic)
  proxy.py                 the OpenAI-compatible proxy + `boostplugins` command
  capabilities/
    math.py  code.py  check.py   one path per capability, each exposing NAME, SUMMARY, run
```

Every capability shares one audited sandbox and lives on its own import path. To add a new
capability, drop a module in `capabilities/` that exposes `NAME`, `SUMMARY` and `run(...)`,
then register it in `capabilities/__init__.py`.

## Security

`math` and `code` run model-written Python in a sandbox. **Please read
[SECURITY.md](SECURITY.md)** — the OS-level fence is macOS-only; on Linux/Windows the guard
is a static allowlist plus resource limits, so run untrusted model output in a container.

## Docs

- [Language strategy](docs/LANGUAGE-STRATEGY.md) — Python core + Go proxy shell
- [Plugins](docs/PLUGINS.md) — capability metadata and how to add one
- [Benchmark method](docs/BENCHMARK-METHOD.md) — paired comparisons and cost accounting
- [Roadmap](docs/ROADMAP.md)

## License & credit

Apache-2.0. Built by **XuXuClassMate**, together with Claude. Derived from NestGate's Boost
proxy. Contributions welcome — issues and PRs on GitHub.
