#!/usr/bin/env bash
# Deletes everything up.sh created.
set -euo pipefail
source "$(dirname "$0")/env.sh"
kind delete cluster --name "$CLUSTER"
docker rm -f "$LOCALSTACK" >/dev/null 2>&1 || true
rm -rf "$ROOT/.kube" "$ROOT"/terraform/terraform.tfstate*
