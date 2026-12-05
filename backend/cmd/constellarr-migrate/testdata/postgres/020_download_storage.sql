CREATE TABLE download_storage (
    id boolean PRIMARY KEY DEFAULT true CHECK (id),
    retention_hours integer NOT NULL DEFAULT 0 CHECK (retention_hours BETWEEN 0 AND 8760),
    reserve_bytes bigint NOT NULL DEFAULT 1073741824 CHECK (reserve_bytes BETWEEN 0 AND 1099511627776),
    updated_at timestamptz NOT NULL DEFAULT now()
);

INSERT INTO download_storage (id) VALUES (true) ON CONFLICT (id) DO NOTHING;
