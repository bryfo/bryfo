## Summary

<!-- Briefly describe the problem solved, design approach, or linked issue (e.g., Closes #123) -->

## Type of Change

- [ ] Bug fix (`fix`)
- [ ] New feature (`feat`)
- [ ] Security hardening (`security`)
- [ ] Performance / UX improvement (`perf` / `refactor`)
- [ ] Documentation / operations (`docs` / `chore`)

## Impact & Verification

<!-- Describe how this change was verified; attach sanitized before/after screenshots for UI or mobile changes -->

- [ ] Backend passes `go vet ./...` and `go test -race -count=1 ./...`
- [ ] Frontend passes `pnpm exec tsc -b`, `pnpm test`, and `pnpm build`

## Engineering Guardrails Checklist (per `AGENTS.md`)

- [ ] **Zero Personal Data**: Diff, tests, and screenshots contain no local home paths, real IPs, real emails, passwords, or secrets
- [ ] **Dependency Policy**: No proprietary packages, archived libraries (such as `minio-go`), or unlocked dependencies introduced
- [ ] **Security & Cryptography**: Any new encrypted column is registered in `bryfo rotate-keys`; outbound URL requests pass through `netguard` `DialContext` SSRF checks (`ForcePublicOnly` for BYOK); mutating endpoints enforce CSRF, `user_id` isolation, and `X-Bryfo-Step-Up` where required
- [ ] **Billing & Ledger** (if touching billing/payments): Monetary amounts and credits use `int64` + `shopspring/decimal` with `idempotency_key` and `FOR UPDATE` row locks; webhooks verify signatures and exact amounts fail-closed
- [ ] **Frontend, i18n & Mobile** (if touching UI): Overlays use `variant="opaque"`, HeroUI v3 `*.Content` compound wrappers are preserved, high-frequency navigation avoids `layoutId`, `en` and `zh-CN` locale keys match 1:1 with clean 390px mobile labels, AI output uses `MarkdownContent`, and all React Hooks precede early `return`s
- [ ] **Documentation Sync**: Updated `deploy/.env.example`, `subscribeEvents`, and `docs/` for any new env vars, migrations, or SSE/API contracts
