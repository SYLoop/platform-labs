# A source table (kind "table") or a warehouse model (kind "model") of the catalog.
# Models inherit unlisted columns from `from_dataset`, as in the YAML `models:` section.
class Dataset < ApplicationRecord
  KINDS = %w[table model].freeze

  has_many :classifications, dependent: nil
  has_one :retention_policy, dependent: nil

  validates :name, presence: true, uniqueness: true
  validates :kind, inclusion: {in: KINDS}
end
