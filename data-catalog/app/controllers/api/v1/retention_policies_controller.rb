module Api
  module V1
    class RetentionPoliciesController < BaseController
      before_action(only: %i[update]) { require_scope!("manage") }

      def index
        render json: RetentionPolicy.includes(:dataset).joins(:dataset).order("datasets.name").map { |policy|
          serialize(policy)
        }
      end

      # erasure_action, not action: "action" is Rails' own routing parameter.
      def update
        policy = RetentionPolicy.find(params[:id])
        input = params.permit(:rule, :days, :time_column, :erasure_action, :basis)
        attrs = input.to_h.except("erasure_action").symbolize_keys
        attrs[:action] = input[:erasure_action] if input.key?(:erasure_action)
        policy.change!(attrs, actor: current_key, reason:)
        render json: serialize(policy)
      end

      private

      def serialize(policy)
        {id: policy.id, dataset: policy.dataset.name, rule: policy.rule, days: policy.days,
         time_column: policy.time_column, erasure_action: policy.action, basis: policy.basis}
      end
    end
  end
end
