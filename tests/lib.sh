# Shared setup and helpers of the end-to-end scripts, to be sourced after CLUSTER_SETUP
# is set to a function of kind.sh, and CONTEXT to created-node or existing-node. It builds mimik8s, creates or reuses the kind cluster,
# and writes a kubeconfig with the contexts of set_contexts.
#
# mimik8s runs with the node identity (system:node:<name> in system:nodes, by
# impersonation), so the Node authorizer and NodeRestriction apply as for a real
# kubelet. The admin identity (kc) only plays the external actors and cleans up.
#
# Env:
#   CLUSTER   kind cluster name (default: mimik8s-e2e)
#   LISTEN    address of the metrics endpoint (default: 127.0.0.1:10250)
#   MIMIK8S_BIN  static mimik8s binary to test instead of building one (as in CI)
#
# Requires: kind, kubectl, go (unless MIMIK8S_BIN is set), curl, jq, and a running
# container runtime (docker, or a podman machine).

POD="mimik8s-pod-0" # the MirrorPod of tests/manifests/pod.yaml
NS="default"
LISTEN="${LISTEN:-127.0.0.1:10250}"

cd "$(dirname "${BASH_SOURCE[0]}")/.."

source tests/kind.sh

case "$CONTEXT" in
	created-node) NODE="$CREATED_NODE" ;;
	existing-node) NODE="$EXISTING_NODE" ;;
	*) echo "unknown CONTEXT $CONTEXT" >&2; exit 1 ;;
esac

TMP="$(mktemp -d)"
KC="$TMP/kubeconfig"
BIN="${MIMIK8S_BIN:-}"
LOG="$TMP/mimik8s.log"
# mimik8s watches this copy of tests/manifests, so the tests can edit it.
MANIFESTS="$TMP/manifests"
mkdir -p "$MANIFESTS"
cp tests/manifests/*.yaml "$MANIFESTS/"
sed "s/NODE_NAME/$NODE/" tests/manifests/node.yaml >"$MANIFESTS/node.yaml"
MIMIK8S_PID=""

log() { printf '\n\033[96m=== %s\033[0m\n' "$*"; }
pass() { printf '\033[92m[PASS]\033[0m %s\n' "$*"; }
fail() {
	printf '\033[91m[FAIL]\033[0m %s\n' "$*" >&2
	[ -f "$LOG" ] && { echo "--- mimik8s log ---" >&2; cat "$LOG" >&2; }
	exit 1
}

cleanup() {
	local code=$?
	[ -z "$MIMIK8S_PID" ] || kill "$MIMIK8S_PID" 2>/dev/null || true
	delete_cluster >/dev/null 2>&1 || true
	rm -rf "$TMP"
	exit "$code"
}
trap cleanup EXIT

# kc: the admin identity, for external actors and cleanup only.
kc() { KUBECONFIG="$KC" kubectl "$@"; }

# node_field JQ, pod_field NAME JQ, lease_field JQ -> print a field of the live object:
# null if it is not set, nothing if the object does not exist.
node_field() { kc get node "$NODE" --ignore-not-found -o json | jq -rc "$1"; }
pod_field() { kc get pod -n "$NS" "$1" --ignore-not-found -o json | jq -rc "$2"; }
lease_field() { kc get lease -n kube-node-lease "$NODE" --ignore-not-found -o json | jq -rc "$1"; }
READY='.status.conditions[]? | select(.type=="Ready") | .status'
# The annotations of mimik8s on an object: [] once it is restored.
TAGS='[.metadata.annotations // {} | keys[] | select(startswith("mimik8s.sh/"))]'

# expect_eq DESC ACTUAL EXPECTED
expect_eq() {
	[ "$2" = "$3" ] || fail "$1: got '$2', want '$3'"
}

# wait_eq DESC EXPECTED TIMEOUT CMD... -> waits until CMD prints EXPECTED, fails after
# TIMEOUT seconds. A CMD that fails is tried again, whatever it prints.
wait_eq() {
	local desc="$1" expected="$2" timeout="$3" got deadline
	shift 3
	deadline=$((SECONDS + timeout))
	while :; do
		if ! got="$("$@" 2>/dev/null)"; then
			got="$got (the command failed)"
		elif [ "$got" = "$expected" ]; then
			return 0
		fi
		[ "$SECONDS" -lt "$deadline" ] || fail "$desc: got '$got' after ${timeout}s, want '$expected'"
		sleep 0.2
	done
}

# wait_change DESC OLD TIMEOUT CMD... -> same, until CMD prints something, other than OLD.
wait_change() {
	local desc="$1" old="$2" timeout="$3" got deadline
	shift 3
	deadline=$((SECONDS + timeout))
	while :; do
		if got="$("$@" 2>/dev/null)" && [ -n "$got" ] && [ "$got" != "$old" ]; then return 0; fi
		[ "$SECONDS" -lt "$deadline" ] || fail "$desc: still '$got' after ${timeout}s"
		sleep 0.2
	done
}

# start_mimik8s ARGS... -> runs mimik8s with the credentials of the node.
start_mimik8s() {
	"$BIN" --manifests "$MANIFESTS" --kube-config "$KC" --context "$CONTEXT" "$@" >>"$LOG" 2>&1 &
	MIMIK8S_PID=$!
}

# stop_mimik8s -> sends SIGTERM, waits up to 30s, sets STOP_CODE to the exit code.
STOP_CODE=""
stop_mimik8s() {
	local code=0 deadline=$((SECONDS + 30))
	kill -TERM "$MIMIK8S_PID" 2>/dev/null || true
	while kill -0 "$MIMIK8S_PID" 2>/dev/null && [ "$SECONDS" -lt "$deadline" ]; do sleep 0.1; done
	kill -KILL "$MIMIK8S_PID" 2>/dev/null || true # only if it is still there
	wait "$MIMIK8S_PID" 2>/dev/null || code=$?
	MIMIK8S_PID=""
	STOP_CODE="$code"
}

# crash_mimik8s -> kills mimik8s, so that it restores nothing.
crash_mimik8s() {
	kill -KILL "$MIMIK8S_PID"
	wait "$MIMIK8S_PID" 2>/dev/null || true
	MIMIK8S_PID=""
}

# check_log: the node identity must be enough for every call mimik8s makes.
check_log() {
	if grep -i "forbidden" "$LOG"; then fail "mimik8s hit a permission error as the node"; fi
}

if [ -z "$BIN" ]; then
	log "Build mimik8s"
	BIN="$TMP/mimik8s"
	# Static, as e2e-existing-node also runs it on the kind node, whose image may have another libc.
	CGO_ENABLED=0 go build -o "$BIN" ./cmd/mimik8s
fi

log "Create or reuse the kind cluster '$CLUSTER' (provider: ${KIND_EXPERIMENTAL_PROVIDER:-docker})"
# With this KUBECONFIG, the kubeconfig of the user is left alone.
KUBECONFIG="$KC" "$CLUSTER_SETUP"
expect_eq "identity of the context $CONTEXT" \
	"$(kc --context "$CONTEXT" auth whoami -o jsonpath='{.status.userInfo.username}')" "system:node:$NODE"
