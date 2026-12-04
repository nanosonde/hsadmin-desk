#!/bin/sh
# Starts headscale and hsadmin-desk for scripts/browser-check.sh (in-container).
set -e
mkdir -p /tmp/hs
cp /stack/headscale.yaml /tmp/hs/config.yaml
cp /stack/derp.yaml /tmp/hs/derp.yaml
hs="/headscale -c /tmp/hs/config.yaml"
$hs serve > /out/headscale.log 2>&1 &
for _ in $(seq 1 100); do [ -S /tmp/hs/headscale.sock ] && break; sleep 0.1; done
$hs users create anna >/dev/null
# A 10-day key, so the UI shows its expiry warning. Only this container sees it.
HSADMIN_DESK_API_KEY=$($hs apikeys create --expiration 10d)
export HSADMIN_DESK_API_KEY
$hs debug create-node --name laptop --user anna --key hskey-authreq-browsertest0000000000001 >/dev/null
$hs auth register --auth-id hskey-authreq-browsertest0000000000001 --user anna >/dev/null
/hsd -no-browser -config-dir /tmp/c > /out/hsd.log 2>&1 &
for _ in $(seq 1 50); do grep -q 'Sign-in link' /out/hsd.log 2>/dev/null && break; sleep 0.1; done
sed -n 's/^Sign-in link.*: //p' /out/hsd.log > /out/launch.url
echo "stack ready"
exec sleep infinity
