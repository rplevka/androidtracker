# CI/CD and Supply-Chain Baseline

## Implemented controls

- `main` is protected. Required checks are `test / backend`, `test / android`,
  `test / scripts`, `test / security`, and `test / container`. Branch
  protection is strict, enforced for administrators, and changes land through
  pull requests.
- CI runs on push, pull requests (through the PR workflow), a weekly schedule,
  and manual dispatch.
- Go module files are verified with `go mod verify` and `go mod tidy -diff`.
  Go module release dates are checked against a 7-day quarantine by
  `scripts/check-go-dependency-age.py`.
- Trivy scans the filesystem (vulnerabilities, secrets, misconfigurations) and
  the built API image. Medium, high, and critical findings fail the job.
- `govulncheck` runs against the Go module graph and code.
- Third-party GitHub Actions are pinned to full commit SHAs. Docker base and
  service images are pinned to immutable digests.
- Dependabot updates Go modules, Gradle dependencies, GitHub Actions, Docker,
  and Docker Compose files weekly with a 7-day cooldown. Updates are grouped
  into minor/patch and major PRs. Non-major Dependabot PRs enable auto-merge
  only after required checks pass; grouped `major` PRs and semver-major
  updates remain manual.
- Production images are multi-stage, use distroless nonroot, and contain no
  package manager or build toolchain. Publish jobs only receive
  `packages: write`; pull-request jobs do not receive deployment secrets.

## Exceptions

- **Gradle dependency locking:** Android dependencies are pinned through
  `gradle/libs.versions.toml`, and Dependabot cooldown gates version updates,
  but Gradle dependency locking is not enabled yet. Manual dependency changes
  can bypass the release-age check. Owner: project maintainer. Review by
  2027-03-31.
- **Dependabot security updates:** Dependabot security updates ignore the
  cooldown by design. They still must pass all required CI and Trivy checks.
  Owner: project maintainer. Review by 2027-03-31.
- **`pull_request_target` policy:** GitHub blocks `pull_request_target` in
  public repositories by default. A repository Actions policy allows that
  event only for `.github/workflows/dependabot-auto-merge.yml`. The workflow
  never checks out pull request code; it checks the Dependabot author and
  same-repository head, then enables auto-merge or reads Dependabot metadata.
  Owner: project maintainer. Review by 2027-03-31.

## Verification

- Run `go test ./...`, `go vet ./...`, and `scripts/check-go-dependency-age.py`
  locally.
- CI validates the Trivy filesystem and image scans, module reproducibility,
  and the Android unit tests and debug APK build.
- Dependency updates are verified by CI and required branch checks before
  merge.
