import Config

# Database credentials come from the environment so no password is in git.
# Defaults match a local postgres superuser; see RUNBOOK.md.
config :fleet_live, FleetLive.Repo,
  username: System.get_env("DB_USER", "postgres"),
  password: System.get_env("DB_PASSWORD", "postgres"),
  hostname: System.get_env("DB_HOST", "localhost"),
  port: String.to_integer(System.get_env("DB_PORT", "5432")),
  database: System.get_env("DB_NAME", "fleet_live_dev"),
  stacktrace: true,
  show_sensitive_data_on_connection_error: true,
  pool_size: 10

# Bind to all interfaces so the dev server is reachable from the Docker host.
config :fleet_live, FleetLiveWeb.Endpoint,
  http: [ip: {0, 0, 0, 0}],
  check_origin: false,
  code_reloader: true,
  debug_errors: true,
  secret_key_base: "Zy3FCwq2BsaKnbVrlhC9On4lBBXcb56Xv4pCc0geMYc7MqHNpKxYJqnqctJ2t9PD",
  watchers: []

config :fleet_live, dev_routes: true

config :logger, :default_formatter, format: "[$level] $message\n"

config :phoenix, :stacktrace_depth, 20
config :phoenix, :plug_init_mode, :runtime

config :phoenix_live_view,
  debug_heex_annotations: true,
  debug_attributes: true,
  enable_expensive_runtime_checks: true
