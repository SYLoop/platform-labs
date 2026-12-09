defmodule FleetLive.Fixtures do
  @moduledoc "Builds NATS messages in the shape ingest-bridge publishes (envelope-v1 + telemetry-v1)."

  @doc "A telemetry envelope JSON body for one device."
  def envelope(opts \\ []) do
    site = Keyword.get(opts, :site, "lab")
    device = Keyword.get(opts, :device, "vdev-001")
    seq = Keyword.get(opts, :seq, 1)

    payload = %{
      "schema_version" => 1,
      "device_id" => device,
      "robot_class" => Keyword.get(opts, :robot_class, "sim"),
      "seq" => seq,
      "ts" => Keyword.get(opts, :ts, "2026-12-09T10:00:00.000Z"),
      "uptime_ms" => 60_000,
      "position" => Keyword.get(opts, :position, %{"x" => 1.5, "y" => -2.0, "heading" => 90.0}),
      "battery" => %{"pct" => Keyword.get(opts, :pct, 73.0), "voltage" => 11.9},
      "motor_temp_c" => [41.0, 42.5],
      "error_flags" => Keyword.get(opts, :flags, []),
      "link" => %{"rssi" => -55, "latency_ms_hint" => 12.0},
      "fw_version" => "v1.2.3"
    }

    Jason.encode!(%{
      "envelope_version" => "1",
      "source" => "ingest-bridge",
      "received_at" => "2026-12-09T10:00:00.010Z",
      "mqtt_topic" => "fleet/v1/#{site}/#{device}/telemetry",
      "site" => site,
      "device_id" => device,
      "channel" => "telemetry",
      "seq" => seq,
      "payload" => payload
    })
  end
end
