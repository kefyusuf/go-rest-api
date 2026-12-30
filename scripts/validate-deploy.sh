#!/usr/bin/env bash
set -euo pipefail
# Static validation only; no kubectl apply or cluster access.
out="${1:-tmp/deployment-validation}"
mkdir -p "$out"
helm lint deploy/helm/go-rest-api
helm template review deploy/helm/go-rest-api > "$out/helm-external-secret.yaml"
helm template review deploy/helm/go-rest-api --set secrets.existingSecret=   --set-string secrets.jwtSecret=synthetic-only-for-schema-validation-32-bytes   --set-string secrets.databaseURL=postgres://test --set-string secrets.redisURL=redis://test   > "$out/helm-generated-secret.yaml"
helm template review deploy/helm/go-rest-api --set serviceMonitor.enabled=false   --set ingress.enabled=false --set autoscaling.enabled=false --set networkPolicy.enabled=false   --set podDisruptionBudget.enabled=false --set serviceAccount.create=false > "$out/helm-minimal.yaml"
if helm template review deploy/helm/go-rest-api --set secrets.existingSecret= > /dev/null 2>&1; then
  echo "Expected missing Secret values to fail rendering" >&2
  exit 1
fi
kustomize build deploy/k8s > "$out/kustomize.yaml"
kubeconform -strict -summary -kubernetes-version 1.33.0   -schema-location 'https://raw.githubusercontent.com/yannh/kubernetes-json-schema/d1c4696e4196b30341bd6831f1eaead0585ce936/{{.NormalizedKubernetesVersion}}-standalone{{.StrictSuffix}}/{{.ResourceKind}}{{.KindSuffix}}.json'   -schema-location 'https://raw.githubusercontent.com/datreeio/CRDs-catalog/30883252474b5f2f5eba6a187d7bdc40da0678da/{{.Group}}/{{.ResourceKind}}_{{.ResourceAPIVersion}}.json'   "$out/helm-external-secret.yaml" "$out/helm-generated-secret.yaml" "$out/helm-minimal.yaml" "$out/kustomize.yaml"
