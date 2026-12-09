# This file is auto-generated from the current state of the database. Instead
# of editing this file, please use the migrations feature of Active Record to
# incrementally modify your database, and then regenerate this schema definition.
#
# This file is the source Rails uses to define your schema when running `bin/rails
# db:schema:load`. When creating a new database, `bin/rails db:schema:load` tends to
# be faster and is potentially less error prone than running all of your
# migrations from scratch. Old migrations may fail to apply correctly if those
# migrations use external dependencies or application code.
#
# It's strongly recommended that you check this file into your version control system.

ActiveRecord::Schema[8.1].define(version: 2026_12_09_000001) do
  # These are extensions that must be enabled in order to support this database
  enable_extension "pg_catalog.plpgsql"

  create_table "api_keys", force: :cascade do |t|
    t.string "name", null: false
    t.string "token_digest", null: false
    t.string "scope", null: false
    t.datetime "revoked_at"
    t.datetime "created_at", null: false
    t.datetime "updated_at", null: false
    t.index ["token_digest"], name: "index_api_keys_on_token_digest", unique: true
  end

  create_table "catalog_versions", force: :cascade do |t|
    t.jsonb "document", null: false
    t.string "sha256", null: false
    t.text "reason", null: false
    t.bigint "source_version_id"
    t.bigint "api_key_id"
    t.string "actor", null: false
    t.jsonb "breaking_changes", default: [], null: false
    t.datetime "created_at", null: false
    t.index ["api_key_id"], name: "index_catalog_versions_on_api_key_id"
    t.index ["source_version_id"], name: "index_catalog_versions_on_source_version_id"
  end

  create_table "change_records", force: :cascade do |t|
    t.string "action", null: false
    t.string "target_type", null: false
    t.bigint "target_id"
    t.jsonb "before"
    t.jsonb "after"
    t.text "reason", null: false
    t.string "actor", null: false
    t.bigint "api_key_id"
    t.datetime "created_at", null: false
    t.index ["api_key_id"], name: "index_change_records_on_api_key_id"
    t.index ["target_type", "target_id"], name: "index_change_records_on_target_type_and_target_id"
  end

  create_table "classifications", force: :cascade do |t|
    t.bigint "dataset_id", null: false
    t.string "column_name", null: false
    t.string "classification", null: false
    t.string "mask"
    t.datetime "created_at", null: false
    t.datetime "updated_at", null: false
    t.index ["dataset_id", "column_name"], name: "index_classifications_on_dataset_id_and_column_name", unique: true
    t.index ["dataset_id"], name: "index_classifications_on_dataset_id"
  end

  create_table "consumers", force: :cascade do |t|
    t.string "name", null: false
    t.bigint "pinned_version_id"
    t.string "webhook_url"
    t.datetime "created_at", null: false
    t.datetime "updated_at", null: false
    t.index ["name"], name: "index_consumers_on_name", unique: true
    t.index ["pinned_version_id"], name: "index_consumers_on_pinned_version_id"
  end

  create_table "datasets", force: :cascade do |t|
    t.string "name", null: false
    t.string "kind", null: false
    t.string "from_dataset"
    t.string "primary_key"
    t.string "subject_key"
    t.jsonb "subject_via"
    t.datetime "created_at", null: false
    t.datetime "updated_at", null: false
    t.index ["name"], name: "index_datasets_on_name", unique: true
  end

  create_table "masking_rules", force: :cascade do |t|
    t.string "role", null: false
    t.string "classification", null: false
    t.string "treatment", null: false
    t.datetime "created_at", null: false
    t.datetime "updated_at", null: false
    t.index ["role", "classification"], name: "index_masking_rules_on_role_and_classification", unique: true
  end

  create_table "retention_policies", force: :cascade do |t|
    t.bigint "dataset_id", null: false
    t.string "rule", null: false
    t.integer "days", null: false
    t.string "time_column", null: false
    t.string "action", null: false
    t.text "basis", null: false
    t.datetime "created_at", null: false
    t.datetime "updated_at", null: false
    t.index ["dataset_id"], name: "index_retention_policies_on_dataset_id", unique: true
  end

  add_foreign_key "catalog_versions", "api_keys"
  add_foreign_key "catalog_versions", "catalog_versions", column: "source_version_id"
  add_foreign_key "change_records", "api_keys"
  add_foreign_key "classifications", "datasets"
  add_foreign_key "consumers", "catalog_versions", column: "pinned_version_id"
  add_foreign_key "retention_policies", "datasets"
end
