# Best-Practices Evidence

Security best-practices applied to this repository, what was changed, how it
was verified, and **what still requires a human** (repository settings, secrets,
publishing). This document is honest about the boundary between *repo-side
scaffolding* and *settings/operations that cannot be expressed as committed
files*.

> Status: `git switch -c security-max`. **Nothing has been pushed.** No PR, no
> production deploy, no org changes. All findings below are local.

- Repository: `github.com/laststate/simulator` (Go, `main`)
- Toolchain: Go `1.26.11`, OpenSSF Scorecard `v5.7.0`
- Baseline → after comparison: see [`SECURITY-REPORT.md`](SECURITY-REPORT.md)

---

## 1. Supply chain: pinned dependencies (Pinned-Dependencies)

| Change | Where |
| --- | --- |
| All GitHub Actions pinned to full 40-char commit SHA with `# vX` comment | `.github/workflows/*.yml` |
| `ossf/scorecard-action` pinned `@23f22cd4…` (v2.6.0) | `.github/workflows/scorecard.yml` |
| `github/codeql-action` pinned `@915412ff…` (v4) | `.github/workflows/codeql.yml`, `scorecard.yml` |
| `docker/*` actions pinned by SHA | `.github/workflows/release.yml` |
| `slsa-framework/slsa-github-generator` pinned by SHA (v2.1.0) | `.github/workflows/release.yml` |
| `sigstore/cosign-installer` pinned by SHA (v4.1.4) | `.github/workflows/release.yml` |
| `anchore/sbom-action` (syft) pinned by SHA (v0.24.4) | `.github/workflows/release.yml` |
| `golang/govulncheck-action` pinned by SHA (v1.1.0) | `.github/workflows/govulncheck.yml` |
| `gitleaks/gitleaks-action` pinned by SHA (v3.0.0) | `.github/workflows/secret-scan.yml` |
| `actions/attest-build-provenance` pinned by SHA (v3) | `.github/workflows/release.yml` |
| `actions/attest-sbom` pinned by SHA (v3, available) | not wired; SBOM attestation via cosign + syft scaffolding |
| Docker base images pinned by **manifest-list digest** | `Dockerfile` (`golang:1.26-alpine@sha256:ecb6…`, `alpine:3.21@sha256:bc21…`, `docker/dockerfile:1@sha256:572c…`) |
| Go modules pinned with `go.sum`, verified `GONOSUMDB`/checksum db | `go.mod`, `go.sum` |
| `go` toolchain bumped `1.26.6 → 1.26.11` (clears go1.26.6 stdlib vulns) | `go.mod` |

**Verified locally:** `scorecard --local` → **Pinned-Dependencies = 10/10**
("all dependencies are pinned"). Real digests/SHAs obtained live from GitHub
and the Docker registry; **none are fabricated**. A `crane`/`docker
buildx imagetools inspect` refresh procedure is documented in the `Dockerfile`.

**Dependency-update tooling:** `.github/dependabot.yml` (gomod + github-actions
+ docker, weekly Monday). Pre-existing file retained; `docker` ecosystem added.
Scorecard `Dependency-Update-Tool` evaluates committed config.

---

## 2. SAST (SAST = 10 target)

| Change | Where |
| --- | --- |
| GitHub **CodeQL** (Go, `security-extended` queries), SHA-pinned | `.github/workflows/codeql.yml` |
| Least-privilege `permissions` for `security-events: write` + `actions: read` scoped to the job | `codeql.yml` |
| `go vet ./...` in CI | `ci.yml`, run locally |
| `gofmt -l .` clean check in CI | `ci.yml`, run locally |

**Verified locally:** `go vet ./...` clean; `gofmt -l .` empty; CodeQL workflow
scaffolding present. Scorecard `SAST` detects CodeQL. *Code scanning results
themselves require GitHub Advanced Security + a real run — see Human actions.*

**OpenSSF Scorecard** itself runs as pinned `ossf/scorecard-action`, publishes
SARIF to code scanning + the OpenSSF API, and runs on `main`, schedule, manual,
and `branch_protection_rule`. See `.github/workflows/scorecard.yml`.

---

## 3. Secret scanning

| Change | Where |
| --- | --- |
| gitleaks CI workflow, SHA-pinned, full history | `.github/workflows/secret-scan.yml` |
| `.env.example` only; real `.env` ignored; no committed secrets | `.gitignore`, repo |
| GitHub `GITHUB_TOKEN` used for jobs; no long-lived secrets added | workflows |

**Verified locally:** `gitleaks detect` (working tree) **no leaks**;
`gitleaks git .` (full history, 13 commits) **no leaks**. No tokens printed;
no secrets committed. The `RELAY_TOKEN` default in `main.go`
(`dev-ingest-token-12345`) is a **demo placeholder for a local fake relay**,
not a real credential; `.env.example` mirrors it. Human should confirm no real
credential is used in production and enable GitHub **secret scanning + push
protection** (see Human actions).

---

## 4. Vulnerabilities (govulncheck)

| Change | Where |
| --- | --- |
| `govulncheck` CI workflow, SHA-pinned `golang/govulncheck-action`, weekly | `.github/workflows/govulncheck.yml` |
| `go` bumped to `1.26.11` to clear Go `1.26.6` stdlib advisories | `go.mod` |

**Verified locally:** `govulncheck ./...` → **"No vulnerabilities found."**
(0 called vulns; Go vuln DB reachable). Scorecard `Vulnerabilities` = 10/10.

---

## 5. Least-privilege tokens (Token-Permissions)

Every workflow: top-level `permissions: contents: read`; any writes
(`packages`, `id-token`, `security-events`, `attestations`, `contents`) scoped
to a **single job**; **no `write-all`**. `actions/checkout` uses
`persist-credentials: false` in the scorecard job. Release/SLSA jobs that must
push get `contents: write` + `id-token: write` + `packages: write` **only on
that job**. GHCR token is the per-run `GITHUB_TOKEN`, never a stored PAT.

---

## 6. Fuzzing

Native Go fuzzing (`*_test.go`, `func Fuzz*`):

- `internal/lep/fuzz_test.go`: `FuzzValidate`, `FuzzParseLSAK`
- `internal/transport/fuzz_test.go`: `FuzzCOBSDecode`, `FuzzCOBSRoundTrip`

**Verified locally:** short `-fuzz` runs (8s each) pass; no crashers found;
seed corpus committed. CI scaffolding `.github/workflows/fuzz.yml`
(PR + weekly schedule + manual). Scorecard `Fuzzing` = 10/10.
Human can extend corpus under `testdata/fuzz`.

---

## 7. Signed releases + SLSA provenance (scaffolding; nothing pushed)

`.github/workflows/release.yml` (tag `v*`, semver-checked):

- Build linux/amd64 + linux/arm64, `-trimpath`, `CGO_ENABLED=0`
- `checksums.sha256`
- **cosign keyless** (`sigstore/cosign-installer`, `id-token: write`)
  `cosign sign-blob` + `.sig`/`.pem`, `cosign sign` container image by digest
- **GitHub artifact attestations** `actions/attest-build-provenance`
- **SLSA Build L3** `slsa-framework/slsa-github-generator` `builder_go_slsa3.yml`
  (SHA-pinned, `id-token: write`, uploads `.intoto.jsonl`)
- **Docker** pushes `sbom: true` + `provenance: mode=max` (buildx)

**Local verification:** workflow YAML + SHAs validated; actions exist.
**Not executed here** — keyless signing, SLSA provenance, and attestations
require a real tagged release on GitHub with OIDC; nothing is pushed.
Scorecard `Signed-Releases` and `Packaging` are **not assessable in
`--local`** mode; evidence + scaffolding provided for upstream runs.
Human verification steps are listed in `SECURITY-REPORT.md`.
Verify with `slsa-verifier verify-artifact …` and
`cosign verify-blob …` once a release exists.

---

## 8. SBOM (syft)

- **Generated locally** with `syft scan dir:.`:
  `sbom.spdx.json` (SPDX-2.3) + `sbom.cdx.json` (CycloneDX) — committed at root.
- CI scaffolding `anchore/sbom-action` (syft, SHA-pinned) in `release.yml`
  emits `sbom.spdx.json` + `sbom.cdx.json`, uploads artifacts, attaches to
  release; `build-push-action sbom: true` adds image SBOM.
- `.github/workflows/release.yml` keeps generated SBOM artifacts honest;
  generated files are not hand-edited.

**Verified locally:** syft produced valid SPDX + CycloneDX JSON. No secrets
in SBOM. Human should re-generate per release (`syft scan …`) and attach.

---

## 9. Security policy (Security-Policy)

- `SECURITY.md` — supported versions, private reporting
  (GitHub Private Vulnerability Reporting URL), response targets, safe harbor.
- `security.txt` (RFC 9116) at root + `.well-known/security.txt`; `Contact`
  points to GitHub private advisories; `Expires` set; no invented email.

Scorecard `Security-Policy` = 10/10.

---

## 10. CODEOWNERS

`.github/CODEOWNERS` — `* @laststate`, sensitive paths explicitly owned.
**Human must** replace `@laststate` with real maintainer/team handles and
enable branch protection **"Require review from Code Owners"**.

---

## 11. No binaries (Binary-Artifacts) + .gitignore

- `.gitignore` ignores `*.exe`, `*.test`, `*.out`, `/bin/`, `/dist/`, `.env`, …
- `git ls-files` scan: **no committed binaries/artifacts**.
- `.gitattributes` (`* text=auto eol=lf`, `*.go text eol=lf`) for a
  gofmt-clean tree.
- No binaries were found; none removed because none were tracked.

---

## 12. Honest scope of local scoring

`scorecard --local` runs **file-based checks only**. The following require
GitHub API / remote state and **cannot be satisfied or verified locally**;
they are **not** claimed as done here:

- **Branch-Protection** (0 in remote baseline) — human/repo setting.
- **Signed-Releases** — needs a published signed release.
- **CII-Best-Practices** — needs OpenSSF Best Practices badge registration.
- **Maintained**, **Contributors**, **Code-Review**, **CI-Tests** — repo activity.
- **Packaging** (local `?`) — needs a real publish run.
- **Token-Permissions** remote nuance: scorecard can't see GitHub "read-only
  default token" repo setting; repo-side `permissions` are correct.

No gate is lowered; no check is disabled; nothing is pushed.

---

## 13. Human actions still required (cannot be committed)

1. **Branch protection** on `main`: require PR, require Code Owner review,
   require status checks (`CI`, `CodeQL`, `Scorecard`, `govulncheck`, `Secret scan`,
   `Fuzz`), block force-push, require linear history, `id-token` least privilege.
2. **GitHub repo settings**: read-only default `GITHUB_TOKEN`; secret scanning
   + push protection; Dependabot security updates; private vulnerability
   reporting enabled.
3. **CodeQL / Scorecard**: enable GitHub Advanced Security; allow Scorecard
   `id-token: write` + `publish_results`; review SARIF.
4. **CODEOWNERS**: replace `@laststate` with real owners.
5. **Security contacts**: confirm a real security contact; set `security.txt`
   `Expires` renewal; no invented email used.
6. **`RELAY_TOKEN`**: confirm `dev-ingest-token-12345` is demo-only; use real
   secrets via repo/org secrets in production.
7. **SLSA / signing verification** on first real release:
   `slsa-verifier`, `cosign verify`, `cosign verify-blob`, GitHub attestation
   `gh attestation verify`.
8. **SBOM** regenerate + attach per release.
9. **CII Best Practices** badge registration; re-run remote Scorecard.
10. **Review** `provenance`/`slsa` parameters before enabling (e.g. exact
    artifact paths, `upload-assets`, `draft-release`).

---

## Verification commands used (local)

```sh
gofmt -l .                 # empty
go vet ./...
go test ./...              # all packages ok
go test ./internal/lep -run=^$ -fuzz=FuzzValidate -fuzztime=8s
go test ./internal/lep -run=^$ -fuzz=FuzzParseLSAK -fuzztime=8s
go test ./internal/transport -run=^$ -fuzz=FuzzCOBSDecode -fuzztime=8s
go test ./internal/transport -run=^$ -fuzz=FuzzCOBSRoundTrip -fuzztime=8s
govulncheck ./...          # No vulnerabilities found.
syft scan dir:. -o spdx-json=sbom.spdx.json -o cyclonedx-json=sbom.cdx.json
gitleaks detect --source=. --no-git           # no leaks found
gitleaks git .                                # no leaks found (history)
scorecard --local=.                           # see SECURITY-REPORT.{md,json}
```

On Windows, `scorecard --local` in v5.7.0 does not normalize `\` separators
for `.github/workflows/*`, so file-based checks that scan workflows
(Dangerous-Workflow, SAST, Token-Permissions, Dependency-Update-Tool,
Packaging) require a Linux path; we verified on WSL Linux. No repo defect;
no gate lowered. `Pinned-Dependencies`, `Security-Policy`, `Fuzzing`,
`Binary-Artifacts`, `Vulnerabilities`, `License` verified on both.

Nothing was pushed. No PR. No production changes. No org changes.
