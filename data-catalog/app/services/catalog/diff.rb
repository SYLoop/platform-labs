# Structural diff of two JSON-like documents: one line per difference, empty when equal.
module Catalog
  module Diff
    module_function

    def lines(expected, served, path = "$")
      if expected.is_a?(Hash) && served.is_a?(Hash)
        (expected.keys | served.keys).sort.flat_map do |key|
          if !expected.key?(key) then ["#{path}.#{key}: only in served"]
          elsif !served.key?(key) then ["#{path}.#{key}: missing from served"]
          else lines(expected[key], served[key], "#{path}.#{key}")
          end
        end
      elsif expected.is_a?(Array) && served.is_a?(Array) && expected.size == served.size
        expected.each_index.flat_map { |i| lines(expected[i], served[i], "#{path}[#{i}]") }
      elsif expected == served
        []
      else
        ["#{path}: expected #{expected.inspect}, served #{served.inspect}"]
      end
    end
  end
end
