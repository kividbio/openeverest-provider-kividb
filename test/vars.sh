#!/bin/bash

# Environment variables sourced by the `make test-integration*` targets before
# running chainsaw: the versions the suites run against.

export PROVIDER_ROOT_PATH=${PROVIDER_ROOT_PATH:-${PWD}}
echo "PROVIDER_ROOT_PATH=${PROVIDER_ROOT_PATH}"

# OpenEverest (the chart and the runtime this provider is built against).
export OPENEVEREST_VERSION=${OPENEVEREST_VERSION:-"2.0.0-alpha.1"}
echo "OPENEVEREST_VERSION=${OPENEVEREST_VERSION}"

# kividb-operator: the chart dependency (charts/provider-kividb/Chart.yaml)
# and the Go module (go.mod).
export KIVIDB_OPERATOR_VERSION=${KIVIDB_OPERATOR_VERSION:-"0.7.1"}
echo "KIVIDB_OPERATOR_VERSION=${KIVIDB_OPERATOR_VERSION}"

# The engine versions the suites use (definition/versions.yaml): the core
# suite starts at the older one and changes to the newer one.
export KIVIDB_ENGINE_VERSIONS=${KIVIDB_ENGINE_VERSIONS:-"1.2.1 1.2.2"}
echo "KIVIDB_ENGINE_VERSIONS=${KIVIDB_ENGINE_VERSIONS}"
