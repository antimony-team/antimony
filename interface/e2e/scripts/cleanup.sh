#!/usr/bin/env bash
#
# Stops a server left behind by an e2e run that was killed hard (e.g. Ctrl+C twice). Normally Playwright
# stops it at the end of the run. It has to run before Playwright starts, which refuses to start if the
# server port is still taken.
#
# With SB_E2E_PROVIDER=containerlab, it also removes the containers and management networks of the labs such a
# run left behind. Their names start with the name the fixtures give topologies, topology-<8 hex digits>-.

docker rm --force antimony-e2e-backend >/dev/null 2>&1 || true
pkill -f "e2e/.tmp/backend/antimony-server" >/dev/null 2>&1 || true

if [[ "${SB_E2E_PROVIDER:-dummy}" == containerlab ]] && sudo -n true 2>/dev/null; then
  sudo -n pkill -f "e2e/.tmp/backend/antimony-server" >/dev/null 2>&1 || true

  lab_pattern='^topology-[0-9a-f]{8}-[0-9a-f]+$'

  # containerlab labels the containers of a lab with its name
  labs="$(sudo -n docker ps --all --filter label=containerlab --format '{{.Label "containerlab"}}' |
    grep -E "$lab_pattern" | sort -u)"
  for lab in $labs; do
    echo "Removing the lab $lab left by an earlier run"
    sudo -n docker ps --all --quiet --filter "label=containerlab=$lab" | xargs -r sudo -n docker rm --force >/dev/null 2>&1 || true
  done

  # Docker only removes a network once no container uses it
  for network in $(sudo -n docker network ls --format '{{.Name}}' | grep -E "$lab_pattern"); do
    sudo -n docker network rm "$network" >/dev/null 2>&1 || true
  done
fi
