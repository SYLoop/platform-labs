defmodule FleetLive.Application do
  # See https://hexdocs.pm/elixir/Application.html
  @moduledoc false

  use Application

  @impl true
  def start(_type, _args) do
    children =
      [
        FleetLiveWeb.Telemetry,
        FleetLive.Repo,
        {Phoenix.PubSub, name: FleetLive.PubSub},
        {Registry, keys: :unique, name: FleetLive.FleetRegistry},
        {Task.Supervisor, name: FleetLive.TaskSupervisor},
        {DynamicSupervisor, name: FleetLive.FleetSupervisor, strategy: :one_for_one}
      ] ++
        nats_subscriber() ++
        [FleetLiveWeb.Endpoint]

    Supervisor.start_link(children, strategy: :one_for_one, name: FleetLive.Supervisor)
  end

  # Tests start without NATS and feed readings in directly.
  defp nats_subscriber do
    if Application.get_env(:fleet_live, :start_nats, true) do
      [{FleetLive.NatsSubscriber, Application.fetch_env!(:fleet_live, :nats)}]
    else
      []
    end
  end

  @impl true
  def config_change(changed, _new, removed) do
    FleetLiveWeb.Endpoint.config_change(changed, removed)
    :ok
  end
end
