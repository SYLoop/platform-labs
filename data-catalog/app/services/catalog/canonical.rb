# Canonical JSON (sorted keys) and its SHA-256: the fingerprint of a catalog version.
module Catalog
  module Canonical
    module_function

    def dump(value)
      JSON.generate(sort(value))
    end

    def sha256(value)
      Digest::SHA256.hexdigest(dump(value))
    end

    def sort(value)
      case value
      when Hash then value.keys.sort.to_h { |key| [key, sort(value[key])] }
      when Array then value.map { |item| sort(item) }
      else value
      end
    end
  end
end
