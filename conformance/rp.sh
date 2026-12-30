#!/bin/sh
set -eu
cd "$(dirname "$0")"

image_for() {
    kubectl --context orbstack -n goam get deployment "$1" -o jsonpath='{.spec.template.spec.containers[0].image}'
}
GOAM_RP_IMAGE="${GOAM_RP_IMAGE:-$(image_for goam)}"
GOAM_RP_UI_IMAGE="${GOAM_RP_UI_IMAGE:-$(image_for goam-authui)}"

export GOAM_RP_IMAGE GOAM_RP_UI_IMAGE

compose() {
    docker --context orbstack compose -f compose.yaml "$@"
}

# A fresh RP process reads the current test certificate and starts with empty storage.
compose up -d --build nginx rp-ui
compose build runner rp
compose up -d --no-deps --force-recreate rp
compose run --rm -T runner --rp "$@"
