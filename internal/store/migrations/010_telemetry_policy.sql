ALTER TABLE device_telemetry
    ADD COLUMN IF NOT EXISTS effective_policy_source TEXT
        CHECK (effective_policy_source IN ('manual', 'zone_boost', 'schedule', 'zone_steady', 'base')),
    ADD COLUMN IF NOT EXISTS effective_location_interval_seconds INTEGER
        CHECK (effective_location_interval_seconds BETWEEN 1 AND 86400),
    ADD COLUMN IF NOT EXISTS effective_sync_interval_seconds INTEGER
        CHECK (effective_sync_interval_seconds BETWEEN 1 AND 86400),
    ADD COLUMN IF NOT EXISTS active_schedule_id TEXT,
    ADD COLUMN IF NOT EXISTS active_zone_id TEXT,
    ADD COLUMN IF NOT EXISTS inside_allowed_area BOOLEAN,
    ADD COLUMN IF NOT EXISTS safety_cap_applied BOOLEAN,
    ADD COLUMN IF NOT EXISTS manual_override_until TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS next_policy_change_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS next_policy_change_reason TEXT
        CHECK (char_length(next_policy_change_reason) <= 64),
    ADD COLUMN IF NOT EXISTS policy_capabilities TEXT[];
