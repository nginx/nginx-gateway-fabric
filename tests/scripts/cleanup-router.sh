#!/usr/bin/env bash

set -o pipefail

source scripts/vars.env

# gcloud_delete runs a gcloud delete command, ignoring "not found" errors so cleanup
# can proceed when a resource was already removed or never created.
gcloud_delete() {
    local output
    if output=$(gcloud "$@" 2>&1); then
        return 0
    fi
    if echo "$output" | grep -qi "not found"; then
        return 0
    fi
    echo "$output" >&2
    return 1
}

status=0
gcloud_delete compute routers nats delete "${RESOURCE_NAME}" --quiet --router "${RESOURCE_NAME}" --router-region "${GKE_CLUSTER_REGION}" || status=$?
gcloud_delete compute routers delete "${RESOURCE_NAME}" --quiet --region "${GKE_CLUSTER_REGION}" || status=$?
exit "$status"
