# mimik8s

mimik8s emulates a running Kubernetes node, using valid kubelet credentials. It does not
execute the pods: the status and the metrics that it reports for the node and its pods are
made up, and can be set in YAML files.

## Usage

```sh
make build
make test-cluster
bin/mimik8s --manifests examples --context created-node --request-serving-cert
kubectl get node mimik8s-node-1   # in another terminal
```

| Option | Purpose |
|---|---|
| `--manifests` | Directory of the manifests. Required. |
| `--context` | The kubeconfig context. Required: the current context is never used. |
| `--kube-config` | The kubeconfig file, if not the default one. |
| `--request-serving-cert` | Ask the cluster for the certificate of the metrics endpoint. |
| `--serving-cert`, `--serving-key` | Use your own certificate instead. |
| `--no-kubelet-server` | Do not serve metrics. No certificate is needed. |
| `--listen` | Address of the metrics endpoint. Default: `:10250`. |
| `--stop-kubelet-unit` | Stop this systemd unit while mimik8s runs, and start it at the end. |

### Credentials

mimik8s works with the credentials of the node (`system:node:<name>` in the group
`system:nodes`), under the same restrictions as a kubelet. With other credentials it
prints a warning. A context that impersonates the node also works, such as those that
`make test-cluster` creates.

### Nodes with a real kubelet

Run mimik8s on the node as root, with `--stop-kubelet-unit kubelet.service`. The kubelet would
otherwise revert its changes and hold port 10250. The containers of the node usually keep
running, but no kubelet manages them.

## Manifests

| Kind | Purpose |
|---|---|
| `EmulatedNode` | The node: metadata, spec and status, and the CPU and memory usage to serve. Exactly one. |
| `MirrorPod` | A mirror pod to create on the node. Its `status` is merged over a Running status. |
| `PodPatch` | Changes what is reported for the other pods that match a selector, such as a crash loop. |
| `PodMetrics` | The CPU and memory usage to serve for a pod, by container. The pod need not exist. |

The [manifest reference](docs/manifests.md) documents all the fields, and [examples](examples) has a
manifest of each kind.

mimik8s applies the changes to the files while it runs, and reverts the changes that others make
to what it manages. Pods that the scheduler puts on the node need no manifest: they are reported
Running, with metrics.

### Mirror pods

A `MirrorPod` takes the spec of a core Pod, but it cannot refer to other API objects, such as a Secret
or a service account. When it changes:

- Spec or labels: the pod is deleted and created again, as a node cannot update a pod.
- Annotations, finalizers or status: the pod is patched in place. What the `MirrorPod` does not
  declare is removed.

The finalizer `mimik8s.sh/prevent-deletion` holds the pod when someone else deletes it, and
mimik8s removes it when it deletes the pod itself. Any other finalizer holds the pod until it is
removed from the pod or from the `MirrorPod`.

### Checking the manifests

`mimik8s validate` checks a directory without a cluster. It reports all the errors at once,
with the file, the line, the field and often a hint:

```console
$ mimik8s validate --manifests examples
valid, 1a2b3c4d (errors: 0, warnings: 0)
```

## Logs

mimik8s logs to stderr with klog, as Kubernetes components do. Each line starts with its
severity: `I` (info), `W` (warning) or `E` (error). `-v` adds debug messages, as info lines. The
default is `0`:

| `-v` | Adds |
|---|---|
| `2` | Manifest file events and reloads, lease renewals and metrics requests |
| `4` | What each sync of the node and of a pod decides |
| `6` | The requests to the API server, and from `8` their bodies |

## Stopping and cleaning up

On SIGINT (Ctrl-C) or SIGTERM, mimik8s cleans up:

| | Created by mimik8s | Existed before |
|---|---|---|
| Node | Cordoned and drained. Delete it with `kubectl delete node <name>`. | Restored |
| Pods | Deleted | Restored |
| Lease | Deleted | Left as last renewed |

The annotation `mimik8s.sh/managed` marks these objects as `owned` (created) or `adopted`, and
`mimik8s.sh/applied` records the previous values to restore. After a crash, run mimik8s again and
stop it normally to clean up.

mimik8s cannot undo these changes to an adopted node and its pods:

- The `providerID` and the `podCIDRs` of the node, which can only be set once.
- The default conditions of the node, such as `Ready`. Kubernetes marks them `Unknown` once
  mimik8s stops, until a kubelet reports them again.
- The last renewal of the lease.
- A container reported as terminated, if the restart policy of its pod does not let it run again.

## Development

```sh
make test   # unit tests
make lint   # needs golangci-lint
make test-cluster   # create a kind cluster to try mimik8s on, and point kubectl at it (needs jq)
make -j2 e2e CLUSTER=my-e2e   # needs kind, kubectl, jq and Docker or Podman
```

There are two end-to-end suites: `e2e-existing-node` runs mimik8s on a node whose kubelet keeps
running, and `e2e-created-node` on a node that mimik8s creates. They delete the kind clusters
`$CLUSTER` and `$CLUSTER-created` when they end. `make e2e` reuses the cluster of
`make test-cluster`, then deletes it. `make e2e-clean` deletes both.

### Test cluster

`make test-cluster` creates the kind cluster `$CLUSTER`, with a kind worker
`mimik8s-node-0`, and three kubectl contexts:

| Context | Identity |
|---|---|
| `admin` | The admin of the cluster. This becomes the current context. |
| `existing-node` | The node `mimik8s-node-0`, the kind worker. |
| `created-node` | The node `mimik8s-node-1`, which does not exist until mimik8s creates it. |

They replace contexts of the same names in your kubeconfig. Run it again to refresh them.
The cluster comes with metrics-server and
[kubelet-csr-approver](https://github.com/postfinance/kubelet-csr-approver), which approves the
serving certificates that mimik8s requests.

The kubelet of the worker keeps running, so `mimik8s-node-0` is Ready without mimik8s.
While mimik8s runs on it, the two revert each other's changes. To use `created-node`, copy
the examples and rename the node in `node.yaml` to `mimik8s-node-1`.
