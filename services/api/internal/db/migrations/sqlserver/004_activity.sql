CREATE TABLE dbo.activity_event (
    id bigint IDENTITY PRIMARY KEY,
    occurred_at datetime2(6) NOT NULL DEFAULT SYSUTCDATETIME(),
    actor_id int NOT NULL,
    actor_name nvarchar(250) NOT NULL,
    action varchar(40) NOT NULL,
    target_id nvarchar(250) NOT NULL DEFAULT '',
    http_status smallint NOT NULL CHECK (http_status BETWEEN 200 AND 599)
);

CREATE INDEX ix_activity_actor_id ON dbo.activity_event (actor_id, id DESC);
CREATE INDEX ix_result_created_at ON dbo.result (created_at);
CREATE INDEX ix_result_user_created_at ON dbo.result (user_id, created_at);
