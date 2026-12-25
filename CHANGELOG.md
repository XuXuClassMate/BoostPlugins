# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/), and the project adheres to
[Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added
- Go proxy shell in `go/` (stdlib only, single binary): auto/cot/sc/verify/think/check native,
  math/code explicitly 501 until the Python bridge lands. See `docs/LANGUAGE-STRATEGY.md`.
- `docs/LANGUAGE-STRATEGY.md`, `docs/ROADMAP.md`, `docs/PLUGINS.md`, `docs/BENCHMARK-METHOD.md`.
- Capability metadata (`COST`/`WHEN`) and `capabilities.metadata()` registry.
- `boostplugins.stats`: paired-benchmark helpers (McNemar exact, Wilson interval, cost per gain).
- Proxy hardening (Python and Go): optional `BOOST_API_KEY` client auth, `LMS_API_KEY` upstream
  key with client `Authorization` forwarding, `BOOST_MAX_BODY_MB`, `BOOST_RATE_LIMIT_RPM`,
  `BOOST_TIMEOUT_SECS`; logs carry method+path only.
- Docker image runs as a non-root user with a `/health` healthcheck.

### Changed
- Project display name is now **BoostPlugins**. The GitHub repositories are renamed to `XuXuClassMate/BoostPlugins` and `InnoNestX/BoostPlugins` (old lowercase URLs keep working), and the Hugging Face Space is now `XuXuClassMate/BoostPlugins`. The Python package, `import` name, command and Docker image stay lowercase `boostplugins`.
- The Docker image now installs v0.1.2.

### Fixed
- Install instructions: the package is not on PyPI, so `pip install boostplugins` did not work. Install the wheel from a GitHub Release, or from source with `pip install git+https://github.com/XuXuClassMate/BoostPlugins`.

## [0.1.2] — 2026-12-17

### Fixed
- `math`: the final-answer step now asks the model to end with the single final answer as `\boxed{...}` (exact value, e.g. `\frac{a}{b}`). Before, the program often computed the right answer but the reply did not state it in a readable form (93 of 124 MATH500 misses). MATH500 (200, same machine and model, paired): `@math` **38.0% → 83.5%**, 97 vs 6 discordant, McNemar p ≈ 3×10⁻²². Prompt-only change; no API change.

### Added
- `BENCHMARKS.md` — methodology, run-to-run noise (~1–3 pp from eval timeouts), per-failure attribution for `code` and `math`, and the levers that did not help (k=8, sc5, `@math_sc`, extended `check`).
- Tests for the `math` final-answer prompt and the `plugin_math` flow (fake model, no network).

## [0.1.1] — 2026-12-09

### Added
- `BOOST_HOST` environment variable to choose the proxy bind address (default `127.0.0.1`; set `0.0.0.0` to expose it, e.g. inside a container).

## [0.1.0] — 2026-12-09

First standalone release, extracted from NestGate's Boost proxy.

### Added
- Three capability plugins, each on its own import path under `boostplugins.capabilities`:
  - `math` — program-aided reasoning (model writes Python, sandbox runs it, model answers from the output).
  - `code` — generate candidates, run against the request's tests and model-written tests, keep the best-supported one, repair failures.
  - `check` — find verifiable constraints, check the draft in code, send violations back to fix.
- `route(prompt)` to pick a capability per request.
- An OpenAI-compatible proxy (`python -m boostplugins.proxy` / the `boostplugins` command) with universal strategies: `auto`, `cot`, `sc<N>`, `verify`, `think`.
- A code/math sandbox: static AST allowlist on all platforms; `python -I` with resource limits; macOS `sandbox-exec` OS-level fence. See `SECURITY.md`.
- Zero required dependencies; pure standard library; Python 3.10+.
