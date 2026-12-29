#!/usr/bin/env bash
# Creates the kind cluster, LocalStack and all workloads. Safe to run again.
set -euo pipefail
source "$(dirname "$0")/env.sh"
cd "$ROOT"
mkdir -p .kube

echo "==> Building images"
docker build -q -t device-fleet/server:dev . &
server_build=$!
docker build -q -t device-fleet/worker:dev worker &
worker_build=$!
wait "$server_build"
wait "$worker_build"

echo "==> Creating kind cluster"
if ! kind get clusters 2>/dev/null | grep -qx "$CLUSTER"; then
  kind create cluster --config k8s/kind.yaml
fi
kind export kubeconfig --name "$CLUSTER"

echo "==> Loading images into the cluster (in the background)"
kind load docker-image --name "$CLUSTER" device-fleet/server:dev device-fleet/worker:dev &
image_load=$!

echo "==> Starting LocalStack"
if [ -z "$(docker ps -q -f "name=^$LOCALSTACK$")" ]; then
  docker rm -f "$LOCALSTACK" >/dev/null 2>&1 || true
  docker run -d --name "$LOCALSTACK" --network kind \
    -e SERVICES=dynamodb,s3,sqs localstack/localstack:4.4 >/dev/null
fi
until docker exec "$LOCALSTACK" curl -sf localhost:4566/_localstack/health >/dev/null 2>&1; do sleep 1; done

echo "==> Applying Terraform"
terraform() {
  docker run --rm --network kind -v "$ROOT/terraform:/work" -w /work \
    -e TF_VAR_endpoint="http://$LOCALSTACK:4566" hashicorp/terraform:1.9 "$@"
}
terraform init -input=false >/dev/null
terraform apply -input=false -auto-approve

echo "==> Deploying to Kubernetes"
wait "$image_load"
kubectl apply -k k8s
# Image tags do not change between builds, so restart to pick up new ones.
kubectl -n device-fleet rollout restart deployment/fleet-server deployment/snapshot-worker
kubectl -n device-fleet rollout status statefulset/postgres --timeout=180s
kubectl -n device-fleet rollout status deployment/redis --timeout=180s
kubectl -n device-fleet rollout status deployment/fleet-server --timeout=180s
kubectl -n device-fleet rollout status deployment/snapshot-worker --timeout=180s

echo "==> Ready: $API_URL"
