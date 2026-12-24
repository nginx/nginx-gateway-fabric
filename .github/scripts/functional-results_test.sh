#!/usr/bin/env bash
# Tests for functional-results.sh, against a stubbed gh. Exit status: 0 all
# passed, 1 any failed.

set -uo pipefail

DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SCRIPT="${DIR}/functional-results.sh"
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

# gh slices the fixture by per_page and page, then runs the --jq filter, as gh does.
GH_LOG="${TMP}/gh.log"
cat >"${TMP}/gh" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"${GH_LOG}"
[ -n "${GH_FAIL:-}" ] && { echo "gh: HTTP 502: Bad Gateway" >&2; exit 1; }
endpoint=""
filter=""
while [ $# -gt 0 ]; do
    case "$1" in
    --jq) filter="$2"; shift 2 ;;
    repos/*) endpoint="$1"; shift ;;
    *) shift ;;
    esac
done
page="$(sed -n 's/.*[?&]page=\([0-9]*\).*/\1/p' <<<"${endpoint}")"
per_page="$(sed -n 's/.*[?&]per_page=\([0-9]*\).*/\1/p' <<<"${endpoint}")"
page="${page:-1}"
per_page="${per_page:-100}"
# GH_FAIL_TIMES=n fails the first n matching calls (all calls, or only GH_FAIL_PAGE).
if [ -n "${GH_FAIL_TIMES:-}" ] && { [ -z "${GH_FAIL_PAGE:-}" ] || [ "${page}" = "${GH_FAIL_PAGE}" ]; }; then
    calls=$(($(cat "${GH_CALLS}" 2>/dev/null || echo 0) + 1))
    echo "${calls}" >"${GH_CALLS}"
    [ "${calls}" -le "${GH_FAIL_TIMES}" ] && { echo "gh: HTTP 502: Bad Gateway" >&2; exit 1; }
fi
start=$(( (page - 1) * per_page ))
end=$(( start + per_page ))
jq --argjson s "${start}" --argjson e "${end}" '{jobs: .jobs[$s:$e]}' <"${GH_JOBS}" | jq -r "${filter}"
STUB
chmod +x "${TMP}/gh"

run() {
    env GH="${TMP}/gh" GH_LOG="${GH_LOG}" GH_CALLS="${TMP}/gh.calls" RETRY_SLEEP=0 \
        REPO=example-org/the-mirror RUN_ID=42 "$@" "${SCRIPT}"
}

cat >"${TMP}/jobs.json" <<'EOF'
{"jobs":[
 {"name":"Checks and variables","status":"completed","conclusion":"success"},
 {"name":"Functional tests (nginx, , v1.32.0) / Run Tests","status":"completed","conclusion":"success"},
 {"name":"Functional tests (plus, ubi, v1.35.0) / Run Tests","status":"completed","conclusion":"failure"},
 {"name":"Functional tests (plus-waf, , v1.32.0) / Run Tests","status":"completed","conclusion":"cancelled"},
 {"name":"Functional tests (nginx, ubi, v1.35.0) / Run Tests","status":"in_progress","conclusion":null},
 {"name":"Conformance tests (nginx, , v1.32.0) / Run Tests","status":"completed","conclusion":"failure"},
 {"name":"Functional tests summary","status":"completed","conclusion":"failure"}
]}
EOF

: >"${GH_LOG}"
out="$(run GH_JOBS="${TMP}/jobs.json" 2>/dev/null)"
rc=$?
if [ "${rc}" -eq 0 ]; then ok "a run with functional legs lists them"; else no "a run with functional legs lists them" "rc ${rc}"; fi

state_of() { awk -F'\t' -v n="$1" '$2 == n { print $1 }' <<<"${out}"; }
expect() {
    local desc="$1" name="$2" want="$3" got
    got="$(state_of "${name}")"
    if [ "${got}" = "${want}" ]; then ok "${desc}"; else no "${desc}" "want ${want}, got '${got}'" "${out}"; fi
}
expect "success is passed" "Functional tests (nginx, , v1.32.0) / Run Tests" passed
expect "failure is failed" "Functional tests (plus, ubi, v1.35.0) / Run Tests" failed
expect "cancelled is failed, not passed" "Functional tests (plus-waf, , v1.32.0) / Run Tests" failed
expect "a leg still in progress is running" "Functional tests (nginx, ubi, v1.35.0) / Run Tests" running

n="$(grep -c . <<<"${out}")"
if [ "${n}" = "4" ]; then ok "only functional legs are listed, not conformance or look-alike names"; else
    no "only functional legs are listed, not conformance or look-alike names" "${out}"
fi
if grep -q "actions/runs/42/jobs?filter=latest" "${GH_LOG}" && grep -q "page=1" "${GH_LOG}"; then
    ok "the latest attempt's jobs are read by page"
else
    no "the latest attempt's jobs are read by page" "$(cat "${GH_LOG}")"
fi
if grep -q "per_page=20" "${GH_LOG}"; then ok "jobs are read 20 per page by default"; else
    no "jobs are read 20 per page by default" "$(cat "${GH_LOG}")"
fi

# Multi-page traversal across 7 jobs with per_page=3 reads pages 1, 2 and 3.
: >"${GH_LOG}"
paged="$(run GH_JOBS="${TMP}/jobs.json" JOBS_PER_PAGE=3 2>/dev/null)"
if [ "${paged}" = "${out}" ] && grep -q "page=1" "${GH_LOG}" && grep -q "page=2" "${GH_LOG}" && grep -q "page=3" "${GH_LOG}"; then
    ok "multiple pages are combined into the full leg list"
else
    no "multiple pages are combined into the full leg list" "${paged}" "$(cat "${GH_LOG}")"
fi

# A 502 on page 2 retries only page 2 without re-fetching page 1.
: >"${GH_LOG}"
rm -f "${TMP}/gh.calls"
p2_err="${TMP}/p2.err"
p2_out="$(run GH_JOBS="${TMP}/jobs.json" JOBS_PER_PAGE=3 GH_FAIL_PAGE=2 GH_FAIL_TIMES=2 2>"${p2_err}")"
rc=$?
p1_calls="$(grep -c "page=1" "${GH_LOG}")"
p2_calls="$(grep -c "page=2" "${GH_LOG}")"
if [ "${rc}" -eq 0 ] && [ "${p2_out}" = "${out}" ] && [ ! -s "${p2_err}" ] &&
    [ "${p1_calls}" = "1" ] && [ "${p2_calls}" = "3" ]; then
    ok "a 502 on page 2 retries only page 2 without re-fetching page 1"
else
    no "a 502 on page 2 retries only page 2 without re-fetching page 1" \
        "rc ${rc} p1=${p1_calls} p2=${p2_calls}" "$(cat "${GH_LOG}")"
fi

# Exact page boundary (7 jobs with per_page=7) stops cleanly on the empty next page.
: >"${GH_LOG}"
exact="$(run GH_JOBS="${TMP}/jobs.json" JOBS_PER_PAGE=7 2>/dev/null)"
if [ "${exact}" = "${out}" ] && grep -q "per_page=7" "${GH_LOG}" && grep -q "page=2" "${GH_LOG}"; then
    ok "JOBS_PER_PAGE sets the page size and stops cleanly on an exact page boundary"
else
    no "JOBS_PER_PAGE sets the page size and stops cleanly on an exact page boundary" "$(cat "${GH_LOG}")"
fi

run GH_JOBS="${TMP}/jobs.json" JOBS_PER_PAGE=101 >/dev/null 2>&1
rc=$?
if [ "${rc}" -eq 2 ]; then ok "a page size over 100 is a usage error"; else no "a page size over 100 is a usage error" "rc ${rc}"; fi

printf '{"jobs":[{"name":"Checks and variables","status":"completed","conclusion":"success"}]}\n' >"${TMP}/none.json"
err="$(run GH_JOBS="${TMP}/none.json" 2>&1 >/dev/null)"
rc=$?
if [ "${rc}" -eq 1 ] && grep -q "no jobs named" <<<"${err}"; then
    ok "a run with no functional legs is an error, never all-passed"
else
    no "a run with no functional legs is an error, never all-passed" "rc ${rc}: ${err}"
fi

# The jobs listing of a large run intermittently returns 502; it is retried.
: >"${GH_LOG}"
rm -f "${TMP}/gh.calls"
retried_err="${TMP}/retried.err"
retried="$(run GH_JOBS="${TMP}/jobs.json" GH_FAIL_TIMES=2 2>"${retried_err}")"
rc=$?
if [ "${rc}" -eq 0 ] && [ "${retried}" = "${out}" ] && [ ! -s "${retried_err}" ]; then
    ok "two failed listings then a good one: the legs are listed, nothing on stderr"
else
    no "two failed listings then a good one: the legs are listed, nothing on stderr" \
        "rc ${rc}" "${retried}" "stderr: $(cat "${retried_err}")"
fi
n="$(grep -c . "${GH_LOG}")"
if [ "${n}" = "3" ]; then ok "a listing that succeeds on the third attempt is tried three times"; else
    no "a listing that succeeds on the third attempt is tried three times" "${n} calls"
fi

: >"${GH_LOG}"
err="$(run GH_JOBS="${TMP}/jobs.json" GH_FAIL=1 2>&1 >/dev/null)"
rc=$?
if [ "${rc}" -eq 1 ] && grep -q "could not list the jobs of run 42 in example-org/the-mirror" <<<"${err}"; then
    ok "an API failure that outlasts the retries is an error"
else
    no "an API failure that outlasts the retries is an error" "rc ${rc}: ${err}"
fi
n="$(grep -c . "${GH_LOG}")"
if [ "${n}" = "5" ]; then ok "a failing listing is tried five times"; else
    no "a failing listing is tried five times" "${n} calls"
fi

run GH_JOBS="${TMP}/jobs.json" RUN_ID=abc >/dev/null 2>&1
rc=$?
if [ "${rc}" -eq 2 ]; then ok "a non-numeric run ID is a usage error"; else no "a non-numeric run ID is a usage error" "rc ${rc}"; fi

# The prefix is matched against the job name in release-prep.yml; a rename of
# either must fail here rather than leave promote finding no legs.
prefix="$(sed -n 's/^FUNCTIONAL_JOB_PREFIX="\(.*\)"$/\1/p' "${SCRIPT}")"
prep_name="$(awk '/^  functional-tests:$/ { f = 1; next } f && /^    name:/ { sub(/^    name: */, ""); print; exit }' \
    "${DIR}/../workflows/release-prep.yml")"
if [ -n "${prefix}" ] && [ "${prefix}" = "${prep_name}" ]; then
    ok "the prefix matches the functional-tests job name in release-prep.yml"
else
    no "the prefix matches the functional-tests job name in release-prep.yml" "script '${prefix}', release-prep.yml '${prep_name}'"
fi

printf '\npassed=%d failed=%d\n' "${PASSED}" "${FAILED}"
[ "${FAILED}" -eq 0 ]
