# k8s-cleanup

Deletes finished Pods and Jobs once they reach a certain age. It covers completed, failed and evicted ones, and leaves anything still running alone. The chart installs it as a CronJob, or as a Job if you only want to run it once.

Dry-run is on by default, so a fresh install only logs what it would delete.

## Install

You need Helm 3.8 or newer and Kubernetes 1.25 or newer.

```bash
helm install cleanup oci://ghcr.io/onurbalmeida/charts/k8s-cleanup \
  --namespace ops --create-namespace
```

This runs every day at 02:00, checks all namespaces except `kube-system`, `kube-public` and `local-path-storage`, and reports anything older than 24 hours.

To see the result without waiting for the schedule, start a run by hand and read its log:

```bash
kubectl -n ops create job --from=cronjob/cleanup-k8s-cleanup cleanup-test
kubectl -n ops logs -f job/cleanup-test
```

If the list looks right, turn dry-run off:

```bash
helm upgrade cleanup oci://ghcr.io/onurbalmeida/charts/k8s-cleanup \
  --namespace ops \
  --set args.dryRun=false
```

Without `--version` Helm picks the latest release. Pin it for anything you care about.

## Examples

These are values files. Pass them with `-f values.yaml`.

Remove completed resources after an hour, keep failed ones for a week so there is time to debug them, and delete at most 100 per run:

```yaml
schedule: "*/30 * * * *"
args:
  dryRun: false
  completedOlderThan: 1h
  failedOlderThan: 7d
  maxDeletions: 100
```

Run once, in a single namespace:

```yaml
schedule: ""
args:
  dryRun: false
  allNamespaces: false
  namespace: my-app
  olderThan: 12h
```

Only Jobs, at 02:00 Lisbon time (time zones need Kubernetes 1.27 or newer):

```yaml
schedule: "0 2 * * *"
cronjob:
  timeZone: Europe/Lisbon
args:
  dryRun: false
  kinds: [job]
```

Deleting a Job also deletes its Pods.

### Keeping something

Anything labelled `keep=true` is skipped. Put the label on the Job as well as on its Pods, because a Pod is removed together with its Job. Use `args.protect` to change the label.

### Slack

Store the webhook URL in a Secret, in the same namespace as the release:

```bash
kubectl -n ops create secret generic cleanup-webhook \
  --from-literal=url="<your incoming webhook URL>"
```

```yaml
webhook:
  existingSecret: cleanup-webhook
  format: slack
```

By default a message is sent when something was deleted (or would be, in dry-run) or when a run fails. Set `webhook.on` to `always` or `errors` to change that. With `format: json` the same summary goes to any HTTP endpoint.

## Upgrading from 0.1.x

- `args.kinds` used to be ignored and now works. If you had set it, check that it says what you want.
- A successful run exits with `0`. It used to exit with `2`, which made Kubernetes mark the Job as failed.
- Unknown or invalid values now make the install fail.
- The container runs as non-root with a read-only filesystem. `args.auditFile` has to point to `/tmp` or to a volume you mount.
- Kubernetes 1.24 is no longer supported.

The [changelog](https://github.com/onurbalmeida/k8s-cleanup/blob/main/CHANGELOG.md) has the full list.

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `schedule` | string | `"0 2 * * *"` | Cron expression. Empty runs it once as a Job |
| `image.repository` | string | `ghcr.io/onurbalmeida/k8s-cleanup` | Container image repository |
| `image.tag` | string | chart `.appVersion` | Container image tag (for example `v0.2.0`) |
| `image.pullPolicy` | string | `IfNotPresent` | Image pull policy |
| `imagePullSecrets` | list | `[]` | Image pull secrets |
| `cronjob.timeZone` | string | `""` | IANA time zone (Kubernetes 1.27 or newer) |
| `cronjob.concurrencyPolicy` | string | `Forbid` | `Allow`, `Forbid` or `Replace` |
| `cronjob.suspend` | bool | `false` | Suspend the schedule |
| `cronjob.successfulJobsHistoryLimit` | int | `3` | Successful Jobs to keep |
| `cronjob.failedJobsHistoryLimit` | int | `1` | Failed Jobs to keep |
| `cronjob.startingDeadlineSeconds` | int | `null` | Deadline for a missed start |
| `backoffLimit` | int | `1` | Retries before the Job fails |
| `ttlSecondsAfterFinished` | int | `null` | Remove finished Jobs after N seconds |
| `args.dryRun` | bool | `true` | Don't delete, only report |
| `args.olderThan` | string | `"24h"` | Age threshold (`30m`, `12h`, `7d`, etc.) |
| `args.completedOlderThan` | string | `""` | Threshold for completed; empty uses `olderThan` |
| `args.failedOlderThan` | string | `""` | Threshold for failed; empty uses `olderThan` |
| `args.evictedOlderThan` | string | `""` | Threshold for evicted; empty uses `olderThan` |
| `args.kinds` | list(string) | `["pod","job"]` | Kinds to target |
| `args.allNamespaces` | bool | `true` | Scan every namespace except the excluded ones |
| `args.namespace` | string | `""` | Namespace when `allNamespaces=false`. Empty means `default` |
| `args.excludeNamespaces` | list(string) | `["kube-system","kube-public","local-path-storage"]` | Namespaces to skip when `allNamespaces=true` |
| `args.labelSelector` | string | `""` | Label selector |
| `args.fieldSelector` | string | `""` | Field selector |
| `args.completed` | bool | `true` | Include completed |
| `args.failed` | bool | `true` | Include failed |
| `args.evicted` | bool | `true` | Include evicted |
| `args.protect` | string | `"keep=true"` | Skip resources with this label (`key` or `key=value`). Empty turns it off |
| `args.concurrency` | int | `10` | Max parallel deletions |
| `args.maxDeletions` | int | `0` | Max deletions per run, oldest first (`0` = no limit) |
| `args.output` | string | `"text"` | Output: `text` or `json` |
| `args.auditFile` | string | `""` | Write NDJSON audit to file (under `/tmp` or an extra volume) |
| `args.exitNonZeroOnChanges` | bool | `false` | Exit code `2` if something was (or would be) deleted; marks the Job as failed |
| `args.logLevel` | string | `"info"` | `trace`, `debug`, `info`, `warn`, `error` |
| `args.extra` | list(string) | `[]` | Extra raw CLI args |
| `webhook.existingSecret` | string | `""` | Secret with the webhook URL; empty disables it |
| `webhook.secretKey` | string | `url` | Key in that Secret |
| `webhook.format` | string | `json` | `json` or `slack` |
| `webhook.on` | string | `changes` | `always`, `changes` (includes errors) or `errors` |
| `serviceAccount.create` | bool | `true` | Create a ServiceAccount |
| `serviceAccount.name` | string | `""` | Name of the ServiceAccount to use |
| `rbac.create` | bool | `true` | Create the ClusterRole and ClusterRoleBinding |
| `podAnnotations` / `podLabels` | object | `{}` | Extra Pod metadata |
| `podSecurityContext` | object | non-root, UID 65532 | Pod security context |
| `securityContext` | object | read-only root FS, no capabilities | Container security context |
| `extraVolumes` / `extraVolumeMounts` | list | `[]` | Extra volumes |
| `resources` | object | `{}` | Pod resources |
| `nodeSelector` | object | `{}` | Pod node selector |
| `tolerations` | list | `[]` | Pod tolerations |
| `affinity` | object | `{}` | Pod affinity |

## Permissions

The ClusterRole can list namespaces, and list and delete Pods and Jobs. It is cluster-wide even when you clean a single namespace. To use your own role, set `rbac.create=false`.

## Troubleshooting

**Nothing gets deleted.** Check that `args.dryRun` is `false`, then the age, the excluded namespaces and the `keep=true` label. `helm get values cleanup -n ops -a` shows what the release is using.

**`field is immutable` on upgrade.** Kubernetes does not allow changes to an existing Job. With `schedule: ""`, delete the old Job before upgrading.

**The Job is marked as failed.** Exit code `3` means there were errors, and the log says which. Exit code `2` only happens with `args.exitNonZeroOnChanges=true`.

**The audit file is gone.** `/tmp` does not outlive the Pod. Mount something persistent with `extraVolumes` and `extraVolumeMounts`.

For anything else, [open an issue](https://github.com/onurbalmeida/k8s-cleanup/issues).

## License

[Apache 2.0](https://github.com/onurbalmeida/k8s-cleanup/blob/main/LICENSE)
