#!/usr/bin/env bash
#
# Tests for the release helper scripts: image targets, release completeness,
# binary version stamping, and the telemetry endpoint stamped into binaries.
#
# Usage: release-scripts_test.sh

set -uo pipefail

DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
TMP="$(mktemp -d)"
trap 'rm -rf "${TMP}"' EXIT

PASSED=0
FAILED=0

ok() {
    printf 'ok    %s\n' "$1"
    PASSED=$((PASSED + 1))
}

no() {
    printf 'FAIL  %s\n' "$1"
    shift
    for l in "$@"; do printf '      %s\n' "${l}"; done
    FAILED=$((FAILED + 1))
}

# Where each image is published, per resolve-image-target.sh.
target() {
    IMAGE="$1" OWNER=nginx "${DIR}/resolve-image-target.sh" 2>&1 | sed -n "s/^target=//p"
}

check_target() {
    local got
    got="$(target "$1")"
    [ "${got}" = "$2" ] && ok "$1 publishes to $2" ||
        no "$1 publishes to the expected repository" "got:      ${got}" "expected: $2"
}

check_target ngf "ghcr.io/nginx/nginx-gateway-fabric"
check_target nginx "ghcr.io/nginx/nginx-gateway-fabric/nginx"
check_target operator "ghcr.io/nginx/nginx-gateway-fabric/operator"
check_target plus "docker-mgmt.nginx.com/nginx-gateway-fabric/nginx-plus"
check_target plus-nap-waf "docker-mgmt.nginx.com/nginx-gateway-fabric/nginx-plus-f5waf"

# An unknown image must not resolve to a plausible-looking repository.
if IMAGE=nginx-plus OWNER=nginx "${DIR}/resolve-image-target.sh" >/dev/null 2>&1; then
    no "an unrecognised image is rejected rather than passed through"
else
    ok "an unrecognised image is rejected rather than passed through"
fi

# An incomplete release must not be publishable.
dist="${TMP}/dist"
mkdir -p "${dist}"
for f in \
    nginx-gateway-fabric_1.0.0_linux_amd64.tar.gz \
    nginx-gateway-fabric_1.0.0_linux_arm64.tar.gz \
    nginx-gateway-fabric_1.0.0_linux_amd64.tar.gz.spdx.json \
    nginx-gateway-fabric_1.0.0_linux_arm64.tar.gz.spdx.json \
    nginx-gateway-fabric_1.0.0_checksums.txt \
    nginx-gateway-fabric_1.0.0_checksums.txt.sig.bundle; do
    : >"${dist}/${f}"
done
# Binaries and build metadata live here too and are not release assets.
mkdir -p "${dist}/gateway_linux_amd64_v1"
: >"${dist}/gateway_linux_amd64_v1/gateway"
: >"${dist}/metadata.json"

assets="$(DIST_DIR="${dist}" "${DIR}/collect-release-assets.sh" 2>&1)"
if [ "$(printf '%s\n' "${assets}" | grep -c .)" = "6" ] &&
    ! grep -Fq "metadata.json" <<<"${assets}"; then
    ok "a complete build yields exactly the six release assets"
else
    no "a complete build yields exactly the six release assets" "${assets}"
fi

rm "${dist}"/*.sig.bundle
if DIST_DIR="${dist}" "${DIR}/collect-release-assets.sh" >/dev/null 2>&1; then
    no "a build with no signature cannot be published"
else
    ok "a build with no signature cannot be published"
fi

# A build stamped with the wrong version must not pass.
assert_version() {
    EXPECT_VERSION="$1" DIST_DIR="${dist}" "${DIR}/assert-binary-version.sh" >/dev/null 2>&1
}

printf '{"project_name":"nginx-gateway-fabric","version":"2.0.3","tag":"v2.0.3"}\n' >"${dist}/metadata.json"

if assert_version 2.0.3; then
    ok "a build stamped with the expected version passes"
else
    no "a build stamped with the expected version passes"
fi

if assert_version v2.0.3; then
    ok "a leading v on the expected version is ignored"
else
    no "a leading v on the expected version is ignored"
fi

if assert_version edge; then
    no "a release build stamped edge is rejected"
else
    ok "a release build stamped edge is rejected"
fi

# The stamp is compared as-is: a grown `v` is wrong even when the number is right.
printf '{"project_name":"nginx-gateway-fabric","version":"v2.0.3","tag":"v2.0.3"}\n' >"${dist}/metadata.json"

if assert_version 2.0.3; then
    no "a build stamped with a leading v is rejected"
else
    ok "a build stamped with a leading v is rejected"
fi

printf '{"project_name":"nginx-gateway-fabric","version":"2.0.3","tag":"v2.0.3"}\n' >"${dist}/metadata.json"

rm "${dist}/gateway_linux_amd64_v1/gateway"
if assert_version 2.0.3; then
    no "a build that produced no binaries is rejected"
else
    ok "a build that produced no binaries is rejected"
fi

# A release build reporting telemetry anywhere but production must not pass.
# Fake binaries: the endpoint is stamped through -ldflags -X, so it sits in the
# binary as a plain string among other bytes.
PROD_ENDPOINT="oss.edge.df.f5.com:443"
DEV_ENDPOINT="oss-dev.edge.df.f5.com:443"
tdist="${TMP}/telemetry-dist"

fake_binary() {
    mkdir -p "${tdist}/$1"
    printf '\177ELF\0junk\0%s\0more junk\0' "$2" >"${tdist}/$1/gateway"
}

assert_endpoint() {
    EXPECT_TELEMETRY_ENDPOINT="$1" DIST_DIR="${tdist}" "${DIR}/assert-telemetry-endpoint.sh" >/dev/null 2>&1
}

fake_binary gateway_linux_amd64_v1 "${PROD_ENDPOINT}"
fake_binary gateway_linux_arm64_v8.0 "${PROD_ENDPOINT}"

if assert_endpoint "${PROD_ENDPOINT}"; then
    ok "a build reporting to the production endpoint passes"
else
    no "a build reporting to the production endpoint passes"
fi

# The regression this check exists for: prep stamped the dev endpoint.
fake_binary gateway_linux_amd64_v1 "${DEV_ENDPOINT}"
fake_binary gateway_linux_arm64_v8.0 "${DEV_ENDPOINT}"

if assert_endpoint "${PROD_ENDPOINT}"; then
    no "a build reporting to the dev endpoint is rejected"
else
    ok "a build reporting to the dev endpoint is rejected"
fi

# Every binary is checked, not just the first one found.
fake_binary gateway_linux_amd64_v1 "${PROD_ENDPOINT}"

if assert_endpoint "${PROD_ENDPOINT}"; then
    no "one binary with the wrong endpoint fails the build"
else
    ok "one binary with the wrong endpoint fails the build"
fi

# An empty TELEMETRY_ENDPOINT builds a binary that only logs its telemetry.
fake_binary gateway_linux_amd64_v1 ""
fake_binary gateway_linux_arm64_v8.0 ""

if assert_endpoint "${PROD_ENDPOINT}"; then
    no "a build with no telemetry endpoint is rejected"
else
    ok "a build with no telemetry endpoint is rejected"
fi

rm -rf "${tdist}"
mkdir -p "${tdist}"
if assert_endpoint "${PROD_ENDPOINT}"; then
    no "a telemetry check with no binaries is rejected"
else
    ok "a telemetry check with no binaries is rejected"
fi

fake_binary gateway_linux_amd64_v1 "${PROD_ENDPOINT}"
EXPECT_TELEMETRY_ENDPOINT="" DIST_DIR="${tdist}" "${DIR}/assert-telemetry-endpoint.sh" >/dev/null 2>&1
rc=$?
if [ "${rc}" -eq 2 ]; then
    ok "a telemetry check with no expected endpoint is a usage error"
else
    no "a telemetry check with no expected endpoint is a usage error" "exit status: ${rc}, expected 2"
fi

printf '\n%s passed, %s failed\n' "${PASSED}" "${FAILED}"
[ "${FAILED}" -eq 0 ]
