-- Modelo de datos: borrado lógico, archivo por resultado, predicciones por página
-- y eventos de procesamiento.
IF COL_LENGTH(N'dbo.result', N'deleted_at') IS NULL
    ALTER TABLE dbo.result ADD deleted_at datetime2(6) NULL;

ALTER TABLE dbo.result_file ADD CONSTRAINT uq_result_file_result_id UNIQUE (result_id, id);

ALTER TABLE dbo.result_item ADD result_file_id int NULL;

EXEC(N'
UPDATE item SET result_file_id = files.id
FROM dbo.result_item item
CROSS APPLY (VALUES (COALESCE(JSON_VALUE(item.data, ''$.nombre_archivo''), JSON_VALUE(item.data, ''$.filename'')))) payload(filename)
JOIN (
    SELECT result_id, filename COLLATE Latin1_General_100_BIN2 AS filename, MIN(id) AS id
    FROM dbo.result_file
    GROUP BY result_id, filename COLLATE Latin1_General_100_BIN2
    HAVING COUNT(*) = 1
) files ON files.result_id = item.result_id
       AND files.filename = payload.filename COLLATE Latin1_General_100_BIN2;
');

EXEC(N'
ALTER TABLE dbo.result_item ADD
    CONSTRAINT fk_result_item_file FOREIGN KEY (result_id, result_file_id) REFERENCES dbo.result_file (result_id, id),
    CONSTRAINT ck_result_item_file CHECK (result_file_id IS NULL OR result_id IS NOT NULL);
CREATE INDEX ix_result_item_file ON dbo.result_item (result_id, result_file_id);
');

-- Las tablas de detalle anteriores se derivan por completo de result_item.data.
DROP TRIGGER dbo.desd_sync_result_detail;
DROP VIEW dbo.desd_result_prediction_source;
DROP TABLE dbo.result_prediction;
DROP TABLE dbo.result_duplicate;

CREATE TABLE dbo.result_prediction (
    id bigint IDENTITY PRIMARY KEY,
    result_id int NOT NULL REFERENCES dbo.result(id),
    result_file_id int NOT NULL,
    pagina int NOT NULL,
    rotacion bit NOT NULL DEFAULT 0,
    rotacion_confianza_pct decimal(19, 8) NULL,
    inclinacion bit NOT NULL DEFAULT 0,
    inclinacion_confianza_pct decimal(19, 8) NULL,
    corte bit NOT NULL DEFAULT 0,
    corte_confianza_pct decimal(19, 8) NULL,
    legibilidad bit NOT NULL DEFAULT 0,
    legibilidad_confianza_pct decimal(19, 8) NULL,
    tiempo_inferencia decimal(19, 8) NULL,
    CONSTRAINT uq_result_prediction_page UNIQUE (result_id, result_file_id, pagina),
    CONSTRAINT fk_result_prediction_file FOREIGN KEY (result_id, result_file_id)
        REFERENCES dbo.result_file (result_id, id) ON DELETE CASCADE
);

CREATE TABLE dbo.result_duplicate (
    id bigint IDENTITY PRIMARY KEY,
    result_item_id int NOT NULL UNIQUE REFERENCES dbo.result_item(id) ON DELETE CASCADE,
    filename nvarchar(max) NOT NULL,
    pagina1 int NULL,
    pagina2 int NULL,
    similitud decimal(19, 8) NULL,
    message nvarchar(max) NULL
);

-- El análisis del JSON vive en funciones para que el trigger lo aplique a las
-- filas insertadas sin releer result_item, que provoca bloqueos entre workers.
DROP VIEW dbo.desd_result_duplicate_source;

EXEC(N'
CREATE FUNCTION dbo.desd_prediction_fields(@data nvarchar(max))
RETURNS TABLE AS RETURN
SELECT TRY_CONVERT(int, NULLIF(payload.pagina, N'''')) AS pagina,
       payload.modelo,
       TRY_CONVERT(decimal(19, 8), CASE
           WHEN RIGHT(raw.confianza, 1) <> N''%'' AND score.value BETWEEN 0 AND 1 THEN score.value * 100
           ELSE score.value END) AS confianza_pct,
       TRY_CONVERT(decimal(19, 8), TRY_CONVERT(float, NULLIF(payload.tiempo_inferencia, N''''))) AS tiempo_inferencia
FROM OPENJSON(CASE WHEN LEFT(LTRIM(@data), 1) = N''{'' THEN @data ELSE N''{}'' END) WITH (
    pagina nvarchar(max),
    modelo nvarchar(max),
    confianza nvarchar(max),
    tiempo_inferencia nvarchar(max)
) payload
CROSS APPLY (VALUES (LTRIM(RTRIM(payload.confianza)))) raw(confianza)
CROSS APPLY (VALUES (TRY_CONVERT(float, NULLIF(LTRIM(RTRIM(
    CASE WHEN RIGHT(raw.confianza, 1) = N''%''
         THEN LEFT(raw.confianza, LEN(raw.confianza) - 1) ELSE raw.confianza END)), N'''')))) score(value)
WHERE payload.modelo IN (N''rode'', N''tilde'', N''cude'', N''legibility'', N''blanco'')
  AND TRY_CONVERT(int, NULLIF(payload.pagina, N'''')) IS NOT NULL;
');

EXEC(N'
CREATE FUNCTION dbo.desd_duplicate_fields(@data nvarchar(max))
RETURNS TABLE AS RETURN
SELECT payload.filename,
       TRY_CONVERT(int, NULLIF(payload.pagina1, N'''')) AS pagina1,
       TRY_CONVERT(int, NULLIF(payload.pagina2, N'''')) AS pagina2,
       TRY_CONVERT(decimal(19, 8), TRY_CONVERT(float, NULLIF(payload.similitud, N''''))) AS similitud,
       payload.message
FROM OPENJSON(CASE WHEN LEFT(LTRIM(@data), 1) = N''{'' THEN @data ELSE N''{}'' END) WITH (
    filename nvarchar(max),
    nombre_archivo nvarchar(max),
    pagina1 nvarchar(max),
    pagina2 nvarchar(max),
    similitud nvarchar(max),
    message nvarchar(max)
) payload
WHERE payload.filename IS NOT NULL AND payload.nombre_archivo IS NULL;
');

EXEC(N'
CREATE VIEW dbo.desd_result_page_source AS
SELECT ri.result_id, ri.result_file_id, f.pagina,
       CONVERT(bit, MAX(CASE WHEN f.modelo = N''rode'' THEN 1 ELSE 0 END)) AS rotacion,
       MAX(CASE WHEN f.modelo = N''rode'' THEN f.confianza_pct END) AS rotacion_confianza_pct,
       CONVERT(bit, MAX(CASE WHEN f.modelo = N''tilde'' THEN 1 ELSE 0 END)) AS inclinacion,
       MAX(CASE WHEN f.modelo = N''tilde'' THEN f.confianza_pct END) AS inclinacion_confianza_pct,
       CONVERT(bit, MAX(CASE WHEN f.modelo = N''cude'' THEN 1 ELSE 0 END)) AS corte,
       MAX(CASE WHEN f.modelo = N''cude'' THEN f.confianza_pct END) AS corte_confianza_pct,
       CONVERT(bit, MAX(CASE WHEN f.modelo = N''legibility'' THEN 1 ELSE 0 END)) AS legibilidad,
       MAX(CASE WHEN f.modelo = N''legibility'' THEN f.confianza_pct END) AS legibilidad_confianza_pct,
       SUM(f.tiempo_inferencia) AS tiempo_inferencia
FROM dbo.result_item ri
CROSS APPLY dbo.desd_prediction_fields(ri.data) f
WHERE ri.result_file_id IS NOT NULL
GROUP BY ri.result_id, ri.result_file_id, f.pagina;
');

EXEC(N'
INSERT INTO dbo.result_prediction (result_id, result_file_id, pagina, rotacion, rotacion_confianza_pct,
    inclinacion, inclinacion_confianza_pct, corte, corte_confianza_pct, legibilidad, legibilidad_confianza_pct,
    tiempo_inferencia)
SELECT * FROM dbo.desd_result_page_source;
');

EXEC(N'
INSERT INTO dbo.result_duplicate (result_item_id, filename, pagina1, pagina2, similitud, message)
SELECT ri.id, f.filename, f.pagina1, f.pagina2, f.similitud, f.message
FROM dbo.result_item ri CROSS APPLY dbo.desd_duplicate_fields(ri.data) f;
');

EXEC(N'
CREATE TRIGGER dbo.desd_sync_result_detail ON dbo.result_item
AFTER INSERT, UPDATE AS
BEGIN
    SET NOCOUNT ON;
    IF NOT (UPDATE(data) OR UPDATE(result_file_id)) RETURN;
    DECLARE @is_update bit = CASE WHEN EXISTS (SELECT 1 FROM deleted) THEN 1 ELSE 0 END;

    IF @is_update = 1
        DELETE detail FROM dbo.result_duplicate detail JOIN deleted old ON old.id = detail.result_item_id;

    INSERT INTO dbo.result_duplicate (result_item_id, filename, pagina1, pagina2, similitud, message)
    SELECT item.id, f.filename, f.pagina1, f.pagina2, f.similitud, f.message
    FROM inserted item CROSS APPLY dbo.desd_duplicate_fields(item.data) f;

    IF @is_update = 1
    BEGIN
        -- Edición: se recalculan las páginas tocadas a partir de todos sus elementos.
        DECLARE @pages TABLE (result_id int, result_file_id int, pagina int,
                              PRIMARY KEY (result_id, result_file_id, pagina));
        INSERT INTO @pages
        SELECT DISTINCT changed.result_id, changed.result_file_id, f.pagina
        FROM (SELECT result_id, result_file_id, data FROM inserted
              UNION ALL SELECT result_id, result_file_id, data FROM deleted) changed
        CROSS APPLY dbo.desd_prediction_fields(changed.data) f
        WHERE changed.result_file_id IS NOT NULL;

        DELETE detail FROM dbo.result_prediction detail
        JOIN @pages p ON p.result_id = detail.result_id AND p.result_file_id = detail.result_file_id AND p.pagina = detail.pagina;

        INSERT INTO dbo.result_prediction (result_id, result_file_id, pagina, rotacion, rotacion_confianza_pct,
            inclinacion, inclinacion_confianza_pct, corte, corte_confianza_pct, legibilidad, legibilidad_confianza_pct,
            tiempo_inferencia)
        SELECT source.* FROM @pages p
        JOIN dbo.desd_result_page_source source
          ON source.result_id = p.result_id AND source.result_file_id = p.result_file_id AND source.pagina = p.pagina;
        RETURN;
    END;

    DECLARE @new TABLE (result_id int, result_file_id int, pagina int,
        rotacion bit, rotacion_pct decimal(19, 8), rotacion_t decimal(19, 8),
        inclinacion bit, inclinacion_pct decimal(19, 8), inclinacion_t decimal(19, 8),
        corte bit, corte_pct decimal(19, 8), corte_t decimal(19, 8),
        legibilidad bit, legibilidad_pct decimal(19, 8), legibilidad_t decimal(19, 8),
        otros_t decimal(19, 8), total_t decimal(19, 8),
        PRIMARY KEY (result_id, result_file_id, pagina));
    INSERT INTO @new
    SELECT item.result_id, item.result_file_id, f.pagina,
        MAX(CASE WHEN f.modelo = N''rode'' THEN 1 ELSE 0 END),
        MAX(CASE WHEN f.modelo = N''rode'' THEN f.confianza_pct END),
        SUM(CASE WHEN f.modelo = N''rode'' THEN f.tiempo_inferencia END),
        MAX(CASE WHEN f.modelo = N''tilde'' THEN 1 ELSE 0 END),
        MAX(CASE WHEN f.modelo = N''tilde'' THEN f.confianza_pct END),
        SUM(CASE WHEN f.modelo = N''tilde'' THEN f.tiempo_inferencia END),
        MAX(CASE WHEN f.modelo = N''cude'' THEN 1 ELSE 0 END),
        MAX(CASE WHEN f.modelo = N''cude'' THEN f.confianza_pct END),
        SUM(CASE WHEN f.modelo = N''cude'' THEN f.tiempo_inferencia END),
        MAX(CASE WHEN f.modelo = N''legibility'' THEN 1 ELSE 0 END),
        MAX(CASE WHEN f.modelo = N''legibility'' THEN f.confianza_pct END),
        SUM(CASE WHEN f.modelo = N''legibility'' THEN f.tiempo_inferencia END),
        SUM(CASE WHEN f.modelo = N''blanco'' THEN f.tiempo_inferencia END),
        SUM(f.tiempo_inferencia)
    FROM inserted item CROSS APPLY dbo.desd_prediction_fields(item.data) f
    WHERE item.result_file_id IS NOT NULL
    GROUP BY item.result_id, item.result_file_id, f.pagina;
    IF NOT EXISTS (SELECT 1 FROM @new) RETURN;

    -- El tiempo de un modelo ya registrado no se suma dos veces.
    UPDATE page SET
        rotacion = page.rotacion | n.rotacion,
        rotacion_confianza_pct = COALESCE(n.rotacion_pct, page.rotacion_confianza_pct),
        inclinacion = page.inclinacion | n.inclinacion,
        inclinacion_confianza_pct = COALESCE(n.inclinacion_pct, page.inclinacion_confianza_pct),
        corte = page.corte | n.corte,
        corte_confianza_pct = COALESCE(n.corte_pct, page.corte_confianza_pct),
        legibilidad = page.legibilidad | n.legibilidad,
        legibilidad_confianza_pct = COALESCE(n.legibilidad_pct, page.legibilidad_confianza_pct),
        tiempo_inferencia = COALESCE(page.tiempo_inferencia, 0)
            + CASE WHEN page.rotacion = 0 THEN COALESCE(n.rotacion_t, 0) ELSE 0 END
            + CASE WHEN page.inclinacion = 0 THEN COALESCE(n.inclinacion_t, 0) ELSE 0 END
            + CASE WHEN page.corte = 0 THEN COALESCE(n.corte_t, 0) ELSE 0 END
            + CASE WHEN page.legibilidad = 0 THEN COALESCE(n.legibilidad_t, 0) ELSE 0 END
            + COALESCE(n.otros_t, 0)
    FROM @new n
    INNER LOOP JOIN dbo.result_prediction page WITH (UPDLOCK, FORCESEEK)
      ON page.result_id = n.result_id AND page.result_file_id = n.result_file_id AND page.pagina = n.pagina
    OPTION (FORCE ORDER);

    INSERT INTO dbo.result_prediction (result_id, result_file_id, pagina, rotacion, rotacion_confianza_pct,
        inclinacion, inclinacion_confianza_pct, corte, corte_confianza_pct, legibilidad, legibilidad_confianza_pct,
        tiempo_inferencia)
    SELECT n.result_id, n.result_file_id, n.pagina, n.rotacion, n.rotacion_pct, n.inclinacion, n.inclinacion_pct,
           n.corte, n.corte_pct, n.legibilidad, n.legibilidad_pct, n.total_t
    FROM @new n
    WHERE NOT EXISTS (SELECT 1 FROM dbo.result_prediction page WITH (FORCESEEK)
                      WHERE page.result_id = n.result_id AND page.result_file_id = n.result_file_id AND page.pagina = n.pagina);
END;
');

ALTER TABLE dbo.activity_event ALTER COLUMN http_status smallint NULL;

ALTER TABLE dbo.activity_event ADD
    event_source varchar(16) NOT NULL CONSTRAINT df_activity_source DEFAULT 'HTTP',
    result_id int NULL,
    result_file_id int NULL,
    page_number int NULL,
    model_name varchar(64) NULL,
    processing_stage varchar(32) NULL,
    attempt_number int NULL,
    message_id nvarchar(250) NULL,
    error_code varchar(64) NULL;

EXEC(N'
ALTER TABLE dbo.activity_event ADD
    CONSTRAINT ck_activity_source CHECK (event_source IN (''HTTP'', ''PROCESSING'')),
    CONSTRAINT ck_activity_http CHECK (event_source <> ''HTTP'' OR http_status IS NOT NULL),
    CONSTRAINT ck_activity_file CHECK (result_file_id IS NULL OR result_id IS NOT NULL),
    CONSTRAINT fk_activity_result FOREIGN KEY (result_id) REFERENCES dbo.result (id),
    CONSTRAINT fk_activity_file FOREIGN KEY (result_id, result_file_id) REFERENCES dbo.result_file (result_id, id);
CREATE INDEX ix_activity_result ON dbo.activity_event (result_id, result_file_id);

UPDATE event SET result_id = result.id
FROM dbo.activity_event event
JOIN dbo.result result ON result.collection_id = event.target_id COLLATE Latin1_General_100_BIN2
WHERE event.action IN (''audit_upload'', ''duplicate_upload'', ''task_deleted'', ''csv_requested'', ''metadata_csv_requested'');
');
