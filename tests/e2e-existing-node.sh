#!/usr/bin/env bash
# End-to-end test of mimik8s on an existing node, whose kubelet keeps running: mimik8s
# takes over the node, survives a crash, and leaves the node as it was when it stops.
# The last test runs mimik8s on the node itself, with --stop-kubelet-unit.
# See lib.sh for the environment variables and the requirements.
#
# The kubelet and mimik8s revert each other's changes, so wait for a value instead of
# reading it once.

set -euo pipefail

CLUSTER_SETUP=ensure_cluster_with_node
CONTEXT=existing-node
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

REAL="e2e-real" # a pod that the kubelet runs

# What mimik8s must restore. The conditions are left out: the kubelet updates them.
STATE='{uid: .metadata.uid, labels: .metadata.labels, annotations: .metadata.annotations, finalizers: .metadata.finalizers,
	spec, status: (.status | {capacity, allocatable, addresses, nodeInfo, daemonEndpoints, images})}'

expect_taken_over() {
	wait_eq "node label" mimik8s 30 node_field '.metadata.labels["node-type"]'
	wait_eq "node capacity and address" '["400","10.0.0.10"]' 30 \
		node_field '[.status.capacity.pods, (.status.addresses[] | select(.type=="InternalIP") | .address)]'
	wait_eq "node Ready" True 30 node_field "$READY"
}

# A kubelet deletes a mirror pod that has no static pod. The finalizer of the MirrorPod
# holds it.
expect_mirror_pod_held() {
	wait_eq "mirror pod Terminating, Running and Ready" '[true,"Running","True"]' 60 \
		pod_field "$POD" "[.metadata.deletionTimestamp != null, .status.phase, ($READY)]"
}

log "Prepare the node"
kc wait --for=condition=Ready "node/$NODE" --timeout=120s >/dev/null
# The manifest overwrites this label, and the kubelet does not restore it.
kc label node "$NODE" node-type=before --overwrite >/dev/null
grep -q 'mimik8s.sh/prevent-deletion' "$MANIFESTS/pod.yaml" || fail "the MirrorPod has no finalizer"
# The PodPatch of tests/manifests reports this pod in a crash loop. Its image is already on
# the kind node: a pull would change the images of the node, which are compared below.
kc apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: $REAL
  namespace: $NS
  labels: {app: $REAL}
spec:
  nodeSelector: {kubernetes.io/hostname: $NODE}
  containers:
    - name: main
      image: registry.k8s.io/pause:3.10
YAML
kc wait --for=condition=Ready -n "$NS" "pod/$REAL" --timeout=120s >/dev/null
real_uid="$(pod_field "$REAL" .metadata.uid)"
expect_eq "mimik8s annotations before the start" "$(node_field "$TAGS")" "[]"
before="$(node_field "$STATE")"

log "mimik8s takes over the attributes of the node"
start_mimik8s --no-kubelet-server
expect_taken_over
expect_eq "node managed annotation" "$(node_field '.metadata.annotations["mimik8s.sh/managed"]')" "adopted"
wait_eq "Ready of the patched real pod" False 30 pod_field "$REAL" "$READY"
pass "node taken over"

log "The mirror pod deleted by the kubelet is held by its finalizer, and reported Ready"
expect_mirror_pod_held
pod_uid="$(pod_field "$POD" .metadata.uid)"
pass "mirror pod Terminating but Ready"

log "After a crash, the next run takes over again with the same mirror pod"
crash_mimik8s
expect_eq "node label after the crash" "$(node_field '.metadata.labels["node-type"]')" "mimik8s"
start_mimik8s --no-kubelet-server
expect_taken_over
expect_mirror_pod_held
expect_eq "mirror pod UID" "$(pod_field "$POD" .metadata.uid)" "$pod_uid"
pass "node taken over again"

log "A stop deletes the mirror pod, and restores the node and its real pods"
stop_mimik8s
# At once, before the kubelet restores the status by itself.
after="$(node_field "$STATE")"
expect_eq "exit code" "$STOP_CODE" "0"
[ "$after" = "$before" ] || fail "node not restored: $(diff <(jq -S . <<<"$before") <(jq -S . <<<"$after"))"
expect_eq "mirror pod" "$(pod_field "$POD" .metadata.name)" ""
expect_eq "lease annotations" "$(lease_field "$TAGS")" "[]"
expect_eq "real pod UID and annotations" "$(pod_field "$REAL" "[.metadata.uid, $TAGS]")" "[\"$real_uid\",[]]"
wait_eq "Ready of the real pod" True 30 pod_field "$REAL" "$READY"
wait_eq "node Ready" True 30 node_field "$READY"
pass "node restored"

log "With --stop-kubelet-unit, the kubelet is stopped while mimik8s runs on the node"
RUNTIME=docker
[ "${KIND_EXPERIMENTAL_PROVIDER:-}" != podman ] || RUNTIME=podman
WORKER="$CLUSTER-worker"
on_worker() { "$RUNTIME" exec "$WORKER" "$@"; }
# systemctl is-active fails if the unit is not active.
kubelet_state() { on_worker systemctl show kubelet.service --property=ActiveState --value; }
# The image of the node may have another libc.
CGO_ENABLED=0 go build -o "$TMP/mimik8s-static" ./cmd/mimik8s
on_worker mkdir -p /opt/mimik8s
"$RUNTIME" cp "$TMP/mimik8s-static" "$WORKER:/opt/mimik8s/mimik8s"
"$RUNTIME" cp "$MANIFESTS" "$WORKER:/opt/mimik8s/manifests"
expect_eq "kubelet before the start" "$(kubelet_state)" "active"
on_worker /opt/mimik8s/mimik8s --manifests /opt/mimik8s/manifests \
	--kube-config /etc/kubernetes/kubelet.conf --context default-context \
	--no-kubelet-server --stop-kubelet-unit kubelet.service >>"$LOG" 2>&1 &
MIMIK8S_PID=$! # the exec, which does not forward signals
expect_taken_over
expect_eq "kubelet while mimik8s runs" "$(kubelet_state)" "inactive"
on_worker pkill -TERM -x mimik8s
code=0
wait "$MIMIK8S_PID" || code=$?
MIMIK8S_PID=""
expect_eq "exit code" "$code" "0"
expect_eq "kubelet after the stop" "$(kubelet_state)" "active"
expect_eq "node annotations" "$(node_field "$TAGS")" "[]"
wait_eq "node Ready" True 60 node_field "$READY"
pass "kubelet stopped, then started"

check_log
log "All checks passed"
