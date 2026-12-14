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

skip_gke_master_control_node_access="${1:-false}"

# Remove VM IP from GKE master control node access, if required
if [ "${ADD_VM_IP_AUTH_NETWORKS}" = "true" ] && [ "${skip_gke_master_control_node_access}" != "true" ]; then
    CURRENT_AUTH_NETWORK=$(gcloud container clusters describe "${GKE_CLUSTER_NAME}" --zone "${GKE_CLUSTER_ZONE}" \
        --format="value(masterAuthorizedNetworksConfig.cidrBlocks[0])" | sed 's/cidrBlock=//')
    gcloud container clusters update "${GKE_CLUSTER_NAME}" --zone "${GKE_CLUSTER_ZONE}" --enable-master-authorized-networks --master-authorized-networks="${CURRENT_AUTH_NETWORK}"
fi

status=0
gcloud_delete compute instances delete "${RESOURCE_NAME}" --quiet --project="${GKE_PROJECT}" --zone="${GKE_CLUSTER_ZONE}" || status=$?
gcloud_delete compute firewall-rules delete "${RESOURCE_NAME}" --quiet --project="${GKE_PROJECT}" || status=$?
exit "$status"
