class CreateCoreTables < ActiveRecord::Migration[8.1]
  def change
    # Service-to-service keys. Only a SHA-256 digest of the token is stored.
    create_table :api_keys do |t|
      t.string :name, null: false
      t.string :token_digest, null: false
      t.string :scope, null: false
      t.datetime :revoked_at
      t.timestamps
    end
    add_index :api_keys, :token_digest, unique: true

    # A table or a warehouse model of the catalog (YAML `tables:` / `models:`).
    create_table :datasets do |t|
      t.string :name, null: false
      t.string :kind, null: false
      t.string :from_dataset
      t.string :primary_key
      t.string :subject_key
      t.jsonb :subject_via
      t.timestamps
    end
    add_index :datasets, :name, unique: true

    create_table :classifications do |t|
      t.references :dataset, null: false, foreign_key: true
      t.string :column_name, null: false
      t.string :classification, null: false
      t.string :mask
      t.timestamps
    end
    add_index :classifications, %i[dataset_id column_name], unique: true

    create_table :retention_policies do |t|
      t.references :dataset, null: false, foreign_key: true, index: {unique: true}
      t.string :rule, null: false
      t.integer :days, null: false
      t.string :time_column, null: false
      t.string :action, null: false
      t.text :basis, null: false
      t.timestamps
    end

    create_table :masking_rules do |t|
      t.string :role, null: false
      t.string :classification, null: false
      t.string :treatment, null: false
      t.timestamps
    end
    add_index :masking_rules, %i[role classification], unique: true

    # Immutable snapshot of the whole catalog. No updated_at: never updated.
    create_table :catalog_versions do |t|
      t.jsonb :document, null: false
      t.string :sha256, null: false
      t.text :reason, null: false
      t.references :source_version, foreign_key: {to_table: :catalog_versions}
      t.references :api_key, foreign_key: true
      t.string :actor, null: false
      t.jsonb :breaking_changes, null: false, default: []
      t.datetime :created_at, null: false
    end

    # Audit trail. Append-only (the model refuses updates and deletes).
    create_table :change_records do |t|
      t.string :action, null: false
      t.string :target_type, null: false
      t.bigint :target_id
      t.jsonb :before
      t.jsonb :after
      t.text :reason, null: false
      t.string :actor, null: false
      t.references :api_key, foreign_key: true
      t.datetime :created_at, null: false
    end
    add_index :change_records, %i[target_type target_id]

    create_table :consumers do |t|
      t.string :name, null: false
      t.references :pinned_version, foreign_key: {to_table: :catalog_versions}
      t.string :webhook_url
      t.timestamps
    end
    add_index :consumers, :name, unique: true
  end
end
