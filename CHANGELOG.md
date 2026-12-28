# Changelog

## v0.2.1

- Rewrote the chart README shown on Artifact Hub. No code changes.

## v0.2.0

### Behaviour changes
- **Exit code:** a successful cleanup now exits with `0`. It used to exit with `2`, which made Kubernetes mark CronJob runs as failed and retry them. Use `--exit-nonzero-on-changes` to get `2` when resources were deleted (or would be, in dry-run).
- **Image user:** the container runs as non-root (UID 65532). If you mount a kubeconfig, see the Docker section of the README.
- **`args.kinds` in the chart is now honoured.** It was ignored before, so both Pods and Jobs were always targeted.
- **Chart defaults:** read-only root filesystem (write `args.auditFile` under `/tmp` or an extra volume), `concurrencyPolicy: Forbid`, `backoffLimit: 1`, and Kubernetes >= 1.25.
- **Chart values are validated** by a JSON schema: unknown or invalid values fail the install.
- Unsupported `--kind` and `--output` values are rejected instead of ignored.

### Security
- Go 1.27.5, Kubernetes client 0.38 and updated `golang.org/x/*` modules.
- Base image moved to distroless Debian 13.
- The ClusterRole only allows listing namespaces, and listing and deleting Pods and Jobs.
- CI runs govulncheck and Trivy.

### Added
- `--completed-older-than`, `--failed-older-than` and `--evicted-older-than`.
- `--max-deletions` limits each run, oldest resources first.
- Summary at the end of each run, by kind and state.
- Webhook notifications in JSON or Slack format.
- Chart: CronJob options, extra volumes, Pod labels and annotations, image pull secrets, `ttlSecondsAfterFinished`.

### Fixed
- Durations in days and weeks (`7d`, `2w`, `1d12h`) work as documented.
- Resources that disappear between scan and delete are no longer errors.
- A resource recreated with the same name after the scan is not deleted.
- `--output json` prints `[]` instead of `null` when there is nothing to report.
- SIGTERM stops the run cleanly.
