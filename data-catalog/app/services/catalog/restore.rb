# Rolls the working tables back to a catalog document. Every changed row goes
# through its model's audited write, so a rollback shows up row by row in the audit trail.
module Catalog
  module Restore
    module_function

    def call(document, actor:, reason:, confirm_breaking: false)
      (document["tables"] || {}).merge(document["models"] || {}).each do |name, spec|
        dataset = Dataset.find_by!(name:)
        (spec["columns"] || {}).each do |column, wanted|
          row = dataset.classifications.find_by!(column_name: column)
          attrs = {classification: wanted["class"], mask: wanted["mask"]}
          next if row.classification == attrs[:classification] && row.mask == attrs[:mask]

          row.change!(attrs, actor:, reason:, confirm_breaking:)
        end
        next unless spec["retention"]

        policy = dataset.retention_policy
        wanted = spec["retention"].symbolize_keys
        next if wanted.all? { |key, value| policy.public_send(key) == value }

        policy.change!(wanted, actor:, reason:)
      end

      (document["roles"] || {}).each do |role, treatments|
        treatments.each do |classification, treatment|
          rule = MaskingRule.find_by!(role:, classification:)
          next if rule.treatment == treatment

          rule.change!({treatment:}, actor:, reason:)
        end
      end
    end
  end
end
