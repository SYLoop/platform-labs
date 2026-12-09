# Builds the catalog document from the working tables. The shape is the YAML
# catalog file's shape, so the seed verification can compare them directly.
module Catalog
  module Snapshot
    module_function

    def build
      {
        "version" => Vocabulary::SCHEMA_VERSION,
        "classes" => Vocabulary::CLASSES.deep_dup,
        "roles" => roles,
        "subject" => Vocabulary::SUBJECT.dup,
        "tables" => datasets("table"),
        "models" => datasets("model")
      }
    end

    def roles
      MaskingRule.order(:role, :classification).each_with_object({}) do |rule, out|
        (out[rule.role] ||= {})[rule.classification] = rule.treatment
      end
    end

    def datasets(kind)
      Dataset.where(kind:).includes(:classifications, :retention_policy).order(:name).each_with_object({}) do |ds, out|
        spec = {}
        spec["from"] = ds.from_dataset if ds.from_dataset
        if kind == "table"
          spec["primary_key"] = ds.primary_key
          spec["subject_key"] = ds.subject_key if ds.subject_key
          spec["subject_via"] = ds.subject_via if ds.subject_via
          spec["retention"] = retention(ds.retention_policy)
        end
        columns = columns(ds)
        spec["columns"] = columns if columns.any? || kind == "table"
        out[ds.name] = spec
      end
    end

    def retention(policy)
      {"rule" => policy.rule, "days" => policy.days, "time_column" => policy.time_column,
       "action" => policy.action, "basis" => policy.basis}
    end

    def columns(dataset)
      dataset.classifications.sort_by(&:column_name).to_h do |col|
        [col.column_name, {"class" => col.classification}.tap { |spec| spec["mask"] = col.mask if col.mask }]
      end
    end

    # Columns that moved public -> pii between two documents: "table.column" names.
    def breaking_changes(old_doc, new_doc)
      index = lambda do |doc|
        (doc["tables"] || {}).merge(doc["models"] || {}).flat_map do |name, spec|
          (spec["columns"] || {}).map { |col, cols| ["#{name}.#{col}", cols["class"]] }
        end.to_h
      end
      old_index = index.call(old_doc)
      index.call(new_doc).filter_map do |key, cls|
        key if cls == "pii" && old_index[key] == "public"
      end
    end
  end
end
