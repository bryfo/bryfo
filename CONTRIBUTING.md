# Contributing to Bryfo

Thank you for contributing to Bryfo! Please review our [Code of Conduct](CODE_OF_CONDUCT.md) and the project engineering guidelines in [AGENTS.md](AGENTS.md) before opening a pull request.

---

## 1. Prerequisites

| Dependency | Version / Requirement |
| :--- | :--- |
| **Go** | Go 1.26+ |
| **Node.js & pnpm** | Node 22+ with `pnpm` (`10.32.1` used in container builds) |
| **Docker & Compose** | Required for local PostgreSQL 17 (`pgvector/pgvector:pg17`) and Valkey 8 (`deploy/docker-compose.dev.yml`) |

---

## 2. Local Development Workflow

The root [Makefile](Makefile) provides unified commands across backend, frontend, migrations, and testing:

```bash
# 1. Start local PostgreSQL (pgvector) + Valkey on 127.0.0.1:5432 / 127.0.0.1:6379
make dev-infra

# 2. Check or preview database migrations
make migrate-status
make migrate-dry-run

# 3. Start Go API + Worker server (separate terminal)
make dev-backend

# 4. Start Vite frontend dev server on :5173 (separate terminal)
make dev-frontend
```

### Verification Commands Before Submitting a PR

```bash
make lint        # Runs go vet ./... and frontend tsc -b
make test        # Runs Go tests and Vitest unit tests
make test-race   # Runs Go tests with -race detector enabled
make build       # Builds web production bundle and Go binary (bin/bryfo)
```

For end-to-end Playwright verification (when browser binaries are installed):

```bash
make e2e
```

> Tip: When installing frontend packages without downloading ~500 MB Playwright browser binaries on CI or headless machines, run `PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1 pnpm install --frozen-lockfile` inside `web/` (or `make e2e-install`). If you modify Go or JS dependencies, commit the updated `backend/go.sum` or `web/pnpm-lock.yaml`.

---

## 3. Repository Boundaries

- `backend/cmd/bryfo/` — Binary entrypoint (`migrate`, `rotate-keys`, `APP_MODE=all|api|worker`).
- `backend/internal/` — Domain packages (`api`, `auth`, `ai`, `billing`, `config`, `crypto`, `db`, `extras`, `i18n`, `mail`, `mailserver`, `mcp`, `netguard`, `ops`, `privacy`, `queue`, `settings`, `sse`, `storage`, `tools`).
- `web/src/` — React 19 + TypeScript + Vite + HeroUI v3 PWA frontend, theme skins, i18n dictionaries (`en` default + `zh-CN`), and API clients.
- `deploy/` — Production & dev Compose definitions, `pgvector` Dockerfile, `.env.example`, and Prometheus/Grafana configs.
- `scripts/` — Operational scripts (`backup.sh`, `restore.sh`, `sync-pi-models.mjs`).
- `docs/` — Reference documentation (`ARCHITECTURE.md`, `API.md`, `DEPLOYMENT.md`, `SECURITY.md`, `PRIVACY.md`, `MAILSERVER_API_CONTRACT.md`, `operations.md`, `commercial-architecture.md`).

---

## 4. Non-Negotiable Engineering Checklists

Make sure every change respects these project invariants (enforced in [AGENTS.md](AGENTS.md)):

1. **Dependency & License Policy**: Only introduce actively maintained dependencies compatible with the MIT license (`MIT`, `Apache-2.0`, `BSD`, `ISC`). Never introduce archived `minio-go` or proprietary commercial UI Pro packages.
2. **Layer & Bundle Boundaries**:
   - Keep `backend/internal/api/` handlers thin, placing core transactional logic inside domain packages and returning structured JSON errors (`{"code","error","details"}`).
   - Non-admin frontend modules must **never** import `admin/` modules so admin dashboards and chart bundles never leak into standard user initial chunks.
3. **Zero Real Secrets or Personal Metadata**: Never commit real tokens, `.env` files, personal home paths, personal domains/emails, or non-RFC-5737 IP addresses in code, tests, screenshots, or documentation. Use `.example` / `example.com` domains and RFC 5737 placeholders.
4. **Envelope Encryption & Key Rotation**: Any new persisted secret/token must use `crypto.KeyRing` (AES-256-GCM) and be registered in `bryfo rotate-keys` (`backend/internal/crypto/rotate.go`) with tests.
5. **SSRF & Network Safety (`netguard`)**: Any user-supplied host, URL, OAuth/OIDC/AI endpoint, IMAP/SMTP server, or redirect handler must dial exclusively through `netguard` safe dialers. User BYOK endpoints must always enforce public-only dialing (`ForcePublicOnly: true`).
6. **Privilege & Step-Up Hygiene**: Destructive user actions and administrative config/billing mutations must require `X-Bryfo-Step-Up` and produce audit logs without leaking plaintext secrets back in `GET` responses.
7. **HeroUI v3 & UI Guidelines**:
   - Use HeroUI v3 `*.Content` compound sub-components rather than legacy wrapper assumptions.
   - Modal/Dialog/Overlay surfaces must preserve readable surface contrast (`variant="opaque"`).
   - Keep sidebar/drawer animations GPU-composited (`transform`) and avoid main-thread-blocking `layoutId` transitions on high-frequency navigation switches.
   - Render Markdown output safely via the shared `MarkdownContent` component rather than raw unsafe HTML injection.
8. **i18n & Theme Skin Parity**: Every new UI string must have matching entries across all supported locales (`en` and `zh-CN`), and visual changes must remain legible across all 5 built-in skins (`default`, `glass`, `mouve`, `brutalism`, `contrast`) in both `light` and `dark` modes.
9. **Database Migrations**: Keep schema changes strictly additive in numbered `backend/internal/db/migrations/00xx_*.sql` files; test with `bryfo migrate --dry-run` and `--status`.

---

## 5. Pull Request Process

1. Fork the repository and create a topic branch from `main`.
2. Use focused [Conventional Commits](https://www.conventionalcommits.org/) (e.g., `feat(mail): ...`, `fix(web): ...`, `security(auth): ...`, `docs: ...`, `test: ...`, `chore: ...`) and avoid unrelated formatting churn.
3. Update `deploy/.env.example` and `docs/` whenever changing configuration env vars, CLI flags, migrations, or `/api/v1` / `/mcp` endpoints.
4. Run `make lint`, `make test`, and `make test-race` locally before requesting review (aligned with `.github/workflows/ci.yml`).
5. Fill out the [Pull Request Template](.github/PULL_REQUEST_TEMPLATE.md) clearly, listing executed verification commands and any migration/deployment notes.
6. For security vulnerabilities, **do not** open a public issue or PR — follow [docs/SECURITY.md](docs/SECURITY.md) and [SECURITY.md](SECURITY.md) instead.
