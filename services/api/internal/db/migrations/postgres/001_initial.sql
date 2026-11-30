DO $$ BEGIN
    CREATE TYPE resultstatusenum AS ENUM ('UPLOADING', 'PENDING', 'RUNNING', 'COMPLETED', 'FAILED');
EXCEPTION WHEN duplicate_object THEN null;
END $$;

CREATE TABLE IF NOT EXISTS "user" (
    id SERIAL PRIMARY KEY,
    username VARCHAR(250) NOT NULL UNIQUE,
    password VARCHAR(250) NOT NULL,
    role VARCHAR(50) NOT NULL DEFAULT 'user',
    is_admin BOOLEAN NOT NULL DEFAULT FALSE,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMP WITHOUT TIME ZONE NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMP WITHOUT TIME ZONE NOT NULL DEFAULT NOW()
);

ALTER TABLE "user"
ADD COLUMN IF NOT EXISTS role VARCHAR(50) NOT NULL DEFAULT 'user';

UPDATE "user" SET role = 'admin' WHERE is_admin = TRUE AND role <> 'admin';

UPDATE "user" SET is_admin = TRUE WHERE role = 'admin' AND is_admin = FALSE;

CREATE INDEX IF NOT EXISTS ix_user_username ON "user" (username);

CREATE INDEX IF NOT EXISTS ix_user_role ON "user" (role);

CREATE TABLE IF NOT EXISTS encargado_users (
    encargado_id INTEGER NOT NULL REFERENCES "user"(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES "user"(id) ON DELETE CASCADE,
    created_at TIMESTAMP WITHOUT TIME ZONE NOT NULL DEFAULT NOW(),
    PRIMARY KEY (encargado_id, user_id),
    CHECK (encargado_id <> user_id)
);

CREATE INDEX IF NOT EXISTS ix_encargado_users_encargado_id ON encargado_users (encargado_id);

CREATE INDEX IF NOT EXISTS ix_encargado_users_user_id ON encargado_users (user_id);

CREATE TABLE IF NOT EXISTS allowed_ips (
    id SERIAL PRIMARY KEY,
    ip VARCHAR(250) NOT NULL UNIQUE,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMP WITHOUT TIME ZONE NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMP WITHOUT TIME ZONE NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS result (
    id SERIAL PRIMARY KEY,
    collection_id VARCHAR(250) NOT NULL,
    user_id INTEGER NOT NULL REFERENCES "user"(id),
    created_at TIMESTAMP WITHOUT TIME ZONE NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMP WITHOUT TIME ZONE NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS ix_result_collection_id ON result (collection_id);

CREATE INDEX IF NOT EXISTS ix_result_user_id ON result (user_id);

CREATE TABLE IF NOT EXISTS result_status (
    id SERIAL PRIMARY KEY,
    result_id INTEGER NOT NULL REFERENCES result(id),
    status resultstatusenum NOT NULL DEFAULT 'UPLOADING',
    total_files INTEGER,
    total_files_processed INTEGER DEFAULT 0,
    total_items_expected INTEGER,
    total_items_processed INTEGER NOT NULL DEFAULT 0,
    models VARCHAR(250),
    current_file VARCHAR(250),
    last_updated TIMESTAMP WITHOUT TIME ZONE NOT NULL DEFAULT NOW()
);

ALTER TABLE result_status
ADD COLUMN IF NOT EXISTS total_items_expected INTEGER,
ADD COLUMN IF NOT EXISTS total_items_processed INTEGER NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS result_item (
    id SERIAL PRIMARY KEY,
    result_id INTEGER REFERENCES result(id) ON DELETE CASCADE,
    task_id VARCHAR(250) NOT NULL,
    data JSONB NOT NULL,
    created_at TIMESTAMP WITHOUT TIME ZONE NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS ix_result_item_result_id ON result_item (result_id);

CREATE INDEX IF NOT EXISTS ix_result_item_task_id ON result_item (task_id);

CREATE TABLE IF NOT EXISTS result_file (
    id SERIAL PRIMARY KEY,
    result_id INTEGER NOT NULL REFERENCES result(id) ON DELETE CASCADE,
    task_id VARCHAR(250) NOT NULL,
    filename VARCHAR(500) NOT NULL,
    file_path TEXT NOT NULL DEFAULT '',
    source VARCHAR(50) NOT NULL DEFAULT 'api',
    pages INTEGER NOT NULL DEFAULT 0,
    size_bytes BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMP WITHOUT TIME ZONE NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS ix_result_file_result_id ON result_file (result_id);

CREATE INDEX IF NOT EXISTS ix_result_file_task_id ON result_file (task_id);
