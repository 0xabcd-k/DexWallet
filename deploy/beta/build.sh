#!/usr/bin/env bash
# Run from the repository root with the workspace Node and Go toolchains.
set -euo pipefail
umask 077
root=$PWD
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
mkdir -p .tools
export GOOS=linux GOARCH=amd64 CGO_ENABLED=0
(
  cd backend
  go build -trimpath -ldflags="-s -w" -o "$out/api" ./api
  go build -trimpath -ldflags="-s -w" -o "$out/beta" ./tools/beta
)
(
  cd frontend
  VITE_API_BASE_URL=/wallet/api pnpm --filter @dexwallet/user exec vite build --mode beta --base=/wallet/app/ --outDir "$out/site" --emptyOutDir
)
cp deploy/beta/{compose.yaml,beta.yaml,Dockerfile,Caddyfile,app-user.sh,init.py,.dockerignore} "$out/"
cp -r backend/manifest/sql/diff/business "$out/"
chmod 644 "$out/beta.yaml" "$out/app-user.sh"
chmod -R a+rX "$out/business" "$out/site"
tar -C "$out" -czf "$root/.tools/dexwallet-beta.tar.gz" .
