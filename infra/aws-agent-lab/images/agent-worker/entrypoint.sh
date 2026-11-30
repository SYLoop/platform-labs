#!/bin/sh
# agent-worker runtime selector. AGENT_RUNTIME picks the runtime; any
# container args are passed through to it. With AGENT_RUNTIME=zephyr
# and no args, fall back to the Zephyr image's own default (supervise).
set -e

case "${AGENT_RUNTIME:-zephyr}" in
  opencode)
    exec /usr/local/bin/opencode "$@"
    ;;
  zephyr)
    if [ "$#" -eq 0 ]; then
      set -- supervise
    fi
    exec /usr/local/bin/zephyr "$@"
    ;;
  *)
    echo "unknown AGENT_RUNTIME: ${AGENT_RUNTIME}" >&2
    exit 64
    ;;
esac
