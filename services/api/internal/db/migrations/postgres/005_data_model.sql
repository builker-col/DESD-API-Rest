-- Modelo de datos: borrado lógico, archivo por resultado, predicciones por página
-- y eventos de procesamiento.
ALTER TABLE result ADD COLUMN IF NOT EXISTS deleted_at timestamp without time zone;

DROP INDEX IF EXISTS ix_result_collection_id;
ALTER TABLE result ADD CONSTRAINT uq_result_collection_id UNIQUE (collection_id);

DROP INDEX IF EXISTS ix_result_status_result_id;
ALTER TABLE result_status ADD CONSTRAINT uq_result_status_result_id UNIQUE (result_id);

ALTER TABLE result_file ADD CONSTRAINT uq_result_file_result_id UNIQUE (result_id, id);

ALTER TABLE result_item ADD COLUMN result_file_id integer;

UPDATE result_item item SET result_file_id = files.id
FROM (
    SELECT result_id, filename, MIN(id) AS id
    FROM result_file
    GROUP BY result_id, filename
    HAVING COUNT(*) = 1
) files
WHERE files.result_id = item.result_id
  AND files.filename = COALESCE(item.data->>'nombre_archivo', item.data->>'filename');

ALTER TABLE result_item
    ADD CONSTRAINT fk_result_item_file FOREIGN KEY (result_id, result_file_id) REFERENCES result_file (result_id, id),
    ADD CONSTRAINT ck_result_item_file CHECK (result_file_id IS NULL OR result_id IS NOT NULL);
CREATE INDEX ix_result_item_file ON result_item (result_id, result_file_id);

-- Las tablas de detalle anteriores se derivan por completo de result_item.data.
DROP TRIGGER IF EXISTS desd_sync_result_detail ON result_item;
DROP VIEW desd_result_prediction_source;
DROP TABLE result_prediction;
DROP TABLE result_duplicate;

CREATE TABLE result_prediction (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    result_id integer NOT NULL REFERENCES result(id),
    result_file_id integer NOT NULL,
    pagina integer NOT NULL,
    rotacion bit(1) NOT NULL DEFAULT B'0',
    rotacion_confianza_pct numeric,
    inclinacion bit(1) NOT NULL DEFAULT B'0',
    inclinacion_confianza_pct numeric,
    corte bit(1) NOT NULL DEFAULT B'0',
    corte_confianza_pct numeric,
    legibilidad bit(1) NOT NULL DEFAULT B'0',
    legibilidad_confianza_pct numeric,
    tiempo_inferencia numeric,
    CONSTRAINT uq_result_prediction_page UNIQUE (result_id, result_file_id, pagina),
    CONSTRAINT fk_result_prediction_file FOREIGN KEY (result_id, result_file_id)
        REFERENCES result_file (result_id, id) ON DELETE CASCADE
);

CREATE TABLE result_duplicate (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    result_item_id integer NOT NULL UNIQUE REFERENCES result_item(id) ON DELETE CASCADE,
    filename text NOT NULL,
    pagina1 integer,
    pagina2 integer,
    similitud numeric,
    message text
);

CREATE VIEW desd_result_prediction_source AS
SELECT ri.id AS result_item_id, ri.result_id, ri.result_file_id,
       desd_result_int(ri.data->>'pagina') AS pagina,
       ri.data->>'modelo' AS modelo,
       CASE WHEN right(raw.confianza, 1) <> '%' AND score.value BETWEEN 0 AND 1
            THEN score.value * 100 ELSE score.value END AS confianza_pct,
       desd_result_number(btrim(ri.data->>'tiempo_inferencia')) AS tiempo_inferencia
FROM result_item ri
CROSS JOIN LATERAL (SELECT btrim(ri.data->>'confianza') AS confianza) raw
CROSS JOIN LATERAL (SELECT desd_result_number(btrim(regexp_replace(raw.confianza, '%$', ''))) AS value) score
WHERE ri.result_file_id IS NOT NULL
  AND ri.data->>'modelo' IN ('rode', 'tilde', 'cude', 'legibility', 'blanco')
  AND desd_result_int(ri.data->>'pagina') IS NOT NULL;

CREATE VIEW desd_result_page_source AS
SELECT result_id, result_file_id, pagina,
       CASE WHEN bool_or(modelo = 'rode') THEN B'1' ELSE B'0' END AS rotacion,
       MAX(confianza_pct) FILTER (WHERE modelo = 'rode') AS rotacion_confianza_pct,
       CASE WHEN bool_or(modelo = 'tilde') THEN B'1' ELSE B'0' END AS inclinacion,
       MAX(confianza_pct) FILTER (WHERE modelo = 'tilde') AS inclinacion_confianza_pct,
       CASE WHEN bool_or(modelo = 'cude') THEN B'1' ELSE B'0' END AS corte,
       MAX(confianza_pct) FILTER (WHERE modelo = 'cude') AS corte_confianza_pct,
       CASE WHEN bool_or(modelo = 'legibility') THEN B'1' ELSE B'0' END AS legibilidad,
       MAX(confianza_pct) FILTER (WHERE modelo = 'legibility') AS legibilidad_confianza_pct,
       SUM(tiempo_inferencia) AS tiempo_inferencia
FROM desd_result_prediction_source
GROUP BY result_id, result_file_id, pagina;

CREATE OR REPLACE FUNCTION desd_refresh_result_page(p_result integer, p_file integer, p_page integer)
RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    IF p_result IS NULL OR p_file IS NULL OR p_page IS NULL THEN
        RETURN;
    END IF;
    DELETE FROM result_prediction WHERE result_id = p_result AND result_file_id = p_file AND pagina = p_page;
    INSERT INTO result_prediction (result_id, result_file_id, pagina, rotacion, rotacion_confianza_pct,
        inclinacion, inclinacion_confianza_pct, corte, corte_confianza_pct, legibilidad, legibilidad_confianza_pct,
        tiempo_inferencia)
    SELECT * FROM desd_result_page_source
    WHERE result_id = p_result AND result_file_id = p_file AND pagina = p_page
    ON CONFLICT (result_id, result_file_id, pagina) DO NOTHING;
END;
$$;

CREATE OR REPLACE FUNCTION desd_sync_result_detail() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' THEN
        DELETE FROM result_duplicate WHERE result_item_id = NEW.id;
    END IF;
    INSERT INTO result_duplicate (result_item_id, filename, pagina1, pagina2, similitud, message)
    SELECT * FROM desd_result_duplicate_source WHERE result_item_id = NEW.id;

    IF TG_OP = 'UPDATE' THEN
        PERFORM desd_refresh_result_page(OLD.result_id, OLD.result_file_id, desd_result_int(OLD.data->>'pagina'));
        PERFORM desd_refresh_result_page(NEW.result_id, NEW.result_file_id, desd_result_int(NEW.data->>'pagina'));
        RETURN NULL;
    END IF;

    -- El tiempo de un modelo ya registrado no se suma dos veces.
    INSERT INTO result_prediction AS page (result_id, result_file_id, pagina, rotacion, rotacion_confianza_pct,
        inclinacion, inclinacion_confianza_pct, corte, corte_confianza_pct, legibilidad, legibilidad_confianza_pct,
        tiempo_inferencia)
    SELECT result_id, result_file_id, pagina,
        CASE WHEN modelo = 'rode' THEN B'1' ELSE B'0' END, CASE WHEN modelo = 'rode' THEN confianza_pct END,
        CASE WHEN modelo = 'tilde' THEN B'1' ELSE B'0' END, CASE WHEN modelo = 'tilde' THEN confianza_pct END,
        CASE WHEN modelo = 'cude' THEN B'1' ELSE B'0' END, CASE WHEN modelo = 'cude' THEN confianza_pct END,
        CASE WHEN modelo = 'legibility' THEN B'1' ELSE B'0' END, CASE WHEN modelo = 'legibility' THEN confianza_pct END,
        tiempo_inferencia
    FROM desd_result_prediction_source WHERE result_item_id = NEW.id
    ON CONFLICT (result_id, result_file_id, pagina) DO UPDATE SET
        rotacion = page.rotacion | excluded.rotacion,
        rotacion_confianza_pct = COALESCE(excluded.rotacion_confianza_pct, page.rotacion_confianza_pct),
        inclinacion = page.inclinacion | excluded.inclinacion,
        inclinacion_confianza_pct = COALESCE(excluded.inclinacion_confianza_pct, page.inclinacion_confianza_pct),
        corte = page.corte | excluded.corte,
        corte_confianza_pct = COALESCE(excluded.corte_confianza_pct, page.corte_confianza_pct),
        legibilidad = page.legibilidad | excluded.legibilidad,
        legibilidad_confianza_pct = COALESCE(excluded.legibilidad_confianza_pct, page.legibilidad_confianza_pct),
        tiempo_inferencia = CASE
            WHEN (page.rotacion & excluded.rotacion) | (page.inclinacion & excluded.inclinacion)
               | (page.corte & excluded.corte) | (page.legibilidad & excluded.legibilidad) = B'1'
            THEN page.tiempo_inferencia
            ELSE COALESCE(page.tiempo_inferencia, 0) + COALESCE(excluded.tiempo_inferencia, 0) END;
    RETURN NULL;
END;
$$;

INSERT INTO result_prediction (result_id, result_file_id, pagina, rotacion, rotacion_confianza_pct,
    inclinacion, inclinacion_confianza_pct, corte, corte_confianza_pct, legibilidad, legibilidad_confianza_pct,
    tiempo_inferencia)
SELECT * FROM desd_result_page_source;

INSERT INTO result_duplicate (result_item_id, filename, pagina1, pagina2, similitud, message)
SELECT * FROM desd_result_duplicate_source;

CREATE TRIGGER desd_sync_result_detail
AFTER INSERT OR UPDATE OF data, result_file_id ON result_item
FOR EACH ROW EXECUTE FUNCTION desd_sync_result_detail();

ALTER TABLE activity_event
    ALTER COLUMN http_status DROP NOT NULL,
    ADD COLUMN event_source varchar(16) NOT NULL DEFAULT 'HTTP' CHECK (event_source IN ('HTTP', 'PROCESSING')),
    ADD COLUMN result_id integer REFERENCES result(id),
    ADD COLUMN result_file_id integer,
    ADD COLUMN page_number integer,
    ADD COLUMN model_name varchar(64),
    ADD COLUMN processing_stage varchar(32),
    ADD COLUMN attempt_number integer,
    ADD COLUMN message_id varchar(250),
    ADD COLUMN error_code varchar(64);

ALTER TABLE activity_event
    ADD CONSTRAINT ck_activity_http CHECK (event_source <> 'HTTP' OR http_status IS NOT NULL),
    ADD CONSTRAINT ck_activity_file CHECK (result_file_id IS NULL OR result_id IS NOT NULL),
    ADD CONSTRAINT fk_activity_file FOREIGN KEY (result_id, result_file_id) REFERENCES result_file (result_id, id);
CREATE INDEX ix_activity_result ON activity_event (result_id, result_file_id);

UPDATE activity_event event SET result_id = result.id
FROM result
WHERE result.collection_id = event.target_id
  AND event.action IN ('audit_upload', 'duplicate_upload', 'task_deleted', 'csv_requested', 'metadata_csv_requested');
