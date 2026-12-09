defmodule FleetLive.Fleet do
  @moduledoc """
  One supervised process per fleet (site). Holds each device's last-known
  reading and a sliding window of arrivals, and broadcasts the rendered
  snapshot on PubSub topic `fleet:<site>` when it changes. LiveViews never
  poll: they receive `{:fleet_snapshot, snapshot}`.

  Duplicate or older sequence numbers are dropped, as the contract's
  "apply only if seq is newer" rule requires. Last-known readings are written
  to PostgreSQL at most every `persist_every_ms` per device.
  """

  use GenServer

  alias FleetLive.{Devices, Fleet.View}

  @fields [
    :seq,
    :ts,
    :robot_class,
    :battery_pct,
    :battery_voltage,
    :position,
    :motor_temp_c,
    :error_flags,
    :fw_version
  ]

  def start_link(site), do: GenServer.start_link(__MODULE__, site, name: via(site))

  @doc "Starts the fleet for `site` under the supervisor if it is not already running."
  def ensure(site) do
    case DynamicSupervisor.start_child(FleetLive.FleetSupervisor, {__MODULE__, site}) do
      {:ok, pid} -> {:ok, pid}
      {:error, {:already_started, pid}} -> {:ok, pid}
    end
  end

  def ingest(site, reading), do: GenServer.cast(via(site), {:ingest, reading, now()})
  def snapshot(site), do: GenServer.call(via(site), :snapshot)

  @doc "Broadcasts now if the snapshot changed. Tests use it instead of waiting for the flush."
  def sync(site), do: GenServer.call(via(site), :sync)

  def topic(site), do: "fleet:" <> site
  def via(site), do: {:via, Registry, {FleetLive.FleetRegistry, site}}

  @impl true
  def init(site) do
    cfg = Application.fetch_env!(:fleet_live, __MODULE__)
    Process.send_after(self(), :tick, cfg[:tick_ms])

    {:ok,
     %{
       site: site,
       cfg: cfg,
       devices: %{},
       arrivals: [],
       last_event_at: nil,
       flush_ref: nil,
       published: nil
     }, {:continue, :load}}
  end

  @impl true
  def handle_continue(:load, state) do
    devices = Map.new(Devices.last_known(state.site), &{&1.device_id, Devices.to_device(&1)})
    {:noreply, %{state | devices: devices}}
  end

  @impl true
  def handle_cast({:ingest, reading, now}, state) do
    id = reading.device_id

    if stale_reading?(state.devices[id], reading) do
      {:noreply, state}
    else
      prev_persisted = get_in(state.devices, [id, :persisted_at]) || 0

      persisted_at =
        maybe_persist(state.site, reading, prev_persisted, now, state.cfg[:persist_every_ms])

      device =
        reading |> Map.take(@fields) |> Map.merge(%{seen_at: now, persisted_at: persisted_at})

      window = state.cfg[:ingest_window_ms]

      state = %{
        state
        | devices: Map.put(state.devices, id, device),
          arrivals: [now | Enum.take_while(state.arrivals, &(now - &1 <= window))],
          last_event_at: now
      }

      {:noreply, schedule_flush(state)}
    end
  end

  @impl true
  def handle_call(:snapshot, _from, state), do: {:reply, view(state, now()), state}
  def handle_call(:sync, _from, state), do: {:reply, :ok, publish(state, now())}

  @impl true
  def handle_info(:flush, state), do: {:noreply, publish(%{state | flush_ref: nil}, now())}

  def handle_info(:tick, state) do
    Process.send_after(self(), :tick, state.cfg[:tick_ms])
    {:noreply, publish(state, now())}
  end

  # Not newer than the last reading on both the device clock and seq. A rebooted device
  # restarts seq low, but its timestamp moves forward, so its readings are accepted.
  defp stale_reading?(nil, _reading), do: false

  defp stale_reading?(last, reading) do
    DateTime.compare(reading.ts, last.ts) != :gt and reading.seq <= last.seq
  end

  defp maybe_persist(site, reading, prev_persisted, now, every_ms) do
    if now - prev_persisted >= every_ms do
      # Off the GenServer: a slow database must not stall ingest.
      Task.Supervisor.start_child(FleetLive.TaskSupervisor, fn ->
        Devices.upsert(site, reading, now)
      end)

      now
    else
      prev_persisted
    end
  end

  defp schedule_flush(%{flush_ref: nil} = state) do
    %{state | flush_ref: Process.send_after(self(), :flush, state.cfg[:flush_ms])}
  end

  defp schedule_flush(state), do: state

  defp publish(state, now) do
    snapshot = view(state, now)

    if snapshot == state.published do
      state
    else
      Phoenix.PubSub.broadcast(FleetLive.PubSub, topic(state.site), {:fleet_snapshot, snapshot})
      %{state | published: snapshot}
    end
  end

  defp view(state, now),
    do: View.build(state.devices, state.arrivals, state.last_event_at, now, state.cfg)

  defp now, do: System.system_time(:millisecond)
end
