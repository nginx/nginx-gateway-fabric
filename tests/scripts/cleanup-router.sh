#!/usr/bin/env bash

set -o pipefail

source scripts/vars.env

status=0
gcloud compute routers nats delete "${RESOURCE_NAME}" --quiet --router "${RESOURCE_NAME}" --router-region "${GKE_CLUSTER_REGION}" || status=$?
gcloud compute routers delete "${RESOURCE_NAME}" --quiet --region "${GKE_CLUSTER_REGION}" || status=$?
exit "$status"
