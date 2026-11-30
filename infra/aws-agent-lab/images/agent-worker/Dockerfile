# agent-worker: ONE combined worker image carrying both agent runtimes
# (user decision, 2026-11-30). The job class selects which runtime the
# container starts via AGENT_RUNTIME (see entrypoint.sh):
#   AGENT_RUNTIME=zephyr    -> /usr/local/bin/zephyr supervise (default)
#   AGENT_RUNTIME=opencode  -> /usr/local/bin/opencode <args>
#
# Built FROM the published Zephyr image so the worker inherits its full
# runtime (bundled Python, browser, env). The OpenCode CLI binary is
# added from the official GitHub release.
#
# Arch note: ghcr.io/yansigit/zephyr is currently amd64-only, so this
# image is amd64 until Zephyr publishes an arm64 variant. The OpenCode
# asset is selected by TARGETARCH, so the same Dockerfile builds arm64
# unchanged once the base image does.
FROM ghcr.io/yansigit/zephyr:0.11.0

ARG OPENCODE_VERSION=v1.19.6

# OpenCode release assets use x64/arm64 naming (not Docker's
# amd64/arm64), so map the machine arch explicitly.
RUN case "$(uname -m)" in \
      x86_64) A=x64 ;; \
      aarch64) A=arm64 ;; \
      *) echo "unsupported arch: $(uname -m)" >&2; exit 1 ;; \
    esac \
 && URL="https://github.com/sst/opencode/releases/download/${OPENCODE_VERSION}/opencode-linux-${A}.tar.gz" \
 && { curl -fsSL -o /tmp/opencode.tar.gz "$URL" \
      || wget -q -O /tmp/opencode.tar.gz "$URL" \
      || python3 -c "import urllib.request,sys; urllib.request.urlretrieve(sys.argv[1], '/tmp/opencode.tar.gz')" "$URL"; } \
 && tar -xzf /tmp/opencode.tar.gz -C /tmp \
 && install -m 0755 /tmp/opencode /usr/local/bin/opencode \
 && rm -f /tmp/opencode.tar.gz \
 && /usr/local/bin/opencode --version

COPY entrypoint.sh /usr/local/bin/agent-entrypoint
RUN chmod 0755 /usr/local/bin/agent-entrypoint

ENV AGENT_RUNTIME=zephyr
ENTRYPOINT ["/usr/local/bin/agent-entrypoint"]
CMD ["supervise"]
