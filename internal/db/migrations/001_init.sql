-- SolarOS Core Hub Schema (SQLite WAL)
PRAGMA foreign_keys = ON;

CREATE TABLE IF NOT EXISTS users (
  id TEXT PRIMARY KEY,
  username TEXT UNIQUE NOT NULL,
  password_hash TEXT NOT NULL,
  role TEXT NOT NULL DEFAULT 'admin',
  pocket_id_sub TEXT,
  created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS nodes (
  id TEXT PRIMARY KEY,
  hostname TEXT NOT NULL,
  role TEXT NOT NULL,
  address TEXT NOT NULL,
  mesh_ip TEXT,
  auth_key_hash TEXT NOT NULL,
  sleep_capable BOOLEAN NOT NULL DEFAULT 0,
  agent_version TEXT NOT NULL DEFAULT '',
  hardware_json TEXT NOT NULL DEFAULT '{}',
  joined_at DATETIME NOT NULL,
  last_seen DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS join_tokens (
  token TEXT PRIMARY KEY,
  expires_at DATETIME NOT NULL,
  used_at DATETIME,
  used_by_node_id TEXT
);

CREATE TABLE IF NOT EXISTS storage_pools (
  id TEXT PRIMARY KEY,
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  pool_type TEXT NOT NULL,
  mount_path TEXT NOT NULL,
  devices_json TEXT NOT NULL,
  status TEXT NOT NULL,
  total_bytes INTEGER NOT NULL DEFAULT 0,
  used_bytes INTEGER NOT NULL DEFAULT 0,
  created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS shares (
  id TEXT PRIMARY KEY,
  pool_id TEXT NOT NULL REFERENCES storage_pools(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  rel_path TEXT NOT NULL,
  visibility TEXT NOT NULL DEFAULT 'private',
  access_json TEXT NOT NULL DEFAULT '{}',
  smb_enabled BOOLEAN NOT NULL DEFAULT 1,
  nfs_enabled BOOLEAN NOT NULL DEFAULT 0,
  timemachine_enabled BOOLEAN NOT NULL DEFAULT 0,
  ai_index_enabled BOOLEAN NOT NULL DEFAULT 0,
  created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS installed_stacks (
  id TEXT PRIMARY KEY,
  catalog_id TEXT NOT NULL,
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  schema_version INTEGER NOT NULL DEFAULT 1,
  app_version TEXT NOT NULL DEFAULT 'latest',
  config_json TEXT NOT NULL DEFAULT '{}',
  status TEXT NOT NULL,
  last_snapshot TEXT,
  updated_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS ingress_routes (
  id TEXT PRIMARY KEY,
  app_name TEXT NOT NULL,
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  target_url TEXT NOT NULL,
  subdomain TEXT NOT NULL,
  domain TEXT NOT NULL,
  mode TEXT NOT NULL DEFAULT 'lan-only',
  auth_mode TEXT NOT NULL DEFAULT 'pin',
  pin_hash TEXT,
  allowed_countries_json TEXT NOT NULL DEFAULT '["US"]',
  protocol TEXT NOT NULL DEFAULT 'http',
  enabled BOOLEAN NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS approved_devices (
  id TEXT PRIMARY KEY,
  route_id TEXT NOT NULL REFERENCES ingress_routes(id) ON DELETE CASCADE,
  device_fingerprint TEXT NOT NULL,
  label TEXT NOT NULL,
  client_ip TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'pending',
  created_at DATETIME NOT NULL,
  approved_at DATETIME
);

CREATE TABLE IF NOT EXISTS vms (
  id TEXT PRIMARY KEY,
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  template_id TEXT,
  cpu_cores INTEGER NOT NULL,
  memory_mb INTEGER NOT NULL,
  disk_gb INTEGER NOT NULL,
  gpu_pci_addr TEXT,
  usb_controller_pci TEXT,
  status TEXT NOT NULL,
  created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS buddy_peers (
  id TEXT PRIMARY KEY,
  display_name TEXT NOT NULL,
  mesh_endpoint TEXT NOT NULL,
  public_key TEXT NOT NULL,
  quota_given_gb INTEGER NOT NULL,
  quota_received_gb INTEGER NOT NULL,
  bandwidth_mode TEXT NOT NULL DEFAULT 'smart',
  bandwidth_mbps INTEGER,
  last_sync_at DATETIME,
  status TEXT NOT NULL DEFAULT 'paired'
);

CREATE TABLE IF NOT EXISTS diagnostic_runs (
  id TEXT PRIMARY KEY,
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  started_at DATETIME NOT NULL,
  finished_at DATETIME,
  overall_status TEXT NOT NULL,
  checks_json TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS audit_log (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  actor TEXT NOT NULL,
  action TEXT NOT NULL,
  target TEXT NOT NULL,
  details_json TEXT,
  created_at DATETIME NOT NULL
);
