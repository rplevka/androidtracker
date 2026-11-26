ALTER TABLE devices
    ADD COLUMN IF NOT EXISTS safety_cap_enabled BOOLEAN NOT NULL DEFAULT TRUE,
    ADD COLUMN IF NOT EXISTS safety_cap_location_interval_seconds INTEGER NOT NULL DEFAULT 30,
    ADD COLUMN IF NOT EXISTS safety_cap_sync_interval_seconds INTEGER NOT NULL DEFAULT 60;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'zones'
          AND column_name = 'priority'
    ) THEN
        ALTER TABLE zones
            ADD COLUMN priority INTEGER NOT NULL DEFAULT 0 CHECK (priority BETWEEN 0 AND 1000);
        UPDATE zones z
        SET priority = COALESCE((
            SELECT MAX(dz.priority) FROM device_zones dz WHERE dz.zone_id = z.id
        ), 0);
        UPDATE devices SET config_version = config_version + 1, updated_at = now();
    END IF;
END $$;

ALTER TABLE zones
    ADD COLUMN IF NOT EXISTS allowed_area BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS steady_state_mode TEXT NOT NULL DEFAULT 'inherit'
        CHECK (steady_state_mode IN ('inherit', 'custom')),
    ADD COLUMN IF NOT EXISTS steady_location_interval_seconds INTEGER,
    ADD COLUMN IF NOT EXISTS steady_sync_interval_seconds INTEGER,
    ADD COLUMN IF NOT EXISTS enter_boost_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS enter_boost_seconds INTEGER NOT NULL DEFAULT 600,
    ADD COLUMN IF NOT EXISTS enter_location_interval_seconds INTEGER NOT NULL DEFAULT 10,
    ADD COLUMN IF NOT EXISTS enter_sync_interval_seconds INTEGER NOT NULL DEFAULT 30,
    ADD COLUMN IF NOT EXISTS exit_boost_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS exit_boost_seconds INTEGER NOT NULL DEFAULT 600,
    ADD COLUMN IF NOT EXISTS exit_location_interval_seconds INTEGER NOT NULL DEFAULT 10,
    ADD COLUMN IF NOT EXISTS exit_sync_interval_seconds INTEGER NOT NULL DEFAULT 30,
    ADD COLUMN IF NOT EXISTS cooldown_seconds INTEGER NOT NULL DEFAULT 300;

CREATE TABLE IF NOT EXISTS device_schedules (
    id TEXT PRIMARY KEY,
    device_id TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    days SMALLINT[] NOT NULL DEFAULT '{}',
    start_minute SMALLINT NOT NULL CHECK (start_minute BETWEEN 0 AND 1439),
    end_minute SMALLINT NOT NULL CHECK (end_minute BETWEEN 0 AND 1439),
    priority INTEGER NOT NULL DEFAULT 0 CHECK (priority BETWEEN 0 AND 1000),
    location_interval_seconds INTEGER NOT NULL CHECK (location_interval_seconds BETWEEN 1 AND 86400),
    sync_interval_seconds INTEGER NOT NULL CHECK (sync_interval_seconds BETWEEN 1 AND 86400),
    version BIGINT NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS device_schedules_device_idx ON device_schedules (device_id);

CREATE TABLE IF NOT EXISTS device_overrides (
    device_id TEXT PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
    location_interval_seconds INTEGER NOT NULL CHECK (location_interval_seconds BETWEEN 1 AND 86400),
    sync_interval_seconds INTEGER NOT NULL CHECK (sync_interval_seconds BETWEEN 1 AND 86400),
    override_until TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_by TEXT NOT NULL DEFAULT '',
    source TEXT NOT NULL DEFAULT 'web'
);
