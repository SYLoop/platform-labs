defmodule FleetLive.Fleet.View do
  @moduledoc """
  Pure: turns a fleet's state into the snapshot the LiveView renders.
  Nothing here touches processes or the clock; `now` is passed in.
  """

  @doc "Returns `%{stream_stale?, silent_for_s, summary, rows}`."
  def build(devices, arrivals, last_event_at, now, cfg) do
    rows =
      devices
      |> Enum.map(fn {id, device} -> row(id, device, now, cfg[:device_silent_after_ms]) end)
      |> Enum.sort_by(& &1.device_id)

    online = Enum.filter(rows, & &1.online?)
    erroring = Enum.count(online, &(&1.error_flags != []))

    %{
      stream_stale?: stale?(last_event_at, now, cfg[:stream_silent_after_ms]),
      silent_for_s: silent_for_s(last_event_at, now),
      summary: %{
        devices_total: length(rows),
        devices_online: length(online),
        error_rate_pct:
          if(online == [], do: nil, else: Float.round(100 * erroring / length(online), 1)),
        ingest_rate: ingest_rate(arrivals, now, cfg[:ingest_window_ms])
      },
      rows: rows
    }
  end

  defp row(id, device, now, device_silent_ms) do
    age = max(now - device.seen_at, 0)

    %{
      device_id: id,
      robot_class: device.robot_class,
      battery_pct: device.battery_pct,
      battery_voltage: device.battery_voltage,
      position: device.position,
      error_flags: device.error_flags,
      seq: device.seq,
      seen_s_ago: div(age, 1000),
      online?: age <= device_silent_ms
    }
  end

  # No event since start-up means there is no live stream to show.
  defp stale?(nil, _now, _limit), do: true
  defp stale?(last_event_at, now, limit), do: now - last_event_at > limit

  defp silent_for_s(nil, _now), do: nil
  defp silent_for_s(last_event_at, now), do: div(max(now - last_event_at, 0), 1000)

  defp ingest_rate(arrivals, now, window_ms) do
    count = Enum.count(arrivals, &(now - &1 <= window_ms))
    Float.round(count / (window_ms / 1000), 1)
  end
end
