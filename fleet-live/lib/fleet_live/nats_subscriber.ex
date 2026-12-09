defmodule FleetLive.NatsSubscriber do
  @moduledoc """
  Subscribes to the Fleet Lab's telemetry subjects (`fleet.v1.telemetry.>`,
  published by ingest-bridge into NATS JetStream) and hands each reading to
  its site's fleet process.

  Core subscription: nothing is replayed after a restart. Last-known values
  come from PostgreSQL, and the page shows a staleness banner when the stream
  goes quiet.
  """

  use GenServer

  require Logger

  alias FleetLive.{Fleet, Reading}

  @subject "fleet.v1.telemetry.>"
  @retry_ms 2_000

  def start_link(settings), do: GenServer.start_link(__MODULE__, settings, name: __MODULE__)

  @impl true
  def init(settings) do
    # Trap exits so a dropped NATS connection arrives as a message and we reconnect.
    Process.flag(:trap_exit, true)
    send(self(), :connect)
    {:ok, %{settings: settings, gnat: nil}}
  end

  @impl true
  def handle_info(:connect, state) do
    case Gnat.start_link(state.settings) do
      {:ok, gnat} ->
        {:ok, _sid} = Gnat.sub(gnat, self(), @subject)
        Logger.info("subscribed to #{@subject} at #{state.settings.host}:#{state.settings.port}")
        {:noreply, %{state | gnat: gnat}}

      {:error, reason} ->
        Logger.warning("NATS connect failed: #{inspect(reason)}; retrying")
        Process.send_after(self(), :connect, @retry_ms)
        {:noreply, state}
    end
  end

  def handle_info({:msg, %{body: body}}, state) do
    case Reading.parse(body) do
      {:ok, reading} ->
        {:ok, _pid} = Fleet.ensure(reading.site)
        Fleet.ingest(reading.site, reading)

      {:error, reason} ->
        Logger.debug("dropped NATS message: #{inspect(reason)}")
    end

    {:noreply, state}
  end

  def handle_info({:EXIT, pid, reason}, %{gnat: pid} = state) do
    Logger.warning("NATS connection lost: #{inspect(reason)}; reconnecting")
    Process.send_after(self(), :connect, @retry_ms)
    {:noreply, %{state | gnat: nil}}
  end

  def handle_info({:EXIT, _pid, _reason}, state), do: {:noreply, state}
end
