CREATE TABLE targets (
    hostname VARCHAR(255) NOT NULL UNIQUE,
    root_domain VARCHAR(255) NOT NULL,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE dns_records (
    hostname VARCHAR(255) NOT NULL,
    record_type VARCHAR(50) NOT NULL,
    record_value TEXT NOT NULL,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (hostname, record_type, record_value)
);

CREATE TABLE http_probes (
    hostname VARCHAR(255) NOT NULL,
    status_code INTEGER,
    content_type VARCHAR(255),
    response_size_bytes BIGINT,
    raw_response_path TEXT,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    title TEXT
);

CREATE TABLE technologies (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    hostname VARCHAR(255) NOT NULL,
    name VARCHAR(255) NOT NULL,
    version VARCHAR(100),
    category VARCHAR(100),
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    UNIQUE NULLS NOT DISTINCT (hostname, name, version)
);

CREATE TABLE discovered_urls (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    url TEXT NOT NULL UNIQUE,
    hostname VARCHAR(255) NOT NULL,
    status_code INTEGER,
    content_type VARCHAR(255),
    response_size_bytes BIGINT,
    raw_response_path TEXT,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username VARCHAR(255) NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    api_key TEXT UNIQUE,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);

-- Indexes for listing and searching targets.
CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE INDEX IF NOT EXISTS targets_created_at_idx ON targets ((COALESCE(created_at, '-infinity')) DESC, hostname DESC);
CREATE INDEX IF NOT EXISTS targets_text_idx ON targets USING gin (hostname gin_trgm_ops, root_domain gin_trgm_ops);

CREATE INDEX IF NOT EXISTS dns_records_type_idx ON dns_records (record_type);
CREATE INDEX IF NOT EXISTS dns_records_value_idx ON dns_records USING gin (record_value gin_trgm_ops);

CREATE INDEX IF NOT EXISTS http_probes_latest_idx ON http_probes (hostname, created_at DESC);
CREATE INDEX IF NOT EXISTS http_probes_status_idx ON http_probes (status_code);
CREATE INDEX IF NOT EXISTS http_probes_size_idx ON http_probes (response_size_bytes);
CREATE INDEX IF NOT EXISTS http_probes_text_idx ON http_probes USING gin (content_type gin_trgm_ops, title gin_trgm_ops);

CREATE INDEX IF NOT EXISTS technologies_text_idx ON technologies USING gin (name gin_trgm_ops, version gin_trgm_ops, category gin_trgm_ops);
