# One-time import of the catalog file (the seed) into the working tables, then
# the first published version. Refuses to run on a non-empty catalog, so the
# file is never re-applied over API-managed data.
module Catalog
  module SeedImporter
    module_function

    def call(path, actor: "system:seed-import")
      raise SeedError, "catalog already has datasets; seed is one-time" if Dataset.exists?

      data = YAML.safe_load_file(path)
      check_vocabulary!(data)
      sha = Digest::SHA256.file(path).hexdigest

      ActiveRecord::Base.transaction do
        data.fetch("tables").each do |name, table|
          dataset = Dataset.create!(name:, kind: "table", primary_key: table["primary_key"],
                                    subject_key: table["subject_key"], subject_via: table["subject_via"])
          RetentionPolicy.create!(dataset:, **table.fetch("retention").symbolize_keys)
          import_columns(dataset, table.fetch("columns"))
        end
        data.fetch("models").each do |name, model|
          dataset = Dataset.create!(name:, kind: "model", from_dataset: model["from"])
          import_columns(dataset, model.fetch("columns", {}))
        end
        data.fetch("roles").each do |role, treatments|
          treatments.each { |classification, treatment| MaskingRule.create!(role:, classification:, treatment:) }
        end
        ChangeRecord.record!(action: "seed.import", target_type: "Catalog", target_id: nil,
                             before: nil,
                             after: {source_sha256: sha, datasets: Dataset.count,
                                     classifications: Classification.count, masking_rules: MaskingRule.count},
                             reason: "initial import of #{File.basename(path)}", actor:)
      end
      CatalogVersion.publish!(actor:, reason: "initial version from seed #{sha}")
    end

    def import_columns(dataset, columns)
      columns.each do |name, spec|
        Classification.create!(dataset:, column_name: name, classification: spec.fetch("class"), mask: spec["mask"])
      end
    end

    def check_vocabulary!(data)
      raise SeedError, "unsupported schema version" unless data["version"] == Vocabulary::SCHEMA_VERSION
      raise SeedError, "classes differ from Catalog::Vocabulary::CLASSES" unless data["classes"] == Vocabulary::CLASSES
      raise SeedError, "subject differs from Catalog::Vocabulary::SUBJECT" unless data["subject"] == Vocabulary::SUBJECT
    end
  end
end
