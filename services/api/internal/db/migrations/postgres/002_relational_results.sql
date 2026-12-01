CREATE TABLE IF NOT EXISTS result_prediction (
    result_item_id integer PRIMARY KEY REFERENCES result_item(id) ON DELETE CASCADE,
    nombre_archivo text NOT NULL,
    pagina integer,
    modelo text,
    nombre_clase text,
    confianza_pct numeric,
    tiempo_inferencia numeric
);

CREATE TABLE IF NOT EXISTS result_duplicate (
    result_item_id integer PRIMARY KEY REFERENCES result_item(id) ON DELETE CASCADE,
    filename text NOT NULL,
    pagina1 integer,
    pagina2 integer,
    similitud numeric,
    message text
);

CREATE OR REPLACE FUNCTION desd_result_int(value text) RETURNS integer
LANGUAGE plpgsql IMMUTABLE STRICT AS $$
BEGIN
    RETURN value::integer;
EXCEPTION WHEN invalid_text_representation OR numeric_value_out_of_range THEN
    RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION desd_result_number(value text) RETURNS numeric
LANGUAGE plpgsql IMMUTABLE STRICT AS $$
BEGIN
    IF value !~ '^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?$' THEN
        RETURN NULL;
    END IF;
    RETURN value::numeric;
EXCEPTION WHEN numeric_value_out_of_range OR invalid_text_representation THEN
    RETURN NULL;
END;
$$;

CREATE OR REPLACE VIEW desd_result_prediction_source AS
SELECT ri.id AS result_item_id, ri.data->>'nombre_archivo' AS nombre_archivo,
       desd_result_int(ri.data->>'pagina') AS pagina,
       ri.data->>'modelo' AS modelo, ri.data->>'nombre_clase' AS nombre_clase,
       CASE WHEN right(raw.confianza, 1) <> '%' AND score.value BETWEEN 0 AND 1
            THEN score.value * 100 ELSE score.value END AS confianza_pct,
       desd_result_number(btrim(ri.data->>'tiempo_inferencia')) AS tiempo_inferencia
FROM result_item ri
CROSS JOIN LATERAL (SELECT btrim(ri.data->>'confianza') AS confianza) raw
CROSS JOIN LATERAL (SELECT desd_result_number(btrim(regexp_replace(raw.confianza, '%$', ''))) AS value) score
WHERE jsonb_typeof(ri.data->'nombre_archivo') = 'string';

CREATE OR REPLACE VIEW desd_result_duplicate_source AS
SELECT ri.id AS result_item_id, ri.data->>'filename' AS filename,
       desd_result_int(ri.data->>'pagina1') AS pagina1,
       desd_result_int(ri.data->>'pagina2') AS pagina2,
       desd_result_number(btrim(ri.data->>'similitud')) AS similitud,
       ri.data->>'message' AS message
FROM result_item ri
WHERE jsonb_typeof(ri.data->'filename') = 'string'
  AND jsonb_typeof(ri.data->'nombre_archivo') IS DISTINCT FROM 'string';

CREATE OR REPLACE FUNCTION desd_sync_result_detail() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    -- Existing writers only insert. Rebuild the detail when a legacy writer edits data.
    IF TG_OP = 'UPDATE' THEN
        DELETE FROM result_prediction WHERE result_item_id = NEW.id;
        DELETE FROM result_duplicate WHERE result_item_id = NEW.id;
    END IF;
    INSERT INTO result_prediction SELECT * FROM desd_result_prediction_source WHERE result_item_id = NEW.id;
    INSERT INTO result_duplicate SELECT * FROM desd_result_duplicate_source WHERE result_item_id = NEW.id;
    RETURN NULL;
END;
$$;

DROP TRIGGER IF EXISTS desd_sync_result_detail ON result_item;
CREATE TRIGGER desd_sync_result_detail
AFTER INSERT OR UPDATE OF data ON result_item
FOR EACH ROW EXECUTE FUNCTION desd_sync_result_detail();

INSERT INTO result_prediction SELECT * FROM desd_result_prediction_source
ON CONFLICT (result_item_id) DO NOTHING;

INSERT INTO result_duplicate SELECT * FROM desd_result_duplicate_source
ON CONFLICT (result_item_id) DO NOTHING;
