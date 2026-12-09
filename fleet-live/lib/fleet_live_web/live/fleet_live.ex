defmodule FleetLiveWeb.FleetLive do
  @moduledoc """
  The fleet telemetry page. Renders the snapshot the fleet process broadcasts;
  it never polls and never computes device state itself.

  `/` shows the configured fleet. `/?site=<site>` shows another one that
  matches the contract's site pattern.
  """

  use FleetLiveWeb, :live_view

  alias FleetLive.Fleet

  @site_pattern ~r/^[a-z0-9][a-z0-9-]{1,15}$/

  @impl true
  def mount(params, _session, socket) do
    site = site_from(params)
    {:ok, _pid} = Fleet.ensure(site)

    if connected?(socket), do: Phoenix.PubSub.subscribe(FleetLive.PubSub, Fleet.topic(site))

    {:ok,
     socket
     |> assign(:page_title, "Fleet telemetry")
     |> assign(:site, site)
     |> assign(:snapshot, Fleet.snapshot(site))}
  end

  @impl true
  def handle_info({:fleet_snapshot, snapshot}, socket) do
    {:noreply, assign(socket, :snapshot, snapshot)}
  end

  defp site_from(%{"site" => site}) when is_binary(site) do
    if Regex.match?(@site_pattern, site), do: site, else: FleetLive.site()
  end

  defp site_from(_params), do: FleetLive.site()

  @impl true
  def render(assigns) do
    ~H"""
    <main>
      <h1>Fleet telemetry <span class="site">site {@site}</span></h1>

      <div :if={@snapshot.stream_stale?} id="stale-banner" class="banner" role="alert">
        <strong>Stream stale.</strong>
        <span :if={@snapshot.silent_for_s}>No telemetry for {@snapshot.silent_for_s} s.</span>
        <span :if={is_nil(@snapshot.silent_for_s)}>No telemetry since this page's fleet started.</span>
        Showing last-known values.
      </div>

      <section class="summary">
        <div>
          <span class="label">Devices online</span>
          <span id="devices-online" class="value">
            {@snapshot.summary.devices_online} / {@snapshot.summary.devices_total}
          </span>
        </div>
        <div>
          <span class="label">Error rate</span>
          <span id="error-rate" class="value">{error_rate(@snapshot.summary.error_rate_pct)}</span>
        </div>
        <div>
          <span class="label">Ingest rate</span>
          <span id="ingest-rate" class="value">{@snapshot.summary.ingest_rate} msg/s</span>
        </div>
      </section>

      <div class="table-wrap">
        <table id="devices">
          <thead>
            <tr>
              <th>Device</th>
              <th>Class</th>
              <th>Battery</th>
              <th>Position</th>
              <th>Errors</th>
              <th>Status</th>
            </tr>
          </thead>
          <tbody>
            <tr
              :for={row <- @snapshot.rows}
              id={"device-#{row.device_id}"}
              class={if row.online?, do: "live", else: "last-known"}
            >
              <td>{row.device_id}</td>
              <td>{row.robot_class}</td>
              <td>{round(row.battery_pct)}% · {row.battery_voltage} V</td>
              <td>{position(row.position)}</td>
              <td>
                <span :if={row.error_flags != []} class="flag">{Enum.join(row.error_flags, ", ")}</span>
                <span :if={row.error_flags == []}>none</span>
              </td>
              <td>
                {if row.online?, do: "live", else: "last known"} · seq {row.seq} · {row.seen_s_ago} s ago
              </td>
            </tr>
            <tr :if={@snapshot.rows == []}>
              <td colspan="6">No devices have reported yet.</td>
            </tr>
          </tbody>
        </table>
      </div>
    </main>
    """
  end

  defp error_rate(nil), do: "—"
  defp error_rate(pct), do: "#{pct}%"

  defp position(nil), do: "—"
  defp position(%{x: x, y: y, heading: h}), do: "#{x}, #{y} @ #{h}°"
end
