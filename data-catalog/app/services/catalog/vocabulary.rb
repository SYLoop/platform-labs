# Platform vocabulary: the class names, the roles and the subject definition.
# Deliberately code, not API data: changing them is a code change that the seed
# verification (rails catalog:verify_seed) checks against the catalog file.
module Catalog
  module Vocabulary
    SCHEMA_VERSION = 1

    CLASSES = {
      "pii" => {"description" => "Identifies a natural person (GDPR personal data / PIPEDA personal information)."},
      "financial" => {"description" => "Monetary values and payment instrument details."},
      "public" => {"description" => "Non-sensitive operational values."}
    }.freeze

    ROLES = %w[admin analyst reader].freeze

    SUBJECT = {"table" => "customers", "key" => "customer_id"}.freeze
  end
end
