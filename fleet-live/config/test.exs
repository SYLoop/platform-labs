import Config

# Database: DB_* environment variables, as in dev.exs. Test database is fleet_live_test.
config :fleet_live, FleetLive.Repo,
  username: System.get_env("DB_USER", "postgres"),
  password: System.get_env("DB_PASSWORD", "postgres"),
  hostname: System.get_env("DB_HOST", "localhost"),
  port: String.to_integer(System.get_env("DB_PORT", "5432")),
  database: "fleet_live_test#{System.get_env("MIX_TEST_PARTITION")}",
  pool: Ecto.Adapters.SQL.Sandbox,
  pool_size: System.schedulers_online() * 2

config :fleet_live, FleetLiveWeb.Endpoint,
  http: [ip: {127, 0, 0, 1}, port: 4002],
  secret_key_base: "UGSmSV2K2FFeZ8EWZ745rqYhtQgNh/VpCpkY/wQsIs2exC3pX0B1xpzR9kpm9iiS",
  server: false

# Tests feed readings in directly and do not connect to NATS.
config :fleet_live, start_nats: false

# Short thresholds so staleness can be exercised in milliseconds.
config :fleet_live, FleetLive.Fleet,
  stream_silent_after_ms: 300,
  device_silent_after_ms: 300,
  ingest_window_ms: 10_000,
  tick_ms: 50,
  flush_ms: 10,
  persist_every_ms: 0

config :logger, level: :warning

config :phoenix, :plug_init_mode, :runtime

config :phoenix_live_view,
  enable_expensive_runtime_checks: true

config :phoenix,
  sort_verified_routes_query_params: true
