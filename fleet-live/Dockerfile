# fleet-live release image. Build context: fleet-live/.
#   docker build -t ghcr.io/syprods/fleet-live:<sha> fleet-live
ARG ELIXIR_IMAGE=hexpm/elixir:1.18.6-erlang-27.3.4.20-debian-bookworm-20261123
ARG RUNNER_IMAGE=debian:bookworm-slim

FROM ${ELIXIR_IMAGE} AS build

WORKDIR /app
ARG HTTPS_PROXY
ENV MIX_ENV=prod \
    HEX_CACERTS_PATH=/etc/ssl/certs/ca-certificates.crt

# Optional TLS interception CA (sandbox proxy only). Absent in CI, so the step is a no-op.
RUN --mount=type=secret,id=proxy_ca,required=false \
    if [ -f /run/secrets/proxy_ca ]; then \
      cp /run/secrets/proxy_ca /usr/local/share/ca-certificates/proxy-ca.crt && update-ca-certificates; \
    fi

RUN mix local.hex --force && mix local.rebar --force

COPY mix.exs mix.lock ./
RUN mix deps.get --only prod
COPY config config
RUN mix deps.compile

COPY priv priv
COPY lib lib
RUN mix assets.vendor && mix compile && mix release

FROM ${RUNNER_IMAGE}

RUN apt-get update \
 && apt-get install -y --no-install-recommends libstdc++6 libssl3 libncurses6 ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --create-home --uid 10001 app

WORKDIR /app
COPY --from=build --chown=app:app /app/_build/prod/rel/fleet_live ./

USER app
ENV PHX_SERVER=true \
    PORT=4000
EXPOSE 4000
CMD ["bin/fleet_live", "start"]
