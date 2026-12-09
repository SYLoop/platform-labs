defmodule FleetLive.Wait do
  @moduledoc "Polls a condition until it holds. Used where a broadcast arrives asynchronously."

  @doc "Returns true once `fun` returns truthy, or false after `timeout` ms."
  def until(fun, timeout \\ 2_000) do
    loop(fun, System.monotonic_time(:millisecond) + timeout)
  end

  defp loop(fun, deadline) do
    cond do
      fun.() -> true
      System.monotonic_time(:millisecond) > deadline -> false
      true -> Process.sleep(20) && loop(fun, deadline)
    end
  end
end
