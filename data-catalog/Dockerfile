# Data Catalog API image: one image for the web process, the Sidekiq worker and the
# migration Job. Multi-stage: gems are built with compilers in `build`; `runtime`
# has no compilers and runs as a non-root user.
#
# Build from the repository root (the seed file comes from real-time-data-platform/):
#   docker build -f data-catalog/Dockerfile -t ghcr.io/syprods/data-catalog:<tag> .
ARG RUBY_VERSION=3.3.6

FROM ruby:${RUBY_VERSION}-slim AS base
WORKDIR /rails
ENV RAILS_ENV=production \
    BUNDLE_DEPLOYMENT=1 \
    BUNDLE_WITHOUT=development:test \
    BUNDLE_PATH=/usr/local/bundle

FROM base AS build
RUN apt-get update -qq && \
    apt-get install -y --no-install-recommends build-essential libpq-dev && \
    rm -rf /var/lib/apt/lists/*
COPY data-catalog/Gemfile data-catalog/Gemfile.lock ./
RUN bundle install && \
    rm -rf "${BUNDLE_PATH}"/ruby/*/cache "${BUNDLE_PATH}"/ruby/*/bundler/gems/*/.git
COPY data-catalog/ ./
# The catalog file is the seed for the one-time import (rails catalog:import_seed).
COPY real-time-data-platform/catalog/classification.yaml db/seed/classification.yaml

FROM base
RUN apt-get update -qq && \
    apt-get install -y --no-install-recommends libpq5 && \
    rm -rf /var/lib/apt/lists/* && \
    groupadd --system --gid 1000 rails && \
    useradd rails --uid 1000 --gid 1000 --create-home --shell /bin/bash
COPY --from=build "${BUNDLE_PATH}" "${BUNDLE_PATH}"
COPY --from=build --chown=rails:rails /rails /rails
USER 1000:1000
EXPOSE 3000
CMD ["./bin/rails", "server", "-b", "0.0.0.0", "-p", "3000"]
