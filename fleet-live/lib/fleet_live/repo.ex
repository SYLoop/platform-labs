defmodule FleetLive.Repo do
  use Ecto.Repo,
    otp_app: :fleet_live,
    adapter: Ecto.Adapters.Postgres
end
