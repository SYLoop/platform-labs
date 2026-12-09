module Api
  module V1
    class ConsumersController < BaseController
      before_action(only: %i[create update]) { require_scope!("manage") }

      def index
        render json: Consumer.order(:name).map { |consumer| serialize(consumer) }
      end

      def show
        render json: serialize(Consumer.find_by!(name: params[:name]))
      end

      def create
        consumer = Consumer.register!(params.permit(:name, :webhook_url, :pinned_version_id).to_h,
                                      actor: current_key, reason:)
        render json: serialize(consumer), status: :created
      end

      # Re-pinning to the latest version is how a consumer adopts a publish.
      def update
        consumer = Consumer.find_by!(name: params[:name])
        consumer.change!(params.permit(:webhook_url, :pinned_version_id).to_h, actor: current_key, reason:)
        render json: serialize(consumer)
      end

      private

      def serialize(consumer)
        {name: consumer.name, webhook_url: consumer.webhook_url, pinned_version_id: consumer.pinned_version_id,
         latest_version_id: CatalogVersion.maximum(:id), stale: consumer.stale?}
      end
    end
  end
end
