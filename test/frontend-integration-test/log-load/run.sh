#!/usr/bin/env bash
# Copyright 2026 The Kubeflow Authors
# SPDX-License-Identifier: Apache-2.0

# Exercise the built UI against a local API image without touching an existing cluster.
set -euo pipefail
# Keep stdout exclusively for the measured JSON lines.
exec 3>&1 1>&2
cd "$(dirname "$0")/../../.."
: "${LOG_API_IMAGE:?Set LOG_API_IMAGE to a local KFP API server image with /bin/apiserver and /config}"
docker image inspect "$LOG_API_IMAGE" >/dev/null
test -f frontend/server/dist/app.js || {
  echo 'Build the UI server before running the log tests.' >&2
  exit 1
}

tmp=$(mktemp -d)
export KUBECONFIG="$tmp/kube"
cluster="kfp-load-$(openssl rand -hex 5)"
database="$cluster-db"
out="evidence/$PLACEMENT"
suite=test/frontend-integration-test/log-load
cleanup() {
  # Keep client-side rate-limit evidence with the fixture log, before teardown.
  for api in api-true-main api-false-main; do
    echo "Kubernetes client waits for $api"
    kubectl logs "$api" --request-timeout=5s 2>/dev/null | grep -E '^(CONTROLTIME|REJECTION|STAGES|SQLPOOL|WIRE|QUEUE) ' > "$out/$BURST-$api.txt" || true
  done
  echo "MariaDB connection budget and cumulative pressure"
  docker exec -i "$database" sh -c \
    'MYSQL_PWD="$MARIADB_PASSWORD" mariadb -u fixture mlpipeline' <<'SQL' || true
SHOW VARIABLES LIKE 'max_connections';
SHOW GLOBAL STATUS LIKE 'Max_used_connections';
SHOW GLOBAL STATUS LIKE 'Connection_errors_max_connections';
SQL
  sudo ip route del 10.42.0.0/16 via "$gateway" 2>/dev/null || true
  docker rm -fv "$database" || true
  docker rm -fv "$cluster" || true
  rm -rf "$tmp"
}
docker save "$LOG_API_IMAGE" -o "$tmp/local.tar"
docker run -d -v "$tmp/local.tar:/var/lib/rancher/k3s/agent/images/local.tar:ro" --privileged --cpuset-cpus="$SERVER_CPUS" --name "$cluster" --hostname lognode \
  rancher/k3s:v1.33.4-k3s1 server --kubelet-arg=container-log-max-size=256Mi --disable=traefik,servicelb,metrics-server,local-storage --disable-network-policy
gateway=$(docker inspect -f '{{range.NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$cluster")
trap cleanup EXIT
sudo ip route add 10.42.0.0/16 via "$gateway"
for i in {1..90}; do
  if docker exec "$cluster" cat /etc/rancher/k3s/k3s.yaml 2>/dev/null | sed "s/127.0.0.1/$gateway/g" > "$KUBECONFIG" && kubectl get node lognode >/dev/null 2>&1; then break; fi
  sleep 1
done
kubectl wait node/lognode --for=condition=Ready --timeout=90s || { docker logs "$cluster" 2>&1 | grep 'level=error' | cut -c1-200 |tail -10; exit 1; }
kubectl get node lognode -o jsonpath='{.status.images[*].names}' | tr ' ' '\n' | grep kfp-log-qualification || true
kubectl get nodes -o wide
docker exec "$cluster" grep Cpus_allowed_list /proc/1/status
grep Cpus_allowed_list /proc/self/status
if [[ ${SUBMIT:-0} == 1 ]]; then
  # Register the API for real submissions. No workflow controller is installed,
  # so these measurements end at persistence and Workflow creation.
  kubectl apply -k manifests/kustomize/third-party/argo/installs/namespace/cluster-scoped
  kubectl wait --for=condition=Established crd/workflows.argoproj.io --timeout=90s
fi
kubectl create serviceaccount logs-api
kubectl create clusterrole logs-review --verb=create --resource=subjectaccessreviews.authorization.k8s.io
kubectl create clusterrolebinding logs-review --clusterrole=logs-review --serviceaccount=default:logs-api

for tenant in a b; do
  ns="logs-$tenant"
  kubectl create namespace "$ns"
  kubectl -n "$ns" wait --for=create serviceaccount/default --timeout=60s
  if [[ ${SUBMIT:-0} == 1 ]]; then
    kubectl -n "$ns" create serviceaccount pipeline-runner
    kubectl -n "$ns" create role submit-workflows --verb=create --resource=workflows.argoproj.io
    kubectl -n "$ns" create rolebinding submit-workflows --role=submit-workflows --serviceaccount=default:logs-api
    kubectl -n "$ns" create -f - <<YAML
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: submit-runs
rules:
- apiGroups: [pipelines.kubeflow.org]
  resources: [runs, experiments]
  verbs: [create]
YAML
    kubectl -n "$ns" create rolebinding submit-runs --role=submit-runs --user="$tenant@example.test"
  fi
  kubectl -n "$ns" create role log-pods --verb=get --resource=pods,pods/log
  kubectl -n "$ns" create rolebinding log-pods --role=log-pods --serviceaccount=default:logs-api
  # Runs are API resources checked by SubjectAccessReview, without a matching CRD.
  kubectl -n "$ns" create -f - <<YAML
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: reader
rules:
- apiGroups: [pipelines.kubeflow.org]
  resources: [runs]
  resourceNames: [shared-wf]
  verbs: [get, readLog]
- apiGroups: [pipelines.kubeflow.org]
  resources: [runs]
  verbs: [list]
YAML
  kubectl -n "$ns" create rolebinding reader --role=reader --user="$tenant@example.test"
  for size in 1 10 100; do
    pod=log-$size
    lines=$((size*2048))
    kubectl -n "$ns" create -f - <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: $pod
  labels:
    pipeline/runid: run-$tenant
spec:
  automountServiceAccountToken: false
  restartPolicy: Never
  containers:
  - name: main
    image: busybox:1.37
    command: ["sh", "-c"]
    args:
    - |
      awk 'BEGIN {for(i=0;i<$lines;i++) printf "%-511s\n", "live-$tenant-$size-" i}'
      sleep 3600
YAML
  done
done
kubectl run archive --image=ghcr.io/chrislusf/seaweedfs:4.54 --restart=Never \
  --overrides='{"spec":{"automountServiceAccountToken":false}}' \
  -- server -s3 -dir=/data -ip=127.0.0.1 -ip.bind=0.0.0.0
# Identical in both arms. Use the node network with a separate CPU cgroup.
MARIADB_PASSWORD=$(openssl rand -hex 24)
printf %s "$MARIADB_PASSWORD" | kubectl create secret generic logs-db --from-file=password=/dev/stdin
MARIADB_PASSWORD="$MARIADB_PASSWORD" docker run -d --name "$database" --network "container:$cluster" \
  --cpuset-cpus="$SERVER_CPUS" -e MARIADB_DATABASE=mlpipeline -e MARIADB_USER=fixture \
  -e MARIADB_PASSWORD -e MARIADB_RANDOM_ROOT_PASSWORD=1 mariadb:11.4
unset MARIADB_PASSWORD
for i in {1..90}; do
  if docker exec "$database" healthcheck.sh --connect --innodb_initialized; then break; fi
  sleep 2
done
docker exec "$database" healthcheck.sh --connect --innodb_initialized
kubectl wait --for=condition=Ready pod/archive --timeout=180s

archive_port=$(kubectl get pod archive -o jsonpath='{.status.podIP}')
bucket="http://$archive_port:8333/mlpipeline"
ip route get "$archive_port"
curl -fsS --retry 10 --retry-all-errors --retry-delay 1 -X PUT "$bucket"
python3 "$suite/structured.py" "$tmp"
for tenant in a b; do
  for size in 1 10 100; do
    pod=log-$size
    key="private-artifacts/logs-$tenant/shared-wf/2026/12/10/$pod/main.log"
    curl -fsS -X PUT --data-binary @"$tmp/$tenant-$size" "$bucket/$key"
    kubectl -n "logs-$tenant" wait --for=condition=Ready "pod/$pod" --timeout=120s
  done
done

start_api() {
  local mode=$1 db_ip store_ip
  local namespace='valueFrom: {fieldRef: {fieldPath: metadata.namespace}}'
  local layout=''
  if [[ $mode == false ]]; then
    namespace="value: logs-a"
    # Standalone opts into the same partitioned layout multi-user uses by default.
    layout='private-artifacts/{{workflow.namespace}}/{{workflow.name}}/{{workflow.creationTimestamp.Y}}/{{workflow.creationTimestamp.m}}/{{workflow.creationTimestamp.d}}/{{pod.name}}'
  fi
  local variant=${2:-main}
  local pod="api-$mode-$variant"
  db_ip=$gateway
  store_ip=$(kubectl get pod archive -o jsonpath='{.status.podIP}')
  kubectl create -f - <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: $pod
spec:
  serviceAccountName: logs-api
  containers:
  - name: relay
    image: "$LOG_API_IMAGE"
    imagePullPolicy: Never
    command: ["/usr/bin/relay"]
    env:
    - {name: STORE, value: "$store_ip"}
    - {name: DELAY, value: "$REVERSE"}
  - name: server
    resources:
      requests: {cpu: 200m, memory: 256Mi}
      limits: {cpu: "2", memory: 1Gi}
    image: "$LOG_API_IMAGE"
    imagePullPolicy: Never
    command: ["/bin/apiserver"]
    args: ["-config", "/config", "-collectMetricsFlag=false", "-logtostderr=true"]
    env:
    - {name: DBCONFIG_MYSQLCONFIG_HOST, value: "$db_ip"}
    - {name: DBCONFIG_MYSQLCONFIG_PORT, value: "3306"}
    - {name: DBCONFIG_MYSQLCONFIG_USER, value: fixture}
    - name: DBCONFIG_MYSQLCONFIG_PASSWORD
      valueFrom:
        secretKeyRef:
          name: logs-db
          key: password
    - {name: OBJECTSTORECONFIG_HOST, value: "127.0.0.1"}
    - {name: OBJECTSTORECONFIG_PORT, value: "8333"}
    - {name: OBJECTSTORECONFIG_REGION, value: us-east-1}
    - {name: OBJECTSTORECONFIG_SECURE, value: "false"}
    - {name: KFP_LOG_POD_CLIENT_QPS, value: "$LOG_RATE"}
    - {name: KFP_LOG_SAR_CLIENT_QPS, value: "$LOG_RATE"}
    - {name: KFP_LOG_POD_CLIENT_BURST, value: "20"}
    - {name: KFP_LOG_SAR_CLIENT_BURST, value: "20"}
    - {name: SOAK, value: "1"}
    - {name: KFP_ARCHIVE_EXPERIMENT, value: "$variant"}
    - {name: MULTIUSER, value: "$mode"}
    - {name: KFP_LOG_ARCHIVE_KEY_FORMAT, value: "$layout"}
    - {name: POD_LOG_CONTAINER_NAME, value: main}
    - {name: KUBEFLOW_USERID_HEADER, value: kubeflow-userid}
    - {name: KUBEFLOW_USERID_PREFIX, value: ""}
    - {name: POD_NAME, valueFrom: {fieldRef: {fieldPath: metadata.name}}}
    - {name: POD_NAMESPACE, $namespace}
    readinessProbe:
      httpGet: {path: /apis/v2/healthz, port: 8888}
      periodSeconds: 3
YAML
  kubectl wait --for=condition=Ready "pod/$pod" --timeout=120s || {
    kubectl get pods -o wide
    kubectl get events --field-selector "involvedObject.name=$pod" | tail -8
    kubectl logs "$pod" -c server --tail=120 | grep -Ei 'fatal|fail|error|panic|^F[0-9]|initialized' | grep -Eiv 'secret|password|dsn|mysql:|@tcp' | head -18 || true
    return 1
  }
  local_port=$(kubectl get pod "$pod" -o jsonpath='{.status.podIP}')
  ip route get "$local_port"
  curl -fsS "http://$local_port:8888/apis/v2/healthz"
}

active=false
if [[ $MODE == multi ]]; then active=true; fi
start_api "$active" "$API_FIRST"
docker exec -i "$database" sh -c 'MYSQL_PWD="$MARIADB_PASSWORD" mariadb -u fixture mlpipeline' \
  < test/frontend-integration-test/log-load/seed.sql

for address in "$local_port"; do
  curl -fsS --max-time 6 --retry 10 --retry-delay 1 --retry-all-errors \
    -H 'kubeflow-userid: a@example.test' "http://$address:8888/apis/v2/runs?namespace=logs-a&sort_by=created_at%20asc&page_size=4" \
    -o "$tmp/list"
  grep -q '"run-a"' "$tmp/list"
done
export LOAD_NODE=lognode
mkdir "$tmp/static"
cp frontend/index.html "$tmp/static/"

snapshot() {
  docker exec -i "$database" sh -c 'MYSQL_PWD="$MARIADB_PASSWORD" mariadb -u fixture mlpipeline' <<'SQL'
SELECT COUNT(*) FROM run_details;
SELECT COUNT(*) FROM tasks;
CHECKSUM TABLE run_details, tasks EXTENDED;
SQL
}
snapshot > "$out/before.txt"
node "$suite/soak.mjs" "$local_port" "$archive_port" "$tmp" >&3 || failed=1
pod="api-$active-$API_FIRST"
kubectl logs "$pod" -c server | grep -E '^(memory|fixtureReader|storeOpen) ' > "$out/api.txt"
kubectl logs "$pod" -c relay | grep '^relay ' > "$out/relay.txt"
kubectl get pod "$pod" -o jsonpath='{.status.containerStatuses[*].restartCount}' > "$out/restarts.txt"
test "${failed:-0}" = 0
snapshot > "$out/after.txt"
diff -u "$out/before.txt" "$out/after.txt"
