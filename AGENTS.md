## Platform constraints
The app runs on OpenShift with SQLite on a single volume. Before designing or changing a feature,
read [docs/platform-constraints.md](docs/platform-constraints.md) and follow it. If a change adds
or breaks a constraint, update that file in the same PR.

## Public repository — environment information
This repository is public. Issues, PR descriptions, comments and commits are visible to anyone.
- Never commit or write cluster API URLs, console/route hostnames, namespaces, tokens,
  kubeconfig contents, or pull secrets.
- Use placeholders: <SANDBOX_API_URL>, <NAMESPACE>, <ROUTE_HOST>, <TOKEN>.
- When quoting `oc` / `rosa` output in a PR or issue, redact those values first.
- Environment-specific values go in git-ignored files (e.g. deploy/overlays/*/local.env)
  or GitHub Actions secrets; commit only `*.example` versions.
