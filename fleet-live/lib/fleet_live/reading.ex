defmodule FleetLive.Reading do
  @moduledoc """
  One telemetry reading from the Fleet Lab's NATS envelope (envelope-v1 with
  a telemetry-v1 payload, subject `fleet.v1.telemetry.<site>.<device_id>`).

  shortcut: checks the fields the page shows, not the full contracts/schemas
  JSON Schema; add ex_json_schema when the page starts trusting more fields.
  """

  @error_flags ~w(battery_low motor_overtemp imu_fault link_degraded estop obstacle_stuck ota_failed watchdog_reset)

  @doc "Parses one NATS message body into a reading map, or returns an error tuple."
  def parse(body) when is_binary(body) do
    with {:ok,
          %{
            "channel" => "telemetry",
            "site" => site,
            "device_id" => device_id,
            "payload" => payload
          }} <-
           Jason.decode(body),
         {:ok, reading} <- from_payload(payload) do
      {:ok, Map.merge(reading, %{site: site, device_id: device_id})}
    else
      {:ok, _not_telemetry} -> {:error, :not_telemetry}
      {:error, _reason} = error -> error
    end
  end

  defp from_payload(%{
         "seq" => seq,
         "ts" => ts,
         "robot_class" => class,
         "battery" => %{"pct" => pct, "voltage" => volt},
         "motor_temp_c" => temps,
         "error_flags" => flags,
         "fw_version" => fw,
         "position" => pos
       })
       when is_integer(seq) and seq >= 0 and is_binary(ts) and is_number(pct) and is_number(volt) and
              is_list(temps) and is_list(flags) do
    case DateTime.from_iso8601(ts) do
      {:ok, device_ts, _offset} ->
        {:ok,
         %{
           seq: seq,
           ts: device_ts,
           robot_class: class,
           battery_pct: pct,
           battery_voltage: volt,
           position: position(pos),
           motor_temp_c: temps,
           error_flags: Enum.filter(flags, &(&1 in @error_flags)),
           fw_version: fw
         }}

      _ ->
        {:error, :invalid_telemetry}
    end
  end

  defp from_payload(_payload), do: {:error, :invalid_telemetry}

  # Virtual robots report position null.
  defp position(%{"x" => x, "y" => y, "heading" => h})
       when is_number(x) and is_number(y) and is_number(h),
       do: %{x: x, y: y, heading: h}

  defp position(_), do: nil
end
