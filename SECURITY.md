# Security policy

## Reporting a vulnerability

Please do not report security issues in public issues, pull requests or discussions. Use GitHub's
[private vulnerability reporting](https://github.com/mavrovde/viafrei-translator/security/advisories/new).

- **Acknowledgement** within 3 working days.
- **Coordinated disclosure:** we publish an advisory once a fix is released, and at the latest 90 days after your report unless we
  agree another date with you.
- **Remediation targets** from confirmation: critical 2 days, high 7 days, medium 30 days, low with the next minor release.

Please describe a leaked credential by where you found it, not by quoting it.

## Supported versions

Until 1.0.0 only the newest release receives fixes.

## What the service promises

- It has no authentication. It is made to be reached by one client inside one network; that network must refuse everyone else, also
  for the model server.
- No log line, error or metric holds a text of a request, and no output holds a secret.
- A request is bounded in size, number of texts, time and how many are answered at once.
- Its database sessions that read are read-only; the one that writes writes stored translations alone.
- The images run without root, without capabilities and on a read-only file system.
- The models are fetched at pinned revisions, and one file that differs from its checksum stops the build.

A way around any of it is a vulnerability.

## Automated checks

| Check | Workflow | Runs on |
|-|-|-|
| linters (gosec among them), unit and integration tests, govulncheck | CI | every pull request, every push to `main` |
| Trivy over the service's image | CI | every pull request, every push to `main` |
| Trivy over the models image | CI | when something it is made or checked with changed |
| Trivy over both images, for each platform | Release | every release, before a tag is set |
| CodeQL over Go, Python and the workflows | Security | every pull request, every push to `main` |
| gitleaks over the whole history | Security | every pull request, every push to `main` |
| dependency review | Security | pull requests |
| OpenSSF Scorecard | Scorecard | when the branch protection changes, and by hand |

A release needs CI and Security green on its commit. Dependabot proposes updates of the Go modules, the actions and the base images
after a cooldown of seven days. The Python packages of the model server are pinned in `models/Dockerfile` and the images named inside
`run:` lines and scripts (actionlint, Trivy, gitleaks, PostGIS) by digest; both are updated by hand.
