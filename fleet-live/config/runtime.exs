import Config

# Runtime configuration, read at boot for every environment (including releases).

config :fleet_live,
  site: System.get_env("FLEET_SITE", "lab")

# NATS: the Fleet Lab's broker. ingest-bridge publishes here; this app only subscribes.
nats = URI.parse(System.get_env("NATS_URL", "nats://127.0.0.1:4222"))
config :fleet_live, :nats, %{host: nats.host, port: nats.port}

if System.get_env("PHX_SERVER") do
  config :fleet_live, FleetLiveWeb.Endpoint, server: true
end

config :fleet_live, FleetLiveWeb.Endpoint,
  http: [port: String.to_integer(System.get_env("PORT", "4000"))]

if config_env() == :prod do
  database_url =
    System.get_env("DATABASE_URL") ||
      raise """
      environment variable DATABASE_URL is missing.
      For example: ecto://USER:PASS@HOST/DATABASE
      """

  config :fleet_live, FleetLive.Repo,
    url: database_url,
    pool_size: String.to_integer(System.get_env("POOL_SIZE") || "10"),
    socket_options: []

  secret_key_base =
    System.get_env("SECRET_KEY_BASE") ||
      raise """
      environment variable SECRET_KEY_BASE is missing.
      You can generate one by calling: mix phx.gen.secret
      """

  host = System.get_env("PHX_HOST") || "example.com"

  config :fleet_live, FleetLiveWeb.Endpoint,
    url: [host: host, port: 443, scheme: "https"],
    check_origin: ["//#{host}"],
    http: [ip: {0, 0, 0, 0}],
    secret_key_base: secret_key_base
end
