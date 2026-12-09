defmodule FleetLive do
  @moduledoc """
  Fleet Telemetry Live Dashboard. Shows the Fleet Lab's device telemetry
  (NATS `fleet.v1.telemetry.<site>.<device>`) live in a LiveView page.
  """

  @doc "The fleet shown when the URL does not name one."
  def site, do: Application.fetch_env!(:fleet_live, :site)
end
