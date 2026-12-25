# Plugin Contract

This document specifies the contract a capability plugin must satisfy to
be part of BoostPlugins: how it identifies itself, how it calls the model,
what it returns, what cost/applicability metadata it declares, and what
testing and security bar it has to clear. The three existing capabilities
— `math`, `code`, `check` in `src/boostplugins/_core.py` — are the
reference implementations. The `COST` and `WHEN` metadata fields described
here are being added; until they land in code, this document is the target
contract for that work, and new plugins should be written against it.

A plugin is an inference-time strategy: it spends extra model calls,
tokens, and/or local computation to do something a single plain completion
does badly. That trade is the whole point, and it is also why the contract
insists on declared cost and measured benefit. A plugin that cannot say
what it costs and when it helps does not belong in the registry.

## Identity: `NAME` and `SUMMARY`

Every plugin module (or plugin object registered with the registry)
declares:

```python
NAME = "math"          # short, lowercase, stable identifier
SUMMARY = "Program-aided math: model writes Python, sandbox executes it, boxed answer returned."
```

Rules:

- `NAME` is the public identifier. It is what appears in strategy
  selection (for example the `math` in `<model>@math`), in logs, in
  benchmark reports, and in the registry. Once published, it does not
  change meaning; renaming a plugin is a breaking change and goes through
  the changelog.
- `NAME` must not collide with a built-in proxy strategy name (`auto`,
  `cot`, `sc<N>`, `verify`, `think`) unless the plugin *is* that
  strategy's implementation.
- `SUMMARY` is one honest sentence: what the plugin does and, where
  relevant, how. No superlatives, no accuracy claims. Accuracy claims
  belong in benchmark reports with numbers attached, not in metadata.
- The summary must not promise behaviour the plugin does not have. If a
  plugin only handles a subset of inputs (for example only constraints
  its regex finder recognises), the summary or `WHEN` says so.

## The `run` entry point

```python
def run(complete, messages, **options):
    """Run the capability.

    complete: the model-calling callable described below.
    messages: the conversation, OpenAI-style list of {"role", "content"}.
    options:  strategy options (for example sample count, repair rounds);
              unknown options must be ignored or rejected explicitly,
              never silently reinterpreted.

    Returns (content, usage) as described below.
    """
```

Rules:

- `run` must not mutate the caller's `messages` list or the dicts in it.
  Build new lists for intermediate prompts.
- `run` must be safe to call concurrently from multiple threads (the
  proxy is a `ThreadingHTTPServer`). No shared mutable module-level state
  that one request can observe from another; per-request state lives in
  locals or in an object created per call.
- `run` must respect the caller's time budget as far as it controls it:
  every model call and every sandbox execution it starts has a timeout,
  and on timeout it fails explicitly or falls back to a documented,
  labelled fallback — never hangs the request indefinitely.
- Failure must be explicit. If the plugin cannot do its job (model output
  unparseable, sandbox rejected the code, no candidate passed), it either
  raises a clear error or returns the best available answer together with
  usage/metadata that makes the degradation visible. It must never
  fabricate a result (for example inventing a boxed answer the sandbox
  did not produce) or present a plain completion as if the capability had
  run.
- Options have documented defaults, and the defaults are the ones that
  were benchmarked. Changing a default (for example the code plugin's
  k=5) is a behaviour change that needs re-benchmarking before it becomes
  the new default; see "Testing expectations".

## The `complete()` contract

Plugins never talk to a model server directly. They receive a `complete`
callable from the host (library caller or proxy), which is the single
seam for model access:

```python
content, usage = complete(messages, **sampling_options)
```

- `messages` is an OpenAI-style list of `{"role", "content"}` dicts.
- `sampling_options` may include things like `temperature` and
  `max_tokens`. A plugin should pass only options it has a reason for;
  in particular, a plugin that needs diverse samples (self-consistency,
  candidate generation) sets temperature deliberately, and a plugin that
  needs a deterministic extraction sets it low deliberately. "Whatever
  the default is" is not a sampling strategy.
- The return is `(content, usage)`: `content` is the assistant message
  text (a string), `usage` is the usage mapping described below for that
  single call. Hosts whose underlying client returns richer objects must
  normalise to this shape before handing `complete` to a plugin; plugins
  must not depend on provider-specific response objects.
- `complete` may raise on transport/server errors. Plugins should let
  such errors propagate (after any documented retry policy) rather than
  swallowing them into a fake answer. Retries, if any, are bounded and
  counted in usage/cost reporting.
- A plugin must not assume it can make unlimited calls. The number of
  calls it makes is part of its declared cost (see `COST`), and
  data-dependent loops (repair rounds, resampling until a candidate
  passes) must have a hard cap stated in the metadata.

This seam is what keeps plugins model-agnostic and testable: a test can
pass a fake `complete` that returns canned responses, and the benchmark
harness can count calls and tokens exactly because every model call goes
through it.

## The usage return

`run` returns `(content, usage)` where `content` is the final answer text
and `usage` aggregates **everything the plugin spent**, not just the last
call:

```python
usage = {
    "calls": 6,                    # total complete() calls made
    "prompt_tokens": 12345,        # summed over all calls, if reported
    "completion_tokens": 2345,     # summed over all calls, if reported
    "total_tokens": 14690,
}
```

Rules:

- `calls` is always present and always exact — it is counted locally and
  never estimated.
- Token fields are summed from what `complete` reported. If the upstream
  server does not report tokens for some call, the plugin must not invent
  a number: it either omits the token fields or marks them as partial in
  a documented way. Estimated tokens presented as measured tokens would
  poison the cost reporting in [BENCHMARK-METHOD.md](BENCHMARK-METHOD.md).
- Usage includes failed and retried calls. Cost that was spent is cost,
  even if the attempt was discarded.
- If a plugin runs local computation that matters (sandbox executions),
  it may report it as extra fields (for example `"sandbox_runs": 5`),
  but extra fields must not reuse the names above with different meaning.

## Cost and applicability metadata: `COST` and `WHEN`

These fields are being added so that routing, documentation, and users
can see the trade a plugin makes *before* enabling it. They are
declarations to be checked against measurement, not marketing copy.

```python
COST = {
    "extra_calls": "1 + up to R repair rounds",  # human-readable, with the cap
    "calls_typical": None,        # measured typical total calls, or None if unmeasured
    "tokens": "roughly 2-4x a plain completion", # qualitative unless measured
    "latency": "serial repair rounds; latency grows with rounds used",
    "sandbox": True,              # does it execute model-written code?
}

WHEN = {
    "use_when": "The prompt contains explicit, checkable constraints "
                "(length, format, required/forbidden content).",
    "avoid_when": "No explicit constraints, or constraints are semantic "
                  "rather than mechanically checkable.",
    "routing": "auto may select this when constraints are detected; "
               "otherwise opt-in via the check strategy.",
}
```

Rules:

- `COST["extra_calls"]` states the call structure including hard caps
  (for example the code plugin's k=5 candidates, the check plugin's
  maximum repair rounds). "A few extra calls" is not acceptable.
- Measured fields (`calls_typical`, token multipliers) are filled in only
  from actual benchmark or usage data, with the source identifiable. If
  unmeasured, they say so (`None` / "unmeasured") rather than carrying a
  plausible-looking guess.
- `COST["sandbox"]` is mandatory and must be accurate: it tells reviewers
  and users that the plugin executes model-written code and therefore
  falls under the security rules below.
- `WHEN["use_when"]` and `WHEN["avoid_when"]` are both required. A plugin
  that claims to help everywhere is claiming something no inference-time
  strategy has ever done; the avoid case is where honesty lives. Known
  failure modes (input shapes where the plugin makes things worse, or
  where it silently does nothing) belong in `avoid_when`.
- `WHEN["routing"]` states whether `auto` may select the plugin, under
  what detected condition, or whether it is explicit opt-in only.
  Default-on routing requires the benchmark bar below.

The registry exposes `NAME`, `SUMMARY`, `COST`, and `WHEN` together so
that `auto` routing, docs generation, and benchmark reporting all read
the same declarations instead of restating them.

## Adding a capability

1. **State the hypothesis first.** What does a plain completion do badly,
   what does the plugin do instead, and what will it cost? Write this
   down (it becomes `SUMMARY`/`WHEN`) before writing the strategy.
2. **Implement against the contract.** `NAME`, `SUMMARY`, `COST`, `WHEN`,
   and `run(complete, messages, **options)` returning `(content, usage)`.
   Standard library only — the core's zero-dependency rule applies to
   plugins (see [LANGUAGE-STRATEGY.md](LANGUAGE-STRATEGY.md)).
3. **Register it** so it is reachable as a named strategy and, if
   applicable, as a virtual model `<model>@<name>`. Registration must not
   make it default-on or auto-routed; that comes later, if earned.
4. **Unit-test with a fake `complete`.** Cover: the happy path, malformed
   model output, `complete` raising, hitting every cap (samples, repair
   rounds), and usage accounting (calls counted exactly, tokens summed,
   retries included). Tests must not require a live model.
5. **Benchmark it paired** against the current baseline (plain or the
   strategy it would replace), following
   [BENCHMARK-METHOD.md](BENCHMARK-METHOD.md): same items, discordant
   pairs reported, McNemar exact test, cost reported alongside accuracy.
6. **Promote only on evidence.** Default-on or auto-routing requires the
   promotion bar in the benchmark method doc. A plugin that does not
   clear it can still ship as explicit opt-in, labelled with its measured
   result — including if the result is "no significant difference".

## Testing expectations

- **Paired benchmark before default-on.** No exceptions for "obviously
  better" strategies. Inference-time tricks that obviously help on five
  hand-picked prompts routinely wash out, or reverse, on a few hundred
  paired items; that is precisely what the paired design exists to
  catch. The existing published results (paired, McNemar, honest noise
  reporting, one small model) are the standard to match, and their
  single-model limitation is the standard to be honest about.
- **Report cost with accuracy.** Extra calls, tokens, and latency per
  item, next to the accuracy delta. A gain bought at 10x cost is a
  different product decision from the same gain at 1.2x, and readers
  cannot tell which they are looking at unless both numbers are present.
- **Report the discordant pairs.** Items where the plugin fixed a wrong
  answer and items where it broke a right one. Net delta alone hides
  churn; a plugin that fixes 20 and breaks 18 is not the same as one
  that fixes 2 and breaks 0, even at the same net.
- **Noise is reported as noise.** If the paired test does not support a
  difference, the report says so. Re-running until a run looks good, or
  selecting the best of several runs without disclosing the others, is
  not acceptable.
- **Regression tests for the contract.** Usage accounting, caps, error
  propagation, and thread-safety assumptions get unit tests with a fake
  `complete`, so they are checked on every change without a live model.

## Security rules for sandbox-touching plugins

A plugin with `COST["sandbox"] == True` executes model-written code. Model
output is untrusted input — it can be manipulated by the prompt, by
retrieved content, or by a compromised upstream — so it is treated with
the same suspicion as arbitrary user code. The existing sandbox
(AST allowlist, `python -I`, macOS `sandbox-exec` where available, POSIX
resource limits) is the one audited execution path.

- **Use the existing sandbox. Do not build another one.** No plugin may
  `eval`/`exec` model output in-process, spawn an unsandboxed interpreter,
  or invent its own allowlist. If the sandbox cannot express what a
  plugin needs, that is a sandbox change requiring its own review, not a
  plugin-local workaround.
- **Allowlist, never denylist.** The sandbox permits specific AST nodes,
  names, and imports; everything else is rejected. A plugin must not
  request "just one more" powerful primitive (file I/O, network,
  subprocess, reflection escapes) without a security review that updates
  the threat model. Convenience is not a justification.
- **Resource limits are not optional.** Every execution runs with CPU/
  memory/time limits and a hard timeout. A plugin that runs many
  candidates (for example k=5) applies the limits to each run and caps
  the total.
- **No ambient authority.** Sandboxed code gets no filesystem access, no
  network, no environment secrets, and no inherited credentials. The
  plugin must not pass host paths, tokens, or configuration into the
  sandbox, and must treat everything the sandbox returns (stdout, result
  values, error text) as untrusted text to be parsed defensively, not
  executed or interpolated into a shell.
- **Extraction is part of the attack surface.** Pulling code or tests out
  of model output (AST extraction/selection in the code plugin) must fail
  closed: unparseable or non-conforming output is rejected, not repaired
  into something executable by string surgery.
- **Fail closed and say so.** If sandboxing is unavailable on the host
  (for example no `sandbox-exec` on a non-macOS platform), the plugin
  still applies the AST allowlist and rlimits, and any reduction in
  isolation is documented rather than silently accepted. If the
  remaining isolation is judged insufficient for a deployment, the
  correct behaviour is to refuse to run the capability, not to run it
  unsandboxed.
- **The proxy is not a security boundary by itself.** Until
  authentication for an exposed proxy lands (see
  [ROADMAP.md](ROADMAP.md)), sandbox-touching strategies must not be
  exposed to untrusted networks, and documentation must keep saying so.

## 中文摘要

插件契约：每个插件声明 `NAME`（稳定标识）、`SUMMARY`（一句话诚实
说明，不写准确率宣传）、正在新增的 `COST`（额外调用结构与上限、
实测成本、是否使用沙箱）和 `WHEN`（适用与不适用场景、是否可被
`auto` 路由）。入口为 `run(complete, messages, **options)`，返回
`(content, usage)`；插件只能通过宿主传入的 `complete()` 调模型，
`usage` 必须汇总全部调用（含失败与重试），调用次数精确计数、
token 只汇总上游实际报告的数值，不许估算冒充实测。新增能力先写
假设、按契约实现、用 fake `complete` 做单元测试，再按
BENCHMARK-METHOD 做配对基准；只有达到晋升标准才能默认开启或被
auto 路由，未达标的可以作为显式 opt-in 发布并如实标注结果。
涉及沙箱的插件必须复用现有 AST 白名单沙箱，禁止自建执行路径、
禁止 `eval`/`exec` 模型输出、资源限制与超时不可省、沙箱内无文件/
网络/密钥等环境权限、提取失败必须 fail closed。
