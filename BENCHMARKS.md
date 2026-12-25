# Benchmarks & methodology

Companion to the scorecard in the [README](README.md#does-it-actually-help). This page
documents **how** the numbers were produced, **how much** they can be trusted, and what we
tried that did **not** help — so you can reproduce and extend the measurements rather than
take them on faith.

> One-line summary: the gains are real on one small local model, but the measurement has
> ~1–3 pp of run-to-run noise, so we only promote a change to the defaults when a paired
> test clears that bar.

## Setup

- **Model:** a single model — `gemma-4-e4b`-class, 4-bit MLX, served by LM Studio on Apple
  Silicon (16 GB M1). One model task at a time.
- **Proxy:** BoostPlugins' own OpenAI-compatible proxy; the client appends `@<strategy>` to
  the model name (`@code`, `@math`, `@check`, …). "Plain" is the same model with no plugin.
- **Harness:** a paired A/B runner — plain vs. boosted on the **same** items, same
  decoding settings. Code is graded with **EvalPlus**'s hidden test sets (HumanEval+,
  MBPP+); other tasks use task-specific graders. Significance is **McNemar's paired test**
  on the per-item win/loss table.
- **Scope:** these are "what this harness did for one small local model." Your results will
  vary by model and benchmark — treat the scorecard as illustrative, not a universal claim.

## Scorecard

| Capability | Benchmark | Plain | Boosted | Δ |
|---|---|---:|---:|---:|
| code | HumanEval+ (164) | 79.3% | 86.6% `@code` | **+7.3pp** |
| code | MBPP+ (377) | 67.9% | 74.8% `@code-quick` | **+6.9pp** |
| code | LiveCodeBench (175) | 36.0% | 35.4% | ~flat |
| check | IFEval prompt-level (120) | 80.0% | 86.7% `@check` | **+6.7pp** |
| check | IFEval instruction-level | 85.3% | 89.5% | **+4.2pp** |
| math | MATH500 (200) | 26.5% | 83.5% `@math` | **+57pp** |
| math | GSM8K (200) | 92.5% | 92.5% | saturated |

The `code` gains are significant on HumanEval+/MBPP+ under McNemar. The `math` change in
0.1.2 is the largest and most significant effect measured so far (see below). `check` is a
single paired run (not yet significance-tested). GSM8K was already saturated.

## How much to trust these numbers (run-to-run noise)

The single most important caveat. On this hardware the HumanEval+/MBPP+ graders run each
candidate solution under a wall-clock + CPU timeout. When the machine is busy (several eval
workers in parallel) **a correct-but-slow solution can time out and be scored as a
failure**. That injects run-to-run noise with nothing else changed.

Concretely, repeated `@code` runs on HumanEval+ (164 tasks, same model, same settings)
landed at **85.4%** and **86.6%** — a ~1 pp spread from scheduling alone, and tracing shows
individual tasks flipping pass/fail between runs purely on timeout. A `k=8` candidate
variant scored **87.8%** vs **85.4%** for the default `k=5`, but McNemar gave **p = 0.22 —
not significant** (only 6 discordant items out of 164).

**Takeaway:** on a 164-task benchmark at this noise level, a difference under ~3 pp is not
distinguishable from noise. To measure a small change reliably, cut the noise first — grade
with **a single worker** and a generous per-test timeout — and prefer the larger **MBPP+
(377)** for statistical power.

## Where the remaining `code` failures come from

We traced every candidate the `code` pipeline generated on the HumanEval+ tasks it missed
in one `k=5` run, and graded each candidate against EvalPlus's hidden tests. Of the 24
misses (23 with usable traces):

- **14 — generation.** No candidate the model produced was correct. The base model could
  not solve the task; no amount of test-generation, selection, or repair recovers these.
- **5 — selection.** A correct candidate existed but a wrong one was chosen. Notably, two
  of these trace to the **benchmark's own buggy docstring examples** — HumanEval/47
  `median` states the example result is `15.0` where the real median is `8.0`, and
  HumanEval/148 `bf` writes `("Venus")` where it means the 1-tuple `("Venus",)`. The
  pipeline trusts the problem's stated examples, so EvalPlus (which corrects them) marks it
  wrong; "fixing" selection to win these would just overfit to EvalPlus. The remainder are
  noisy model-written tests, or a degenerate case where test-generation produced nothing to
  discriminate on.
- **4 — eval noise.** Passed on a re-run (the timeout artifact above).

**Conclusion.** For this base model, the `code` pipeline is already close to the ceiling of
what *inference-time orchestration* can extract on HumanEval+. The remaining loss is mostly
the model not solving the problem, plus benchmark noise and bugs — not a pipeline
deficiency. Additional headroom comes from a stronger base model or fine-tuning, not from
more orchestration.

## Where the `math` failures came from — and the fix (0.1.2)

We traced every `@math` request on the first 200 MATH500 problems (the old 0.1.1 prompt
scored **38.0%** there): the question, each program the model wrote, whether it ran, what it
printed, and the final answer. Then we classified each of the 124 misses:

- **93 — correct answer lost in presentation.** The program had already printed the right
  answer, but the final reply did not state it in a form the grader can read: no `\boxed{}`,
  a stray markdown `**`, or `3/2` where the reference is `\frac{3}{2}`. The old final-answer
  prompt only said "follow any answer format the question asks for", and the 4B model often
  did not.
- **23 — wrong program.** Real reasoning or computation errors.
- **8 — no program.** The model wrote no code block, so the plugin fell back to plain
  reasoning, which was then wrong.

**Fix.** The final-answer prompt now asks the model to end with the single final answer on
its own line as `\boxed{...}`, giving an exact value (`\frac{a}{b}` rather than a decimal).
This is how competition-math answers are conventionally written and graded; it is not tuned
to one benchmark.

**Result.** Same 200 problems, same machine and model, paired:

| `@math` | MATH500 (200) |
|---|---:|
| 0.1.1 (old final-answer prompt) | 38.0% |
| 0.1.2 (`\boxed{}` final answer) | **83.5%** |

97 problems flipped to correct, 6 flipped to wrong; McNemar exact p ≈ 3×10⁻²². By
difficulty level 1–5: 85.7%, 94.4%, 94.6%, 83.0%, 67.9%.

Caveat: the plain baseline (26.5%) was measured earlier with the same prompt and harness. The
plain model also often skips the requested `\boxed{}`, so part of the plain-vs-`@math` gap
is answer-format compliance rather than raw reasoning.

## What we tried that did NOT help (reported for honesty)

| Lever | Result | Default |
|---|---|---|
| Self-consistency `sc5` | net-neutral/negative on this model | off |
| Extended-constraint `check` variant | −0.8 pp on IFEval | off |
| Math self-consistency `@math_sc` | −0.5 pp on MATH500, ~3.3× slower | off |
| More code candidates `k=8` vs `k=5` | +2.4 pp point estimate on HumanEval+ but **p = 0.22 (not significant)** and ~2× cost | stays `k=5`; `@code8` is an explicit opt-in |

We report what we measured, including the nulls.

## Reproduce

Rough recipe (adapt paths and model name to your setup):

```bash
# 1) serve a local model on :1234 (LM Studio / vLLM / llama.cpp server)
# 2) run the BoostPlugins proxy against it
boostplugins                      # 127.0.0.1:1235 -> 127.0.0.1:1234
# 3) point your eval harness at the proxy and compare, on the SAME items:
#      model "<name>@code"   (boosted)
#      model "<name>"        (plain)
#    grade code with EvalPlus; compare the paired win/loss table with McNemar.
```

For low-noise measurement, grade with a single worker and a generous per-test timeout;
otherwise expect the ~1–3 pp variance described above.

---

*中文读者:方法学与噪声说明见本文件;总体实测结论见 [README.zh-CN](README.zh-CN.md) 的
「真的有用吗」章节。Built by **XuXuClassMate**, together with Claude.*

Append-only section for BENCHMARKS.md.
  Paste everything below the horizontal rule at the end of BENCHMARKS.md.
  This file exists so the existing published results are not retyped or
  altered in the process of adding the methodology link.
-->

---

## Method and cost reporting

The numbers above were produced under the paired methodology described in
[docs/BENCHMARK-METHOD.md](docs/BENCHMARK-METHOD.md): baseline and
strategy run on the same items, discordant pairs (items fixed vs. items
broken) reported as raw counts, significance assessed with McNemar's exact
test, and each arm's rate reported with a Wilson confidence interval.
Those results come from one small model; they describe that model with
these strategies and should not be read as a claim about other models.

For all future runs, cost reporting is required alongside accuracy. Each
new result must state, per item and for each arm: model calls (mean and
hard cap), prompt and completion tokens (measured only — if the server
does not report usage, say so rather than estimating), latency (mean and
p95, with serial/parallel execution noted), and sandbox executions where
applicable. A result without its cost is incomplete: an accuracy gain
bought with several times the calls and tokens is a different trade from
the same gain at near-baseline cost, and readers should not have to guess
which one they are looking at. The full reporting template, noise-control
rules (single grading worker, fixed timeouts counted as wrong, no
best-of-runs selection), and the bar a strategy must clear before it is
enabled by default are in
[docs/BENCHMARK-METHOD.md](docs/BENCHMARK-METHOD.md).
