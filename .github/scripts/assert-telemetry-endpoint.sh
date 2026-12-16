#!/usr/bin/env bash
#
# assert-telemetry-endpoint.sh
#
# Fails when a GoReleaser build did not stamp the expected product telemetry
# endpoint into every gateway binary, e.g. a release built with the dev
# endpoint, which leaves every install of it reporting nowhere useful.
#
# The endpoint is stamped through -ldflags -X main.telemetryEndpoint, so it is
# stored in the binary as a plain string and can be read back off it, unlike
# the version (see assert-binary-version.sh).
#
# Reads EXPECT_TELEMETRY_ENDPOINT (host:port) and DIST_DIR (GoReleaser output
# dir) from the environment; both required.
#
# Exit status: 0 every binary carries the endpoint, 1 one does not, or nothing
# was built, 2 bad input.

set -euo pipefail

EXPECT="${EXPECT_TELEMETRY_ENDPOINT:-}"
DIST="${DIST_DIR:-}"
BINARIES=()

die() {
    echo "error: $*" >&2
    exit 2
}

[ -n "${EXPECT}" ] || die "EXPECT_TELEMETRY_ENDPOINT is required"
[ -n "${DIST}" ] || die "DIST_DIR is required"
[ -d "${DIST}" ] || die "dist directory not found: ${DIST}"

while IFS= read -r found; do
    [ -n "${found}" ] && BINARIES+=("${found}")
done < <(find "${DIST}" -type f -name gateway | sort)

if [ "${#BINARIES[@]}" -eq 0 ]; then
    echo "FAIL: no gateway binaries found under ${DIST}."
    echo "Nothing was built, which is not the same as everything being correct."
    exit 1
fi

failed=0
for bin in "${BINARIES[@]}"; do
    if grep -aqF -- "${EXPECT}" "${bin}"; then
        echo "ok: ${bin}"
    else
        echo "FAIL: ${bin} does not report telemetry to ${EXPECT}."
        failed=1
    fi
done

if [ "${failed}" -ne 0 ]; then
    cat <<EOF

The telemetry endpoint comes from the TELEMETRY_ENDPOINT environment variable
of the GoReleaser step (see .goreleaser.yml). A release must be built with the
production endpoint.
EOF
    exit 1
fi

echo "All ${#BINARIES[@]} binary/binaries report telemetry to ${EXPECT}."
