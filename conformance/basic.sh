#!/bin/sh
# Run from any directory against the existing local GoAM Helm release.
set -eu
cd "$(dirname "$0")"

compose() {
    docker --context orbstack compose -f compose.yaml "$@"
}

compose up -d --build
compose build runner

# The chart seeds missing objects only. Configure the stock test realm for
# automated and interactive runs without replacing any custom endpoints.
kubectl --context orbstack -n goam exec -i goam-postgres-0 -- \
    psql -X -q -U postgres -d goiam -v ON_ERROR_STOP=1 < fixture.sql
compose run --rm -T runner "$@"
