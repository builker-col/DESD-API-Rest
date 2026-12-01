CREATE TABLE IF NOT EXISTS activity_event (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    occurred_at timestamptz NOT NULL DEFAULT now(),
    actor_id integer NOT NULL,
    actor_name varchar(250) NOT NULL,
    action varchar(40) NOT NULL,
    target_id varchar(250) NOT NULL DEFAULT '',
    http_status smallint NOT NULL CHECK (http_status BETWEEN 200 AND 599)
);

CREATE INDEX IF NOT EXISTS ix_activity_actor_id ON activity_event (actor_id, id DESC);
CREATE INDEX IF NOT EXISTS ix_result_created_at ON result (created_at);
CREATE INDEX IF NOT EXISTS ix_result_user_created_at ON result (user_id, created_at);
CREATE INDEX IF NOT EXISTS ix_result_status_result_id ON result_status (result_id);
