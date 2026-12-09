# Retention window for a source table (YAML `tables.<name>.retention`).
class RetentionPolicy < ApplicationRecord
  include Auditable

  ACTIONS = %w[delete anonymize].freeze

  belongs_to :dataset

  validates :rule, :time_column, :basis, presence: true
  validates :days, numericality: {only_integer: true, greater_than: 0}
  validates :action, inclusion: {in: ACTIONS}

  def change!(attrs, actor:, reason:)
    audited_update!(attrs.symbolize_keys, actor:, reason:, action: "retention_policy.update")
  end
end
