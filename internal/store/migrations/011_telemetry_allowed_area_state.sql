ALTER TABLE device_telemetry
    ADD COLUMN IF NOT EXISTS allowed_area_state TEXT
        CHECK (allowed_area_state IN ('inside', 'outside', 'unknown', 'inactive'));
