#!/usr/bin/env bash

set -o pipefail

status=0
bash scripts/cleanup-vm.sh true || status=$?
bash scripts/cleanup-router.sh || status=$?
make delete-gke-cluster || status=$?
rm -f scripts/vars.env || status=$?
exit "$status"
