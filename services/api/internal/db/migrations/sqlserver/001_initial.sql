CREATE TABLE dbo.[user] (
    id int IDENTITY PRIMARY KEY,
    username nvarchar(250) COLLATE Latin1_General_100_BIN2 NOT NULL UNIQUE,
    password varchar(250) NOT NULL,
    role varchar(50) COLLATE Latin1_General_100_BIN2 NOT NULL DEFAULT 'user',
    is_admin bit NOT NULL DEFAULT 0,
    is_active bit NOT NULL DEFAULT 1,
    created_at datetime2(6) NOT NULL DEFAULT SYSUTCDATETIME(),
    updated_at datetime2(6) NOT NULL DEFAULT SYSUTCDATETIME()
);
CREATE INDEX ix_user_role ON dbo.[user] (role);

CREATE TABLE dbo.encargado_users (
    encargado_id int NOT NULL REFERENCES dbo.[user](id),
    user_id int NOT NULL REFERENCES dbo.[user](id),
    created_at datetime2(6) NOT NULL DEFAULT SYSUTCDATETIME(),
    PRIMARY KEY (encargado_id, user_id),
    CHECK (encargado_id <> user_id)
);
CREATE INDEX ix_encargado_users_user_id ON dbo.encargado_users (user_id);

CREATE TABLE dbo.allowed_ips (
    id int IDENTITY PRIMARY KEY,
    ip nvarchar(250) COLLATE Latin1_General_100_BIN2 NOT NULL UNIQUE,
    is_active bit NOT NULL DEFAULT 1,
    created_at datetime2(6) NOT NULL DEFAULT SYSUTCDATETIME(),
    updated_at datetime2(6) NOT NULL DEFAULT SYSUTCDATETIME()
);

CREATE TABLE dbo.result (
    id int IDENTITY PRIMARY KEY,
    collection_id nvarchar(250) COLLATE Latin1_General_100_BIN2 NOT NULL UNIQUE,
    user_id int NOT NULL REFERENCES dbo.[user](id),
    created_at datetime2(6) NOT NULL DEFAULT SYSUTCDATETIME(),
    updated_at datetime2(6) NOT NULL DEFAULT SYSUTCDATETIME()
);
CREATE INDEX ix_result_user_id ON dbo.result (user_id);

CREATE TABLE dbo.result_status (
    id int IDENTITY PRIMARY KEY,
    result_id int NOT NULL UNIQUE REFERENCES dbo.result(id),
    status varchar(16) COLLATE Latin1_General_100_BIN2 NOT NULL DEFAULT 'UPLOADING',
    total_files int NULL,
    total_files_processed int NULL DEFAULT 0,
    total_items_expected int NULL,
    total_items_processed int NOT NULL DEFAULT 0,
    models nvarchar(250) NULL,
    current_file nvarchar(250) NULL,
    last_updated datetime2(6) NOT NULL DEFAULT SYSUTCDATETIME(),
    CHECK (status IN ('UPLOADING', 'PENDING', 'RUNNING', 'COMPLETED', 'FAILED'))
);

CREATE TABLE dbo.result_item (
    id int IDENTITY PRIMARY KEY,
    result_id int NULL REFERENCES dbo.result(id) ON DELETE CASCADE,
    task_id nvarchar(250) COLLATE Latin1_General_100_BIN2 NOT NULL,
    data nvarchar(max) NOT NULL CHECK (ISJSON(data) = 1),
    created_at datetime2(6) NOT NULL DEFAULT SYSUTCDATETIME()
);
CREATE INDEX ix_result_item_result_id ON dbo.result_item (result_id);
CREATE INDEX ix_result_item_task_id ON dbo.result_item (task_id, id);

CREATE TABLE dbo.result_file (
    id int IDENTITY PRIMARY KEY,
    result_id int NOT NULL REFERENCES dbo.result(id) ON DELETE CASCADE,
    task_id nvarchar(250) COLLATE Latin1_General_100_BIN2 NOT NULL,
    filename nvarchar(500) NOT NULL,
    file_path nvarchar(max) NOT NULL DEFAULT '',
    source varchar(50) NOT NULL DEFAULT 'api',
    pages int NOT NULL DEFAULT 0,
    size_bytes bigint NOT NULL DEFAULT 0,
    created_at datetime2(6) NOT NULL DEFAULT SYSUTCDATETIME()
);
CREATE INDEX ix_result_file_result_id ON dbo.result_file (result_id);
CREATE INDEX ix_result_file_task_id ON dbo.result_file (task_id);
