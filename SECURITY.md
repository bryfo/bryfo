# Security Policy

Bryfo processes mailbox credentials, private email content, bidirectional AI PII redaction sessions, and multi-tenant billing records. We take security research and coordinated vulnerability disclosure seriously.

## Supported Versions

| Version | Security Updates |
| --- | :---: |
| `main` branch and latest stable release | Supported |
| Older historical releases | Unsupported — please upgrade to the latest release |

## Reporting a Vulnerability Privately

**Do NOT disclose unpatched security vulnerabilities in public GitHub Issues, Pull Requests, or Discussions.**

Please submit reports through **GitHub Private Vulnerability Reporting**:

1. Open the **Security** tab of this repository.
2. Click **Advisories** -> **Report a vulnerability**.
3. Include enough technical detail to reproduce and assess impact quickly:
   - Affected surface (e.g., attachment/HTML/SVG XSS, CSRF, auth or Step-Up bypass, `netguard` SSRF / BYOK bypass, cross-tenant IDOR, cryptographic key exposure, or payment/ledger bypass);
   - Deployment mode (`self_hosted` or `cloud`) and exact version tag or commit hash;
   - Minimal reproduction steps, proof-of-concept, or sanitized HTTP request/response payloads;
   - Potential security impact and any suggested remediation.

> Always redact real user passwords, cookies, tokens, API keys, and private email bodies from logs, screenshots, or sample `.eml` payloads before submitting.

## Response & Remediation Process

- **Initial Acknowledgment**: Maintainers aim to acknowledge receipt and triage severity within **72 hours**.
- **Remediation & Verification**: Confirmed vulnerabilities are fixed with regression tests on a private branch, alongside operational guidance when key rotation (`bryfo rotate-keys`) or session invalidation is warranted.
- **Coordinated Disclosure**: Once a patched release is available, we publish a GitHub Security Advisory and credit the reporter (with permission).

## Core Security Boundaries

For full architectural details, consult [docs/SECURITY.md](./docs/SECURITY.md) and [AGENTS.md](./AGENTS.md#4-non-negotiable-security--privacy-guardrails):

- Sandboxed HTML email rendering (`sandbox="allow-same-origin"` without `allow-scripts` + inline CSP), `SandboxMediaCSP` on attachments/BIMI/receipts, and PDF.js Web Worker `<canvas>` previews;
- Global `Sec-Fetch-Site` + `Origin`/`Referer` CSRF enforcement, `TRUSTED_PROXIES` validation, and dual `(IP, email)` rate limiting;
- Valkey-staged TOTP enrollment, replay prevention, `email_verified` OIDC enforcement, `X-Bryfo-Step-Up` elevation tokens, and instant `bryfo_session` revocation;
- Socket-level `netguard` `DialContext` SSRF and DNS-rebinding protection (with unconditional public-only dialing for user BYOK endpoints);
- Multi-key AES-256-GCM envelope encryption (`KeyRing`) with zero-downtime rotation via `bryfo rotate-keys`;
- Fail-closed payment webhook signature & exact amount verification backed by an append-only `credit_ledger`.
