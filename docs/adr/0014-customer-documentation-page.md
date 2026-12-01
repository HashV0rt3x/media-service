# ADR 0014 — Customer documentation page generated from the specs

- Status: accepted
- Date: 2026-12-02
- Decisions 1–5 approved by the owner (docs/PROGRESS.md, Phase 15)

## Context
Customers (developers of an LMS or a site) need one page that explains the whole integration:
quick start, authentication, every public endpoint, uploads, playback, audio and subtitles,
webhooks, migration from Kinescope, errors and limits. Hand-written API documentation drifts
from the code, and this page is public, so it must never leak internal hosts, paths, deployment
details or credentials.

## Decision

### Generated, not hand-written (decision 1)
- Both APIs have a contract: `docs/api/openapi.yaml` (native, 22 operations, new) and
  `docs/kinescope-compat/kinescope-compat.yaml` (Phase 14). The native one is verified by
  `TestNativeContract` with the same strict harness as the compatible API (every response of
  every operation validated; a test fails if an operation has no case).
- `go run ./tools/gendocs` (`make docs-html`) builds `docs-site/integration.html` from the two
  specs, `docs-site/examples.yaml` (exactly one runnable curl example per operation, plus
  snippets) and the Markdown guides in `docs-site/guides/{uz,en}/`. The reference section, the
  Kinescope differences table (from contract.md §15) and the status diagram are generated.
- CI fails when the committed page is not the generator's output (`gendocs -check`).

### Tools only, never in a binary (decision 2: ADR 0013 D3 widened)
- kin-openapi and the YAML reader (`go.yaml.in/yaml/v4`, now a direct requirement) are
  allowed in **test and build tools only** (`tools/`, `internal/docsgen`, `_test.go`).
  `TestNotLinkedIntoCommands` fails if any `cmd/` binary depends on them, on `internal/docsgen`,
  `internal/docsmd`, the contract-test harness or anything under `tools/`.
- The binaries contain only `docs-site` (the embedded page and its handler).

### Markdown: a small escape-by-default converter (decision 3)
- `internal/docsmd` supports a documented subset (headings with ids, paragraphs, emphasis,
  code, lists, notes, tables, fenced code with a hook). Every text and attribute is
  HTML-escaped unless produced by a known construct; raw HTML is text; links are http, https,
  mailto or `#anchor` only. Tests feed it `<script>`, `javascript:` links, raw HTML and
  attribute injection.

### One self-contained file with a hash CSP (decisions 4, 5)
- One HTML file, one `<style>` and one `<script>`, no external resource, works offline.
  Uzbek by default with an English switch, light/dark, sidebar search, copy buttons, endpoint
  anchors (`op-<api>-<operationId>`, English twin `en-op-…`), responsive and accessible.
- "Try it" variables (BASE_URL, API_KEY, VIDEO_ID) are filled into the examples in the browser
  only: sessionStorage of the tab, never localStorage, never sent (the page makes no request);
  a DEV-ONLY note says to use a test key.
- Served at `/docs` on the main API host and on the Kinescope-compatible API host (outside
  authentication) with `default-src 'none'; style-src 'sha256-…'; script-src 'sha256-…';
  img-src data:; connect-src 'none'; base-uri 'none'; form-action 'none';
  frame-ancestors 'none'`. The hashes are computed from the embedded file at start-up, so they
  cannot drift from the page; no `unsafe-inline`.

### Safety gate
- The generator refuses to write a page that contains localhost or private addresses, internal
  ports, local paths, deployment/backup/secret names, real-looking API keys, webhook secrets or
  UUIDs (only the documented sample UUID is allowed), customer names, external resources, inline
  `style=` or `on*=` attributes, or more than one `<style>`/`<script>`. The examples use
  placeholders only (`https://media.example.com`, `YOUR_API_KEY`, …).
- CI's gitleaks job also scans `docs-site/` as files.

### Every example is executed
- The generator writes each runnable example's order, expected status and captured values
  (ids, upload URLs) as data attributes. `tools/docsrun` runs them in order against a stack,
  substituting test values (only shell-safe characters are accepted, because captured values
  come from server responses), and checks every documented status.
- CI job `docs-e2e` starts the docker-compose dev stack with the compatible hosts on
  127.0.0.2–4, creates a test tenant, API key and compatible token with `mediactl`
  (`make docs-e2e`) and runs all examples. Images are pushed only when it passes.
- `e2e/docs_shots.py` checks the page in a browser (served with its CSP and offline) and takes
  the screenshots in `docs/admin-screenshots/docs-html/`.

## Consequences
- A new or changed endpoint needs: the spec, a contract-test case, an example in
  `examples.yaml` (the generator fails without one) and `make docs-html`; CI catches each
  missing step.
- Endpoint summaries are bilingual (Uzbek in `examples.yaml`); parameter, field and response
  descriptions come from the English specs and are shown in English in both languages.
- The page is ~0.55 MB of HTML (no external assets); it is cached for 5 minutes.
- The docs-e2e job adds a dev-stack start (~10 min) to CI; it creates test data, so it must
  never be pointed at a production stack (`make docs-e2e` says so).
