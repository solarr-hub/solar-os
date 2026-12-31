#!/bin/sh
set -eu
mkdir -p /var/lib/solaros
python3 /opt/solaros/ai-engine/indexer/server.py --listen 127.0.0.1 --port 7075 --db /var/lib/solaros/solar-ai.db &
exec /usr/local/bin/solar-hub \
  --listen :7070 \
  --db /var/lib/solaros/solar.db \
  --state /var/lib/solaros/cluster-state.json \
  --catalog /opt/solaros/catalog/apps \
  --media-compose /opt/solaros/catalog/stacks/media-suite/docker-compose.yml \
  --ai-url http://127.0.0.1:7075
