# mimik8s

mimik8s emulates a Kubernetes node. It registers a Node, keeps it Ready, reports
its pods Running and serves the kubelet metrics that metrics-server reads. No
container runs.

One process emulates one node, described by YAML files in a directory. Changes to
the files are applied at once, and changes that others make to the node and its
pods are reverted at once.

## Usage

```sh
make build
bin/mimik8s --manifests examples --context my-context --request-serving-cert
```

With `--request-serving-cert`, mimik8s asks the cluster for a serving certificate
and prints the `kubectl certificate approve` command to run. Use `--serving-cert`
and `--serving-key` to pass your own instead. `--kube-config` and `--context` select
the credentials, and `--listen` the address of the metrics endpoint (`:10250`).

With `--no-kubelet-server`, mimik8s does not serve the metrics endpoint and needs no
serving certificate. metrics-server then has no metrics for the node and its pods.

To emulate a node that has a real kubelet, run mimik8s on that node as root with
`--stop-kubelet-unit kubelet.service`. mimik8s stops this systemd unit of the local machine
while it runs, so that the kubelet does not revert its changes or hold port 10250, and
starts it when it stops. The containers of the node usually keep running, but no kubelet
manages them.

mimik8s works with the credentials of the node (`system:node:<name>` in the group
`system:nodes`), under the same restrictions as a kubelet. With other credentials it
prints a warning.

`--context` is required: mimik8s changes a node, and never falls back to the current context
of the kubeconfig. `kubectl config get-contexts` lists the contexts.

## Manifests

| Kind | Purpose |
|---|---|
| `EmulatedNode` | The node: metadata, spec and status, and the CPU and memory usage to serve. Exactly one. |
| `MirrorPod` | A mirror pod to create on the node. Its `status` is merged over a Running status. |
| `PodPatch` | Changes what is reported for the other pods that match a selector, such as a crash loop. |
| `PodMetrics` | The CPU and memory usage to serve for a pod, by container. The pod need not exist. |

[examples](examples) documents the fields. These kinds are not CRDs: mimik8s only
reads them from the directory. `PodMetrics` is not the kind of `metrics.k8s.io`.

A `MirrorPod` only has the fields a node may set on a mirror pod. As a node cannot
update a pod, a change of its spec or labels deletes the pod and creates a new one. Its
annotations, finalizers and status are patched in place. On a pod that mimik8s created,
annotations, finalizers and status fields that the `MirrorPod` does not declare are removed.

Pods that the scheduler puts on the node need no manifest: they are reported
Running, with metrics.

### Checking the manifests

`mimik8s validate` checks a directory without a cluster. It reports all the errors at once,
with the file, the line, the field and often a hint:

```console
$ mimik8s validate --manifests examples
valid, 1a2b3c4d (errors: 0, warnings: 0)
```

An error makes mimik8s refuse the manifests. A warning is about something that it accepts, but
that most likely does not do what is meant, such as a status for a container that the pod does
not have. `-o json` prints the same as JSON. The exit code is `0` if the manifests are valid,
even with warnings, `1` if they are not, and `2` if the command itself is wrong or the directory
cannot be read. The API server may still reject a valid manifest: only a run tells.

## Logs

mimik8s logs to stderr with klog, as Kubernetes components do. Each line starts with its
severity: `I` (info), `W` (warning) or `E` (error). `-v` adds debug messages, as info lines:

| `-v` | Adds |
|---|---|
| `0` | Nothing. This is the default. |
| `2` | Manifest file events and reloads, lease renewals and metrics requests |
| `4` | What each sync of the node and of a pod decides |
| `6` | The requests to the API server, and from `8` their bodies |

Each level includes the ones before. `-v` also applies to the Kubernetes client library,
which adds messages of its own from level 1.

### Following a change

Each version of the manifest files has a hash, which `mimik8s validate` prints. The log lines
that start with `manifests <hash>:` tell what becomes of that version:

| Message | Meaning |
|---|---|
| `loaded, changed: ...` | The files are valid, and the changes are being applied. |
| `applied` | The changes are in the cluster. |
| `unchanged` | The files hold the same as before, such as after a change of a comment. |
| `not applied yet, retrying: ...` | The API server refused a change, or a pod on another node has the name of a `MirrorPod`. mimik8s tries again. |
| `not applied yet, waiting: ...` | A pod must be gone first, and a finalizer may hold it. |
| `rejected, keeping <hash>: ...` | The files are invalid, and the former version stays in use. |
| `warning: ...` | As in `mimik8s validate`. |

A script or a coding agent can so change the files and wait for the result:

1. Run mimik8s in the background, with its log in a file: `mimik8s --manifests DIR --context NAME ... 2>mimik8s.log`
2. Note the number of lines of the log, then change the files. A former version that comes
   back has the same hash, so only the lines after that count.
3. Run `mimik8s validate --manifests DIR`, and fix the errors.
4. Wait for `applied`, `unchanged`, `not applied yet` or `rejected` with the hash that it printed.

If several files change one after the other, mimik8s may skip the versions in between.
`applied` does not mean that a pod is healthy: one that a manifest puts in a crash loop is applied too.

## Stopping and cleaning up

mimik8s tags the node, the lease and the pods that it creates or changes with the
annotation `mimik8s.sh/managed`:

- `owned`: mimik8s created the object. On SIGINT or SIGTERM, it deletes the pods and the
  lease. A node that mimik8s created is cordoned and drained, not deleted: Kubernetes does
  not let a node delete itself. The node stays, unschedulable and without the annotations
  of mimik8s, so that an administrator can inspect it or remove it with
  `kubectl delete node <name>`.
- `adopted`: the object existed before. On SIGINT or SIGTERM, mimik8s restores what it
  changed and removes the tag. A pod that the scheduler put on the node is thus often
  Pending again.

With `--stop-kubelet-unit`, mimik8s then starts the unit, even if it was already stopped when
mimik8s started.

A second signal exits at once. After that, a crash or a `kill -9`, the kubelet stays stopped:
run mimik8s again and stop it normally, or run `systemctl start <unit>`.

The annotation `mimik8s.sh/applied` of the node and of the adopted pods records the
previous values of what mimik8s changed. After a crash, the next run keeps these values:
it applies the current manifests on top, and restores what they no longer change. If the
annotation is lost, mimik8s prints a warning, and cannot restore the former values.

Some changes stay: the `providerID` and the `podCIDRs` of a node, which can only be set
once, its default conditions, which Kubernetes marks Unknown, the renewal of a lease that
existed before, and a terminated container that its restart policy does not let run again.

The finalizer `mimik8s.sh/prevent-deletion` in a `MirrorPod`, as in the example, holds the pod
when someone else deletes it. mimik8s removes it when it deletes the pod itself: when it
stops, when the `MirrorPod` is removed, and to recreate the pod. Any other finalizer holds
the pod until it is removed from the pod or from the `MirrorPod`.

## Development

```sh
make test   # unit tests
make lint   # needs golangci-lint
make test-cluster   # create a kind cluster to try mimik8s on, and point kubectl at it (needs jq)
make -j2 e2e CLUSTER=my-e2e   # needs kind, kubectl, jq and Docker or Podman
```

`make test-cluster` creates the kind cluster `$CLUSTER`, with a kind worker
`mimik8s-node-0`, and three kubectl contexts:

| Context | Identity |
|---|---|
| `admin` | The admin of the cluster. This becomes the current context. |
| `existing-node` | The node `mimik8s-node-0`, the kind worker, which is also the node of the examples. |
| `created-node` | The node `mimik8s-node-1`, which does not exist until mimik8s creates it. |

They replace contexts of the same names in your kubeconfig. Run it again to refresh them.

The kubelet of the worker keeps running, so `mimik8s-node-0` is Ready without mimik8s.
While mimik8s runs on it, the two revert each other's changes. To use `created-node`, copy
the examples and rename the node in `node.yaml` to `mimik8s-node-1`.

There are two end-to-end suites: `e2e-existing-node` runs mimik8s on a node whose kubelet
keeps running, and `e2e-created-node` on a node that mimik8s creates.
They delete the kind clusters `$CLUSTER` and `$CLUSTER-created` when
they end. `make e2e` reuses the cluster
of `make test-cluster`, then deletes it. `make e2e-clean` deletes both.
