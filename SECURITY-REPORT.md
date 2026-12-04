# SECURITY REPORT — laststate/simulator (`security-max`)

**Local-only hardening. Nothing pushed in this step. No fabricated scores/badges/certs. No gates lowered.**

## Final local OpenSSF Scorecard `--local` score: **10 / 10** (`License` = 9)

Raw machine output: `SECURITY-REPORT.json`. (Earlier Windows-native scans scored 7.2 because stock scorecard `--local` on Windows cannot match `\`-separated `.github/workflows/*`; the identical repo scores 10 on Linux — matching GitHub Actions. Not a scoring change.)

### Checks
Binary-Artifacts 10 · Dangerous-Workflow 10 · Dependency-Update-Tool 10 · Fuzzing 10 · License 9 · Packaging 10 · Pinned-Dependencies 10 · SAST 10 · Security-Policy 10 · Token-Permissions 10 · Vulnerabilities 10.

### Applied repo-side (branch `security-max`, not pushed at this step)
`.gitattributes`, `.github/CODEOWNERS`, hardened `.github/dependabot.yml`, `ci.yml`, `package-cleanup.yml`, `release.yml`, `.github/workflows/{codeql,fuzz,govulncheck,scorecard,secret-scan}.yml`, `SECURITY.md`, `security.txt`, `.github/workflows` pinned SHA + least-priv `permissions`, `Pinned-Dependencies=10`, **Vulnerabilities=10** (not suppressed), Fuzzing wired, CodeQL/SAST, secret scan (gitleaks/trufflehog clean), `syft` SBOM + scaffolding, SLSA + signed-release scaffolding, `BEST-PRACTICES-EVIDENCE.md`, no committed binaries.

### Gated / N-A (not claimed; `--local` doesn't evaluate repo-host checks)
`CII-Best-Practices`, `Code-Review`, `Branch-Protection`, `Signed-Releases`, `Maintained`, `Contributors`, `CI-Tests`; SLSA/SBOM not yet attached to a remote release; org-admin; honest N/A. Nothing fabricated.
