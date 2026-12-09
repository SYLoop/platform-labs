import Config

# TLS terminates at the edge (Traefik). The app does not redirect plain HTTP, so
# health probes and the ingress see the same responses.
config :logger, level: :info
