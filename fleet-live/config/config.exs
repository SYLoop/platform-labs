# This file is responsible for configuring your application
# and its dependencies with the aid of the Config module.
import Config

config :fleet_live,
  ecto_repos: [FleetLive.Repo],
  generators: [timestamp_type: :utc_datetime],
  site: "lab",
  start_nats: true

# Fleet-view thresholds, in milliseconds.
#   stream_silent_after_ms  no telemetry on NATS for this long: staleness banner
#   device_silent_after_ms  a device with no reading for this long is shown as last known
#   ingest_window_ms        window for the ingest rate (msg/s)
#   tick_ms                 how often the fleet re-checks staleness
#   flush_ms                coalesces bursts of readings into one broadcast
#   persist_every_ms        last-known write-through interval per device
config :fleet_live, FleetLive.Fleet,
  stream_silent_after_ms: 10_000,
  device_silent_after_ms: 5_000,
  ingest_window_ms: 10_000,
  tick_ms: 1_000,
  flush_ms: 200,
  persist_every_ms: 1_000

# Configure the endpoint
config :fleet_live, FleetLiveWeb.Endpoint,
  url: [host: "localhost"],
  adapter: Bandit.PhoenixAdapter,
  render_errors: [
    formats: [html: FleetLiveWeb.ErrorHTML, json: FleetLiveWeb.ErrorJSON],
    layout: false
  ],
  pubsub_server: FleetLive.PubSub,
  live_view: [signing_salt: "Nb92bMd/"]

# Configure LiveView
config :phoenix_live_view,
  # the attribute set on all root tags. Used for Phoenix.LiveView.ColocatedCSS.
  root_tag_attribute: "phx-r"

# Configure Elixir's Logger
config :logger, :default_formatter,
  format: "$time $metadata[$level] $message\n",
  metadata: [:request_id]

# Use Jason for JSON parsing in Phoenix
config :phoenix, :json_library, Jason

# Import environment specific config. This must remain at the bottom
# of this file so it overrides the configuration defined above.
import_config "#{config_env()}.exs"
