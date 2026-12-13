#!/usr/bin/env bash
set -euo pipefail
environment=${1:?Specify the Railway environment}
: "${RAILWAY_TOKEN:?Missing Railway environment token}" "${SERVICE_URL:?Missing service URL}"
if [[ "$environment" == development ]]; then
  : "${BILLINGPROOF_API_KEY:?Missing development smoke account}"
fi

# A newer service change may have landed while tests or approval were pending.
if [[ ${GITHUB_ACTIONS:-} == true ]]; then
  git fetch --quiet origin main
  git diff --exit-code --stat HEAD FETCH_HEAD -- service/ .github/scripts/deploy-service.sh
fi

deployment=$(npx --yes @railway/cli@5.81.1 up --detach --json \
  --service billingproof-service --environment "$environment" --message "$(git rev-parse HEAD)" |
  jq -er '.deploymentId')
echo "Waiting for Railway deployment $deployment"

# An earlier deployment can still be serving 200 while the new image builds.
for attempt in {1..60}; do
  if curl -fsS --max-time 10 "$SERVICE_URL/ready" |
     jq -e --arg id "$deployment" '.ok and .deploymentId == $id' >/dev/null; then
    curl -fsS --max-time 10 "$SERVICE_URL/health" |
      jq -e '.ok and .service == "billingproof-service" and .mode == "LIVE_STRIPE"' >/dev/null
    if [[ "$environment" == development ]]; then
      # Replay the original one-cent sandbox run. No new customer or spend per deploy.
      curl -fsS --max-time 20 "$SERVICE_URL/v1/runs" \
        -H "X-API-Key: $BILLINGPROOF_API_KEY" \
        --json '{"targetName":"Railway smoke","runId":"railway-smoke","transitions":1}' |
        jq -e '.idempotentReplay and .receipt.liveSubmitted and .receipt.costCents == 1' >/dev/null
    fi
    echo "Verified $environment deployment $deployment"
    exit 0
  fi
  sleep 5
done
echo "Deployment $deployment did not become ready" >&2
exit 1
