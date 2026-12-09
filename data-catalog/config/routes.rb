Rails.application.routes.draw do
  get "up" => "rails/health#show", as: :rails_health_check

  namespace :api do
    namespace :v1 do
      get "catalog_versions/latest", to: "catalog_versions#latest"
      resources :catalog_versions, only: %i[index show create] do
        post :republish, on: :member
      end

      resources :classifications, only: %i[index update]
      resources :retention_policies, only: %i[index update]
      resources :masking_rules, only: %i[index update]
      resources :change_records, only: %i[index show]

      resources :api_keys, only: %i[index create] do
        post :revoke, on: :member
      end

      resources :consumers, only: %i[index show create update], param: :name
    end
  end
end
