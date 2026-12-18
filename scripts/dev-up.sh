#!/bin/sh
# Starts the development backing services in Docker. Web and serve run on
# the host with hot reload: `pnpm dev`.
set -eu

. scripts/dev-env.sh

compose() {
  OPENNEKO_SANDBOX_KEY="${OPENNEKO_SANDBOX_KEY-}" NEKO_EMBEDDING_API_KEY="${NEKO_EMBEDDING_API_KEY-}" docker compose -f compose.yml -f compose.db.yml -f compose.adventureworks.yml -f compose.dev.yml "$@"
}

mkdir -p "$OPENNEKO_DEV_STATE/graphjin" "$OPENNEKO_CONFIG_VOLUME"
printf '%s\n' "$COMPOSE_PROJECT_NAME" > "$OPENNEKO_DEV_STATE/compose-project"

# Host processes validate DeepORG configs with the pinned CLI.
graphjin_version="$(sed -n 's/^export const GRAPHJIN_VERSION = "\(.*\)";$/\1/p' packages/llm/src/graphjin/version.ts)"
if ! "$OPENNEKO_DEV_STATE/bin/graphjin" version 2>/dev/null | grep -q " $graphjin_version"; then
  os="$(uname -s | tr '[:upper:]' '[:lower:]')"
  arch="$(uname -m | sed -e 's/x86_64/amd64/' -e 's/aarch64/arm64/')"
  asset="deeporg_${graphjin_version}_${os}_${arch}.tar.gz"
  download="$(mktemp -d)"
  base="https://github.com/dosco/graphjin/releases/download/v$graphjin_version"
  curl -fsSL -o "$download/$asset" "$base/$asset"
  curl -fsSL -o "$download/checksums.txt" "$base/checksums.txt"
  (cd "$download" && grep " $asset\$" checksums.txt | shasum -a 256 -c -)
  mkdir -p "$OPENNEKO_DEV_STATE/bin"
  tar -xzf "$download/$asset" -C "$OPENNEKO_DEV_STATE/bin" deeporg
  mv "$OPENNEKO_DEV_STATE/bin/deeporg" "$OPENNEKO_DEV_STATE/bin/graphjin"
  rm -rf "$download"
fi

compose up -d --wait neko-db
(cd apps/openneko && go run ./cmd/openneko migrate)

# The start step writes the DeepORG config to the store before serve starts.
compose build openneko-serve
compose run --rm --no-deps openneko-serve-init
# Registers the demo operations API once; serve loads it at its start.
compose build neko-demo-api-seed
compose run --rm --no-deps neko-demo-api-seed

compose up -d \
  openneko-serve demo-api \
  adventureworks-simulator adventureworks-scenario-injector

echo "Backing services are up. Start web and serve with: pnpm dev"
