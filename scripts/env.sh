# Shared settings, sourced by the other scripts.
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CLUSTER=device-fleet
LOCALSTACK=device-fleet-localstack
API_URL="${API_URL:-http://localhost:8088}"
# A project-local kubeconfig leaves your own kubectl context untouched.
export KUBECONFIG="$ROOT/.kube/config"
