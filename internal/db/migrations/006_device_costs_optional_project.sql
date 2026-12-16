-- migrate:foreign-keys-off
-- The device page is the one place devices are managed. A device that was
-- bought on its own does not belong to a project, so the project link
-- becomes optional and a removed project only clears the link instead of
-- deleting the devices. SQLite cannot change a column to nullable in
-- place, so the table is rebuilt with its rows and indexes kept.
CREATE TABLE devices_new (
  id INTEGER PRIMARY KEY,
  project_id INTEGER REFERENCES projects(id) ON DELETE SET NULL,
  vendor TEXT NOT NULL,
  model TEXT NOT NULL,
  serial_number TEXT NOT NULL,
  maintenance_start TEXT NOT NULL,
  maintenance_end TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'active' CHECK(status IN ('active','renewed','retired')),
  notes TEXT NOT NULL DEFAULT '',
  owner TEXT NOT NULL DEFAULT '',
  contract_no TEXT NOT NULL DEFAULT '',
  strategy_override INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
  UNIQUE(project_id, serial_number)
);

INSERT INTO devices_new(id,project_id,vendor,model,serial_number,maintenance_start,maintenance_end,status,notes,owner,contract_no,strategy_override,created_at)
SELECT id,project_id,vendor,model,serial_number,maintenance_start,maintenance_end,status,notes,owner,contract_no,strategy_override,created_at FROM devices;

DROP TABLE devices;
ALTER TABLE devices_new RENAME TO devices;
CREATE INDEX IF NOT EXISTS idx_devices_project ON devices(project_id);
CREATE INDEX IF NOT EXISTS idx_devices_end ON devices(maintenance_end);
-- A standalone device has no project to scope its serial number, so its
-- serial number is unique among standalone devices.
CREATE UNIQUE INDEX IF NOT EXISTS idx_devices_standalone_serial ON devices(serial_number) WHERE project_id IS NULL;

-- One row for each maintenance visit of a device: the first visit, the
-- second and so on, with the amount agreed for it. An amount is stored in
-- cents so adding the visits up never drifts by rounding.
CREATE TABLE IF NOT EXISTS device_maintenance_costs (
  id INTEGER PRIMARY KEY,
  device_id INTEGER NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  seq INTEGER NOT NULL,
  amount_cents INTEGER NOT NULL DEFAULT 0 CHECK(amount_cents >= 0),
  note TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
  UNIQUE(device_id, seq)
);
CREATE INDEX IF NOT EXISTS idx_device_costs_device ON device_maintenance_costs(device_id, seq);
