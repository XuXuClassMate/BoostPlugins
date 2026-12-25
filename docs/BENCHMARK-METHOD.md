# Benchmark Method

This is a methodology addendum to [../BENCHMARKS.md](../BENCHMARKS.md).
That file holds the published numbers; this file holds the rules those
numbers were — and future numbers must be — produced under. It does not
introduce any new results. Where it refers to existing results, it refers
to them as already published there, including their stated limitation:
paired comparisons, on one small model. One model means the results say
something about that model with these strategies; they do not, by
themselves, generalise to other models, and reports must not write as if
they do.

The point of writing the method down is that inference-time strategies
are easy to fool yourself with. They spend extra compute, they are often
evaluated on a few hundred items, and small deltas on a few hundred items
are frequently noise. The rules below exist so that a claimed improvement
has to survive contact with its own variance before anyone — including
us — believes it.

## Paired design

Every strategy comparison is **paired**: the baseline and the strategy
under test run on the *same items*, with the same model, the same
decoding settings except for what the strategy itself changes, and the
same grading.

- The unit of analysis is the item, and each item produces a pair of
  outcomes: baseline correct/incorrect × strategy correct/incorrect.
- Pairing removes item-difficulty variance from the comparison. An
  unpaired comparison (different item sets, or the same set run under
  different conditions) confounds "the strategy helped" with "these items
  were easier" and is not acceptable evidence for promotion.
- Anything that differs between the two arms besides the strategy —
  model version, quantisation, temperature, max tokens, system prompt,
  grader version, timeout — must be reported. If it cannot be held
  constant, the comparison is downgraded to exploratory and labelled as
  such.
- Item sets are fixed before the run. Dropping items after seeing results
  (because they timed out, errored, or "look broken") is only allowed
  under a rule stated in advance and applied identically to both arms,
  with the dropped count reported. Timeouts and errors are outcomes, not
  inconveniences to be deleted; see noise control below.

## Discordant pairs and McNemar's exact test

For each paired comparison, report the full 2×2 table:

| | Strategy correct | Strategy wrong |
| --- | --- | --- |
| **Baseline correct** | a (both right) | c (strategy broke it) |
| **Baseline wrong** | b (strategy fixed it) | d (both wrong) |

- The **discordant pairs** are `b` and `c`: items where the two arms
  disagree. They are the only items that carry information about the
  difference, and they must always be reported as raw counts, not just
  folded into a net delta. A strategy that fixes 20 and breaks 18
  (net +2) is churning, not improving; a strategy that fixes 2 and
  breaks 0 (also net +2) is a different and much more believable signal.
  Net percentage alone cannot distinguish these, which is why net
  percentage alone is never the headline.
- Significance is assessed with **McNemar's exact test** on the
  discordant pairs: under the null hypothesis of no difference, `b` is
  binomial with n = b + c and p = 0.5. The exact (binomial) form is used
  rather than the chi-squared approximation because discordant counts in
  these benchmarks are often small, where the approximation is unreliable.
- Report the exact two-sided p-value as a number, not just
  "significant / not significant". A p-value is not an effect size and
  not a probability that the strategy works; reports must not phrase it
  as either.
- When `b + c` is small, say plainly that the comparison is underpowered
  to detect small effects. "No significant difference" on 12 discordant
  pairs means "this run cannot tell", not "the strategy does nothing".

## Wilson confidence intervals for rates

Each arm's accuracy is a binomial proportion and is reported with a
**Wilson score interval** (95% unless stated otherwise), not a bare
percentage and not a normal-approximation interval (which behaves badly
near 0% and 100% and at small n).

For x correct out of n, with p̂ = x/n and z = 1.96 for 95%:

```
centre = (p̂ + z²/(2n)) / (1 + z²/n)
half   = z · sqrt( p̂(1−p̂)/n + z²/(4n²) ) / (1 + z²/n)
interval = (centre − half, centre + half)
```

- Report rates as `x/n = p̂% [low%, high%]`. The counts are mandatory;
  a percentage without its denominator is not a result.
- Overlapping intervals between arms do **not** by themselves settle the
  paired question — that is what McNemar on the discordant pairs is for.
  The intervals describe each arm's rate; the paired test describes the
  difference. Report both, use each for what it is.
- The same applies to any derived rate (for example violation rate in
  `check`, pass rate in `code`): counts plus Wilson interval.

## Cost accounting

A strategy that spends more compute must report what it spent, per item,
next to the accuracy result. Cost is part of the result, not a footnote.

For each arm, report:

- **Model calls per item**: mean and, where the count is data-dependent
  (repair rounds, resampling), the distribution or at least min/median/
  max and the hard cap. Baseline is typically 1; a strategy's number is
  meaningless without its cap.
- **Tokens per item**: prompt and completion tokens, summed over all
  calls the strategy made for that item, then averaged. Only measured
  tokens count; if the server does not report usage, say "tokens not
  reported by server" rather than estimating. (The plugin contract in
  [PLUGINS.md](PLUGINS.md) requires exact call counts and forbids
  invented token numbers, precisely so this accounting is possible.)
- **Latency per item**: wall-clock per item, mean and a tail figure
  (for example p95), measured the same way for both arms. Note whether
  calls were serial or parallel, and the parallelism setting
  (`BOOST_PARALLEL` for the proxy), since parallelism trades latency for
  server load and the reader deserves to know which was spent.
- **Local compute**, where relevant: sandbox executions per item for
  `math`/`code`.

Derived figures are welcome if labelled as derived: for example extra
calls per additional correct answer, `(calls_strategy − calls_baseline)
× n / (b − c)` when `b > c`. When `b ≤ c` that figure is undefined or
negative and must not be dressed up; the honest statement is that the
extra compute bought no net correct answers in that run.

## Noise control

Small-model inference is noisy: sampling variance, server load, timeouts,
and grader quirks can all move a few items, and a few items is often the
size of the claimed effect. Controls:

- **Single grading worker.** Grading runs through one worker, serially,
  so grader behaviour (and any resource contention in grading, such as
  executing candidate code for `code`) is identical for both arms and
  does not vary with parallelism. Parallelism may be used to *generate*
  answers where the strategy defines it; it must not change how answers
  are *graded*.
- **Fixed timeouts, stated in advance.** Per-call, per-item, and
  per-sandbox-execution timeouts are set before the run, identical for
  both arms, and reported. A timeout counts as a wrong answer for that
  arm (and is tallied separately so readers can see how much of a delta
  is timeouts). Quietly retrying timed-out items in one arm only is
  prohibited.
- **Fixed decoding settings.** Temperature, seed policy, and token limits
  are recorded. Where a strategy inherently samples (self-consistency,
  candidate generation), the sampling settings are part of the strategy
  definition and are reported as such. If seeds cannot be fixed on the
  serving stack, that is stated, and run-to-run variance is treated as
  part of the noise the paired test must overcome.
- **No best-of-runs reporting.** If a comparison is run more than once,
  all runs are reported, or a pre-stated aggregation rule is used.
  Selecting the run with the largest delta and publishing only it is
  prohibited, including the informal version ("the first run looked
  off, so we re-ran it") unless the reason and both results are
  disclosed.
- **Environment recorded.** Model identifier and version/quantisation,
  serving stack, dataset name/version and item count, strategy options
  (for example k for `code`, repair-round cap for `check`, N for
  `sc<N>`), and code version of BoostPlugins. A result that cannot be
  tied to an environment cannot be reproduced or refuted, and is
  anecdote rather than benchmark.

## Promotion bar

A capability or strategy change becomes **default-on** (including being
selected by `auto` routing) only when all of the following hold:

1. **Paired evidence** against the current default on a fixed item set,
   run under the rules above, with the full 2×2 table published.
2. **The discordant pairs favour it** (`b > c`) and McNemar's exact test
   supports a difference at a stated threshold (p < 0.05 two-sided is
   the default bar; a different threshold must be justified in the
   report, not chosen after seeing the p-value).
3. **Cost is reported and judged acceptable** for the gain: extra calls,
   tokens, and latency per item are on the table, and the trade is
   stated in words ("+X net correct for Y× the calls"), not left for
   readers to reconstruct.
4. **No undisclosed churn.** If `c` (items broken) is large relative to
   `b`, that is discussed explicitly even when the net and the p-value
   look fine, because breaking previously-correct answers is a
   regression risk for users whose traffic resembles the broken items.
5. **Scope is stated.** The model(s) and dataset(s) the evidence covers
   are named, and the claim extends no further. Evidence on one small
   model supports default-on for that class of setup; it does not
   support "improves math" as a universal claim.

Failing the bar does not mean the work is deleted. The options, in order
of preference: keep it **opt-in** with its measured result labelled
(including "no significant difference in our paired run"); gather more
evidence (more items, more models) if the signal is promising but
underpowered; or remove it if it costs compute and demonstrably does not
help. What is not an option is enabling it by default on the strength of
unpaired impressions.

The same bar applies in reverse to *removing* or *replacing* a default:
the replacement needs paired evidence against the incumbent, not just
against plain completion.

## Reporting template

Every future benchmark report includes a table in this shape (one row per
strategy arm, plus the paired comparison), followed by the environment
notes. Fill every cell; write "not reported by server" or "unmeasured"
where that is the truth, rather than leaving blanks that readers fill
with optimistic assumptions.

| Field | Baseline | Strategy |
| --- | --- | --- |
| Model (id, version/quantisation) | | |
| Dataset (name, version, n items) | | |
| Strategy + options (e.g. k, rounds cap, N) | plain | |
| Correct x/n | | |
| Accuracy % [Wilson 95% CI] | | |
| Timeouts / errors (counted as wrong) | | |
| Model calls per item (mean; cap) | | |
| Tokens per item, prompt + completion (mean) | | |
| Latency per item (mean; p95; serial/parallel) | | |
| Sandbox executions per item (if any) | n/a | |

| Paired comparison | Value |
| --- | --- |
| Both correct (a) | |
| Strategy fixed it (b) | |
| Strategy broke it (c) | |
| Both wrong (d) | |
| Net delta (b − c), and in percentage points | |
| McNemar exact two-sided p | |
| Extra calls per net additional correct answer (if b > c) | |
| Verdict (promote / opt-in / inconclusive / reject) + one-sentence reason | |

Environment notes to append: serving stack, decoding settings and seed
policy, timeouts, grading setup (single worker), BoostPlugins version,
and any deviation from this method, stated plainly.

## 中文摘要

本文是 BENCHMARKS.md 的方法学补充，不引入新数字；已发布结果为单
小模型上的配对比较，结论不可外推到其他模型。规则：所有策略比较
必须配对（同一批题目、同一模型、同一评分）；报告完整的 2×2 表，
尤其是不一致对（discordant pairs）b（策略修对）与 c（策略改错）
的原始计数，不能只报净增幅；显著性用 McNemar 精确检验（小样本时
不用卡方近似），p 值报数字本身；各臂准确率报 x/n 及 Wilson 95%
置信区间。成本与准确率同等重要：每题的模型调用次数（含上限）、
token、延迟（注明串行/并行）、沙箱执行次数必须随结果一起报告，
token 只报实测值。噪声控制：单一评分 worker、超时预先固定且超时
计为错误、解码设置固定并记录、禁止挑最好的一次运行报告、环境
（模型/数据集/策略参数/代码版本）必须可复现。晋升标准：配对证据
+ b>c 且 McNemar p 达标 + 成本可接受且明说 + 改错数 c 不被掩盖 +
结论范围不超出证据覆盖的模型与数据集；未达标的能力只能 opt-in
并如实标注结果。
