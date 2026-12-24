#!/usr/bin/env bash
# Tests for ci-analysis.sh, against a stubbed gh. Exit status: 0 all passed, 1 any failed.

set -uo pipefail

DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SCRIPT="${DIR}/ci-analysis.sh"
TMP="$(mktemp -d)"
trap 'rm -rf "${TMP}"' EXIT
FIX="${TMP}/fix"
mkdir -p "${FIX}/bin" "${FIX}/artifact/ci-analysis-2026-12-01"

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
check() {
    if [ "$2" = "$3" ]; then ok "$1"; else no "$1" "got:      $2" "expected: $3"; fi
}

# gh serves fixtures from FIX and applies -q filters with jq, as gh does.
cat >"${FIX}/bin/gh" <<'STUB'
#!/usr/bin/env bash
filter=""
for ((i = 1; i <= $#; i++)); do [ "${!i}" = "-q" ] && { j=$((i + 1)); filter="${!j}"; }; done
a="$*"
case "${a}" in
"auth status") ;;
*actions/artifacts\?name=*)
    f="${a##*ci-analysis-}"
    f="${FIX}/artifacts-${f%% *}.json"
    [ -f "${f}" ] || f=/dev/null
    { cat "${f}"; [ -s "${f}" ] || echo '{"artifacts":[]}'; } | jq -r "${filter}" ;;
"run download "*)
    name="${a#*-n }"
    mkdir -p "${a##*-D }" && cp "${FIX}/artifact/${name%% *}/"* "${a##*-D }/" ;;
"run list "*) cat "${FIX}/runs.json" ;;
*/jobs\?filter=*)
    id="${a#*runs/}"
    jq -r "${filter}" <"${FIX}/jobs-${id%%/*}.json" ;;
*/logs)
    job="${a%/logs}"
    cat "${FIX}/log-${job##*/}.txt" ;;
*) echo "unexpected gh ${a}" >&2; exit 1 ;;
esac
STUB
chmod +x "${FIX}/bin/gh"

run() {
    env PATH="${FIX}/bin:${PATH}" FIX="${FIX}" RETRY_SLEEP=0 REPO=example/repo "${SCRIPT}" "$@"
}

# 2026-12-01 comes from an artifact; run 1 is before the window and must be dropped with its jobs.
A="${FIX}/artifact/ci-analysis-2026-12-01"
printf '%s\n' '[{"databaseId":2,"createdAt":"2026-12-01T12:00:00Z","conclusion":"failure","headBranch":"main",
 "event":"push","url":"u2"},{"databaseId":1,"createdAt":"2026-12-01T01:00:00Z","conclusion":"failure",
 "headBranch":"main","event":"push","url":"u1"}]' >"${A}/runs.json"
row() { (IFS=$'\t' && echo "$*"); }
NG="Functional tests (nginx, v1) / Run Tests"
PL="Functional tests (plus, v1) / Run Tests"
{
    row 2 failure push main 2026-12-01T12:00:00Z
    row 1 failure push main 2026-12-01T01:00:00Z
} >"${A}/runs.tsv"
{
    row 1 10 1 failure "${NG}"
    row 2 20 1 failure "${NG}"
    row 2 21 1 success "${PL}"
} >"${A}/jobs.tsv"
{
    row 1 10 1 "${NG}" "Old spec"
    row 2 20 1 "${NG}" Tracing
} >"${A}/fails.tsv"
: >"${A}/errors.txt"
echo '{"artifacts":[{"expired":true,"workflow_run":{"id":8}},{"expired":false,"workflow_run":{"id":9}}]}' \
    >"${FIX}/artifacts-2026-12-01.json"

# 2026-12-02 has no artifact, so it is collected from the API.
echo '[{"databaseId":3,"createdAt":"2026-12-02T03:00:00Z","conclusion":"failure","headBranch":"renovate/x",
 "event":"pull_request","url":"u3"}]' >"${FIX}/runs.json"
echo '{"jobs":[
 {"run_id":3,"id":30,"run_attempt":1,"status":"completed","conclusion":"failure",
  "name":"Functional tests (plus, v1) / Run Tests"},
 {"run_id":3,"id":31,"run_attempt":1,"status":"in_progress","conclusion":null,
  "name":"Functional tests (nginx, v1) / Run Tests"},
 {"run_id":3,"id":32,"run_attempt":1,"status":"completed","conclusion":"failure","name":"Unit tests"}]}' \
    >"${FIX}/jobs-3.json"
printf '2026-12-02T03:10:00.1Z   [FAIL] Basic [It] works [functional, basic]\n' >"${FIX}/log-30.txt"

OUT="${TMP}/out"
summary=$(run fetch "${OUT}" 2026-12-01T06:00:00Z 2026-12-02T23:00:00Z 2>"${TMP}/stderr")
check "fetch exits 0" "$?" 0
check "runs outside the window are dropped" "$(cut -f1 "${OUT}/runs.tsv" | tr '\n' ' ')" "3 2 "
check "runs.json matches runs.tsv" "$(jq -r '.[].databaseId' "${OUT}/runs.json" | tr '\n' ' ')" "3 2 "
check "jobs of kept runs only, completed functional jobs only" "$(cut -f2 "${OUT}/jobs.tsv" | tr '\n' ' ')" "20 21 30 "
check "fails of kept runs, spec from the [FAIL] line" "$(cut -f5 "${OUT}/fails.tsv" | tr '\n' '|')" \
    "Tracing|Basic [It] works|"
check "sources name the newest unexpired artifact, then the collected day" "$(tr '\t\n' ' |' <"${OUT}/sources.txt")" \
    "2026-12-01 artifact of run 9|2026-12-02 collected|"
check "no gaps" "$(cat "${OUT}/errors.txt")" ""
check "summary lists the failed/total per job" \
    "$(grep -cF $'1/2	50.0%	Functional tests (plus' <<<"${summary}")" 1

summary=$(run collect "${TMP}/lim" 1 2026-12-02T00:00:00Z..2026-12-02T23:59:59Z)
check "collect flags a run list cut off by the limit" "$(cat "${TMP}/lim/errors.txt")" \
    "run list for 2026-12-02T00:00:00Z..2026-12-02T23:59:59Z hit the limit of 1: older runs are missing"
check "summary shows the gap" "$(grep -c '^== gaps:' <<<"${summary}")" 1

run fetch "${TMP}/bad" 2026-12-02 2026-12-03T00:00:00Z 2>/dev/null
check "fetch rejects a date without a time" "$?" 2
run fetch "${TMP}/bad" 2026-12-03T00:00:00Z 2026-12-02T00:00:00Z 2>/dev/null
check "fetch rejects since after until" "$?" 2
run bogus 2>/dev/null
check "unknown mode is a bad invocation" "$?" 2

echo "${PASSED} passed, ${FAILED} failed"
[ "${FAILED}" -eq 0 ]
