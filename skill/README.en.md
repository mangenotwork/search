# searchd Skill (an integration pack for AI)

> 🌐 [中文](README.md) | **English**

This directory is **for AI coding assistants**: drop it into your project (or install it into your AI tool's
skills directory) and the AI can build search features on top of an already deployed searchd, without you
having to explain the API details over and over again.

Example scenario: the blog site already runs searchd; add this skill to the blog project and tell the AI
"add site search to the blog" — it will read the matching docs along the paths given in `SKILL.md`, write code
accordingly, and run the smoke script to verify.

## Directory layout

```
skill/searchd/
├── SKILL.md                        # entry: preflight checks, mental model, decision tree, hard constraints, verification checklist, anti-patterns
├── references/
│   ├── api.md                      # all endpoints / params / responses / error codes
│   ├── query-and-ranking.md        # query syntax, sorting, pagination, highlight, positions, BM25 tuning
│   ├── schema-and-analysis.md       # field design, analyzer choice, multi-value, dynamic fields, migration
│   ├── suggest.md                  # autocomplete: modes, pinyin, field filter, refresh
│   ├── ops-and-config.md           # deployment, config options, capacity reference, auth and rate limiting, backup, monitoring, limits
│   └── troubleshooting.md          # symptom → cause → action troubleshooting table
├── recipes/
│   ├── install-and-deploy.md        # **install and deploy**: go/binary/docker/compose four modes + auto config + self-check
│   ├── blog-search.md               # end-to-end blog/content-site integration (create index → backfill → search → highlight → autocomplete)
│   ├── frontend-integration.md      # frontend: debounce, request cancellation, dropdown, XSS-safe highlight rendering, pagination
│   └── backend-sync.md              # backend sync: publish/update/delete hooks, bulk backfill, retry, reconciliation
└── scripts/
    ├── install.ps1                  # one-shot install (Windows): build / fetch binary / start container + generate config + self-check
    ├── install.sh                   # one-shot install (Linux/macOS): same as above
    └── smoke.ps1                    # smoke verification (19 checks; write operations only touch a temporary index)
```

Mostly Markdown, plus two install scripts and one smoke script: no binaries, no network dependencies.

## Installation

### Option A: install into your AI tool's skills directory (recommended)

Copy the whole `skill/searchd/` into your skills root, for example DeepSeek Harness:

```powershell
Copy-Item -Recurse -Force .\skill\searchd "$env:USERPROFILE\.dsh\skills\searchd"
```

Once installed, the AI loads `SKILL.md` automatically when it needs to (the `name`/`description` in the
frontmatter are what triggers it).

### Option B: put it in your project repository

```
your-blog-project/
├── .ai/skills/searchd/      # or docs/skills/searchd/
└── ...
```

Then state it in the prompt you give the AI: "For search-related tasks, read `.ai/skills/searchd/SKILL.md` first".

### Option C: paste the context directly

Paste `SKILL.md` + `references/api.md` into the conversation; suitable for one-off tasks.

## Real-world case studies

Two cases that were actually run end to end (prompts, deployment shape, verification data, screenshots):
[../docs/CASES-ai-integration.md](../docs/CASES-ai-integration.en.md)

## Usage flow (what the AI will follow)

0. **Not deployed yet? Deploy first**: read `recipes/install-and-deploy.md` and use `scripts/install.ps1` /
   `install.sh` for a one-shot install (config generated automatically + `/healthz` self-check). If it is already
   deployed, skip to the next step.
1. Read section 0 of `SKILL.md`, confirm the service is reachable, the version is right, and the target index exists.
2. Following the decision tree in section 2, read the `references/*` you need.
3. Implement along the steps in `recipes/blog-search.md` (create index → client → lifecycle hooks → expose `/api/search` → frontend).
4. Run the smoke script to verify:

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "<SKILL_DIR>\scripts\smoke.ps1" -Base http://127.0.0.1:18888
# when the service has auth enabled:
#   -Token your-token
```

Expect `结果: 通过 19 / 失败 0` (19 passed / 0 failed). The script only writes to the temporary index `skill-smoke`
and deletes it automatically when it finishes.

## Coverage

| Topic | Where |
|---|---|
| Endpoints, params, responses, error codes | `references/api.md` |
| Query syntax (`+`/`-`/`field:`/`"phrase"`), 5 sort modes, pagination cap, highlight, positions | `references/query-and-ranking.md` |
| Field attributes, `zh`/`en`/`keyword` choice, multi-value, dynamic fields, the cost of schema changes | `references/schema-and-analysis.md` |
| Autocomplete (term / full pinyin / initials, field filter, refresh, fallback) | `references/suggest.md` |
| Tag aggregation (whole-index Top-N, facet, grouped statistics, metric, cache) | `references/api.md` §3.5 |
| Deployment, config options, capacity, auth and rate limiting, snapshot, monitoring, known limits | `references/ops-and-config.md` |
| Error mapping and troubleshooting steps (including aggregation 400s and slow scans) | `references/troubleshooting.md` |
| Full blog integration flow (code and field mapping included, plus category pages/tag cloud) | `recipes/blog-search.md` |
| Frontend search box / dropdown / results page / XSS-safe rendering | `recipes/frontend-integration.md` |
| Backend sync, bulk backfill, retry, reconciliation, migration | `recipes/backend-sync.md` |

## Maintenance conventions

- **When the API changes, update `references/api.md` and the related `recipes` in the same change**: otherwise the AI will write outdated code.
- New endpoint: also update the decision tree in section 2 of `SKILL.md` so the AI can discover it.
- Changing a default (e.g. `multi_value`, the `size` cap): you must update the "hard constraints" in section 4 of `SKILL.md`; that is the part people trip over most easily.
- Update the smoke script as endpoints change; it is the self-check for "do the docs and the implementation agree".

## Known boundaries (what the skill will not do for you)

- It does not generate a business data model: the mapping between `key` and `fields` is up to your table structure.
- It does not implement styling for your frontend component library: `recipes/frontend-integration.md` gives logic and security points, not ready-made UI.
- It does not cover multi-machine deployment/sharding: v1 is single-node.
- It does not do SQL-style arbitrary aggregation: only keyword-field Top-N tags / facets / grouped statistics (v1.0.6).
