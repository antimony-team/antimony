#!/usr/bin/env bash
#
# Stops a server left behind by an e2e run that was killed hard (e.g. Ctrl+C twice). Normally Playwright
# stops it at the end of the run. It has to run before Playwright starts, which refuses to start if the
# server port is still taken.
#
# With SB_E2E_PROVIDER=containerlab, it also removes the containers and management networks of the labs such a
# run left behind. Every lab has a management network named like the lab, sb-<12 hex digits>, which the labs of
# the e2e backend take from the range in e2e/backend/config.yml. The labs of the development backend stay.

docker rm --force antimony-e2e-backend >/dev/null 2>&1 || true
pkill -f "e2e/.tmp/backend/antimony-server" >/dev/null 2>&1 || true

if [[ "${SB_E2E_PROVIDER:-dummy}" == containerlab ]] && sudo -n true 2>/dev/null; then
  sudo -n pkill -f "e2e/.tmp/backend/antimony-server" >/dev/null 2>&1 || true

  # The IPv4 range of e2e/backend/config.yml
  e2e_range='10.201.'

  for lab in $(sudo -n docker network ls --format '{{.Name}}' | grep -E '^sb-[0-9a-f]{12}$'); do
    subnets="$(sudo -n docker network inspect --format '{{range .IPAM.Config}}{{.Subnet}} {{end}}' "$lab" 2>/dev/null)"
    if [[ " $subnets" != *" $e2e_range"* ]]; then
      continue
    fi

    echo "Removing the lab $lab left by an earlier run"
    # containerlab labels the containers of a lab with its name
    sudo -n docker ps --all --quiet --filter "label=containerlab=$lab" | xargs -r sudo -n docker rm --force >/dev/null 2>&1 || true
    # Docker only removes a network once no container uses it
    sudo -n docker network rm "$lab" >/dev/null 2>&1 || true
  done
fi
