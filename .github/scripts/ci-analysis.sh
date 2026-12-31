#!/usr/bin/env bash
# ci-analysis.sh
#
# Functional-test results of ci.yml runs, for flake analysis. Makes read-only gh calls.
#
# Usage:
#   ci-analysis.sh collect <outdir> [limit=100] [created, e.g. 2026-12-02T22:10:38Z..2026-12-09T11:10:00Z]
#       Queries the API. ci-analysis.yml runs this daily and uploads <outdir> as the ci-analysis-<day> artifact.
#   ci-analysis.sh fetch <outdir> <since> <until>
#       Merges the ci-analysis-<day> artifacts for <since>..<until> (UTC, e.g. 2026-12-09T22:10:38Z),
#       collects days without an artifact from the API, and keeps only the runs created in the window.
#
# Writes to <outdir>, then prints the window, run conclusions, failed/total per job and the failing specs:
#   runs.json, runs.tsv  run_id, conclusion, event, branch, created_at
#   jobs.tsv             run_id, job_id, attempt, conclusion, job name (completed functional jobs, all attempts)
#   fails.tsv            run_id, job_id, attempt, job name, failing spec (one row per spec)
#   errors.txt           API calls that failed 3 times, and run lists cut off by the limit
#   sources.txt          fetch only: day, then "artifact of run <id>" or "collected"
#
# Reads from the environment:
#   REPO         owner/name. Default: nginx/nginx-gateway-fabric.
#   RETRY_SLEEP  seconds between the 3 attempts of an API call. Default: 3.
#
# Exit status: 0 done, 1 gh missing or failed, 2 bad invocation.

set -euo pipefail

REPO="${REPO:-nginx/nginx-gateway-fabric}"
RETRY_SLEEP="${RETRY_SLEEP:-3}"

usage() {
    sed -n '6,11p' "$0" >&2
    exit 2
}

# gh api sometimes returns HTTP 502; a dropped call would silently lose a run's jobs.
retry() {
    local o
    for _ in 1 2 3; do
        o=$("$@" 2>/dev/null) && {
            printf '%s' "${o}"
            return 0
        }
        sleep "${RETRY_SLEEP}"
    done
    return 1
}

runs_tsv() {
    jq -r '.[]|[.databaseId,.conclusion,.event,.headBranch,.createdAt]|@tsv' runs.json >runs.tsv
}

collect() {
    local out="$1" limit="${2:-100}" created="${3:-}"
    mkdir -p "${out}"
    (
        cd "${out}"
        : >errors.txt
        gh run list -R "${REPO}" --workflow ci.yml --limit "${limit}" ${created:+--created "${created}"} \
            --json databaseId,createdAt,conclusion,headBranch,event,url >runs.json
        runs_tsv
        if [ "$(wc -l <runs.tsv)" -ge "${limit}" ]; then
            echo "run list ${created:+for ${created} }hit the limit of ${limit}: older runs are missing" >>errors.txt
        fi

        local jobq='.jobs[]|select(.name|test("Functional tests \\("))|select(.status=="completed")
          |[.run_id,.id,.run_attempt,.conclusion,.name]|@tsv'
        cut -f1 runs.tsv | while read -r id; do
            if o=$(retry gh api "repos/${REPO}/actions/runs/${id}/jobs?filter=all&per_page=100" \
                --paginate -q "${jobq}"); then
                if [ -n "${o}" ]; then printf '%s\n' "${o}"; fi
            else echo "jobs of run ${id}: gh api failed 3 times" >>errors.txt; fi
        done | sort -u >jobs.tsv

        # Spec names: Ginkgo [FAIL] summary lines, else the ##[error] annotations ginkgo-summary.sh emits.
        awk -F'\t' '$4=="failure"' jobs.tsv | while IFS=$'\t' read -r run job att _ name; do
            if ! log=$(retry gh api --allow-escape-sequences "repos/${REPO}/actions/jobs/${job}/logs"); then
                echo "log of job ${job}: gh api failed 3 times" >>errors.txt
                specs="LOG-UNAVAILABLE"
            else
                log=$(printf '%s\n' "${log}" | sed -E $'s/\x1b\\[[0-9;]*m//g; s/\r//g' | sed -E 's/^[^ ]+Z ?//')
                specs=$(printf '%s\n' "${log}" | grep -E '^[[:space:]]*\[(FAIL|PANICKED|TIMEDOUT|INTERRUPTED)\]' |
                    sed -E 's/^[[:space:]]*\[[A-Z]+\] //; s/ \[functional[^]]*\]$//' || true)
                if [ -z "${specs}" ]; then
                    specs=$(printf '%s\n' "${log}" | grep -E '^##\[error\]' | grep -v 'Process completed' |
                        sed -E 's/^##\[error\]//; s/: (Timed out|Expected|expected).*//' || true)
                fi
                specs="${specs:-NO-SPEC-FAIL}"
            fi
            printf '%s\n' "${specs}" | while IFS= read -r s; do
                printf '%s\t%s\t%s\t%s\t%s\n' "${run}" "${job}" "${att}" "${name}" "${s}"
            done
        done >fails.tsv
    )
}

fetch() {
    local out="$1" since="$2" until="$3" day id f
    local iso='^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$'
    [[ ${since} =~ ${iso} && ${until} =~ ${iso} && ! ${since} > ${until} ]] || {
        echo "since and until must be UTC like 2026-12-09T22:10:38Z, since first" >&2
        exit 2
    }
    tmp="$(mktemp -d)"
    trap 'rm -rf "${tmp}"' EXIT
    mkdir -p "${out}"
    : >"${out}/sources.txt"

    day="${since%%T*}"
    while [[ ! ${day} > ${until%%T*} ]]; do
        id=$(gh api "repos/${REPO}/actions/artifacts?name=ci-analysis-${day}" \
            -q '[.artifacts[]|select(.expired|not)][0].workflow_run.id // empty' 2>/dev/null || true)
        if [ -n "${id}" ] && gh run download "${id}" -R "${REPO}" -n "ci-analysis-${day}" -D "${tmp}/${day}" \
            >/dev/null 2>&1; then
            printf '%s\tartifact of run %s\n' "${day}" "${id}" >>"${out}/sources.txt"
        else
            echo "${day}: no ci-analysis artifact, collecting from the API" >&2
            rm -rf "${tmp:?}/${day}"
            collect "${tmp}/${day}" 1000 "${day}T00:00:00Z..${day}T23:59:59Z"
            printf '%s\tcollected\n' "${day}" >>"${out}/sources.txt"
        fi
        day=$(jq -nr --arg d "${day}" '$d+"T00:00:00Z"|fromdate+86400|strftime("%Y-%m-%d")')
    done

    jq -s --arg s "${since}" --arg u "${until}" \
        'add|map(select(.createdAt>=$s and .createdAt<=$u))|unique_by(.databaseId)|sort_by(.createdAt)|reverse' \
        "${tmp}"/*/runs.json >"${out}/runs.json"
    (cd "${out}" && runs_tsv)
    for f in jobs fails; do
        awk -F'\t' 'FNR==NR{keep[$1]; next} $1 in keep' "${out}/runs.tsv" "${tmp}"/*/"${f}.tsv" |
            sort >"${out}/${f}.tsv"
    done
    cat "${tmp}"/*/errors.txt >"${out}/errors.txt"
}

summary() {
    cd "$1"
    echo "== window: $(cut -f5 runs.tsv | sort | sed -n '1p;$p' | paste -sd' ' - | sed 's/ / .. /')"
    echo "== runs: $(wc -l <runs.tsv), by conclusion:"
    cut -f2 runs.tsv | sort | uniq -c | sed 's/ $/ (none)/'
    echo "== functional jobs (all attempts): $(wc -l <jobs.tsv), failed/total per job:"
    awk -F'\t' '{t[$5]++; if($4=="failure")f[$5]++}
      END{for(k in t) printf "%d/%d\t%.1f%%\t%s\n", f[k], t[k], 100*f[k]/t[k], k}' jobs.tsv | sort -t$'\t' -k3
    echo "== failing specs ($(wc -l <fails.tsv) rows):"
    cut -f5 fails.tsv | sed -E 's/ when .*| \[(It|BeforeAll|BeforeEach)\].*| nginx directives.*//' |
        sort | uniq -c | sort -rn
    if [ -s errors.txt ]; then
        echo "== gaps:"
        cat errors.txt
    fi
}

case "${1:-}:$#" in
collect:[234] | fetch:4) ;;
*) usage ;;
esac
if ! command -v jq >/dev/null || ! command -v gh >/dev/null; then
    echo "need jq and gh" >&2
    exit 1
fi
gh auth status >/dev/null 2>&1 || {
    echo "gh is not authenticated" >&2
    exit 1
}
tmp=""
"$1" "${@:2}"
summary "$2"
