#!/bin/sh
set -eu
# The upstream localhost certificate has no DNS subject alternative names.
# Only the public certificate is shared with the isolated GoAM RP.
openssl req -x509 -newkey rsa:2048 -nodes -days 365 -subj /CN=goam.localhost \
  -addext 'subjectAltName=DNS:goam.localhost,DNS:rp.goam.localhost,DNS:provider.goam.localhost,DNS:localhost' \
  -keyout /etc/ssl/private/nginx-selfsigned.key -out /etc/ssl/certs/nginx-selfsigned.crt
cp /etc/ssl/certs/nginx-selfsigned.crt /suite-tls/goam.crt
