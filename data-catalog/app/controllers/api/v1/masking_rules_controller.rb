module Api
  module V1
    class MaskingRulesController < BaseController
      before_action(only: %i[update]) { require_scope!("manage") }

      def index
        render json: MaskingRule.order(:role, :classification).map { |rule| serialize(rule) }
      end

      def update
        rule = MaskingRule.find(params[:id])
        rule.change!(params.permit(:treatment).to_h, actor: current_key, reason:)
        render json: serialize(rule)
      end

      private

      def serialize(rule)
        {id: rule.id, role: rule.role, classification: rule.classification, treatment: rule.treatment}
      end
    end
  end
end
