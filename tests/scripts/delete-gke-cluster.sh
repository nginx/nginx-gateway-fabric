#!/usr/bin/env bash

set -eo pipefail

source scripts/vars.env

# Ignore "not found" so cleanup succeeds when the cluster was already removed or never created.
output=$(gcloud container clusters delete "${GKE_CLUSTER_NAME}" --zone "${GKE_CLUSTER_ZONE}" --project "${GKE_PROJECT}" --quiet 2>&1) || {
    if echo "$output" | grep -qi "not found"; then
        exit 0
    fi
    echo "$output" >&2
    exit 1
}
