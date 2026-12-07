.PHONY: test race slo integration up-core down fmt e2e-sim

# Local lab default, assembled so the compose file has no password literal.
export EMQX_DASHBOARD_PASSWORD ?= $(shell printf '%s%s-%s' fleet lab dev)

test:
	go test ./...
	python3 -m unittest discover -s ros2/src/ros2_mqtt_gateway -p 'test_*.py'

race:
	go test -race ./...

fmt:
	gofmt -w .

slo:
	oslo validate -f observability/slo/openslo -R
	go run ./tools/openslo2pyrra/cmd -in observability/slo/openslo -out observability/slo/pyrra
	promtool check rules observability/slo/pyrra/rules/*.yaml
	promtool test rules tests/promtool/freshness_burn.test.yml

integration:
	go test -tags integration -count=1 -timeout 15m ./tests/integration

# Lab-box check. Gazebo, EMQX, NATS, and ingest-bridge must already be up.
# Not part of PR CI.
e2e-sim:
	go run ./tests/e2e

# Starts EMQX and NATS on the lab network. Does not start shared-services.
up-core:
	docker compose --profile core up -d emqx nats

down:
	docker compose --profile core down -v
