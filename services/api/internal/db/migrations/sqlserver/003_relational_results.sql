IF OBJECT_ID(N'dbo.result_prediction', N'U') IS NULL
    CREATE TABLE dbo.result_prediction (
        result_item_id int PRIMARY KEY REFERENCES dbo.result_item(id) ON DELETE CASCADE,
        nombre_archivo nvarchar(max) NOT NULL,
        pagina int NULL,
        modelo nvarchar(max) NULL,
        nombre_clase nvarchar(max) NULL,
        confianza_pct decimal(19, 8) NULL,
        tiempo_inferencia float NULL
    );

IF OBJECT_ID(N'dbo.result_duplicate', N'U') IS NULL
    CREATE TABLE dbo.result_duplicate (
        result_item_id int PRIMARY KEY REFERENCES dbo.result_item(id) ON DELETE CASCADE,
        filename nvarchar(max) NOT NULL,
        pagina1 int NULL,
        pagina2 int NULL,
        similitud float NULL,
        message nvarchar(max) NULL
    );

EXEC(N'
CREATE OR ALTER VIEW dbo.desd_result_prediction_source AS
SELECT ri.id AS result_item_id, payload.nombre_archivo,
       TRY_CONVERT(int, NULLIF(payload.pagina, N'''')) AS pagina,
       payload.modelo, payload.nombre_clase,
       TRY_CONVERT(decimal(19, 8), CASE
           WHEN RIGHT(raw.confianza, 1) <> N''%'' AND score.value BETWEEN 0 AND 1 THEN score.value * 100
           ELSE score.value END) AS confianza_pct,
       TRY_CONVERT(float, NULLIF(payload.tiempo_inferencia, N'''')) AS tiempo_inferencia
FROM dbo.result_item ri
CROSS APPLY OPENJSON(ri.data) WITH (
    nombre_archivo nvarchar(max),
    pagina nvarchar(max),
    modelo nvarchar(max),
    nombre_clase nvarchar(max),
    confianza nvarchar(max),
    tiempo_inferencia nvarchar(max)
) payload
CROSS APPLY (VALUES (LTRIM(RTRIM(payload.confianza)))) raw(confianza)
CROSS APPLY (VALUES (TRY_CONVERT(float, NULLIF(LTRIM(RTRIM(
    CASE WHEN RIGHT(raw.confianza, 1) = N''%''
         THEN LEFT(raw.confianza, LEN(raw.confianza) - 1) ELSE raw.confianza END)), N'''')))) score(value)
WHERE SUBSTRING(ri.data, PATINDEX(N''%[^ '' + NCHAR(9) + NCHAR(10) + NCHAR(13) + N'']%'', ri.data), 1) = N''{'' AND payload.nombre_archivo IS NOT NULL;
');

EXEC(N'
CREATE OR ALTER VIEW dbo.desd_result_duplicate_source AS
SELECT ri.id AS result_item_id, payload.filename,
       TRY_CONVERT(int, NULLIF(payload.pagina1, N'''')) AS pagina1,
       TRY_CONVERT(int, NULLIF(payload.pagina2, N'''')) AS pagina2,
       TRY_CONVERT(float, NULLIF(payload.similitud, N'''')) AS similitud,
       payload.message
FROM dbo.result_item ri
CROSS APPLY OPENJSON(ri.data) WITH (
    filename nvarchar(max),
    nombre_archivo nvarchar(max),
    pagina1 nvarchar(max),
    pagina2 nvarchar(max),
    similitud nvarchar(max),
    message nvarchar(max)
) payload
WHERE SUBSTRING(ri.data, PATINDEX(N''%[^ '' + NCHAR(9) + NCHAR(10) + NCHAR(13) + N'']%'', ri.data), 1) = N''{''
  AND payload.filename IS NOT NULL AND payload.nombre_archivo IS NULL;
');

EXEC(N'
CREATE OR ALTER TRIGGER dbo.desd_sync_result_detail ON dbo.result_item
AFTER INSERT, UPDATE AS
BEGIN
    SET NOCOUNT ON;
    IF NOT UPDATE(data) RETURN;

    DELETE detail FROM dbo.result_prediction detail JOIN deleted old ON old.id = detail.result_item_id;
    DELETE detail FROM dbo.result_duplicate detail JOIN deleted old ON old.id = detail.result_item_id;

    INSERT INTO dbo.result_prediction
    SELECT source.* FROM dbo.desd_result_prediction_source source JOIN inserted item ON item.id = source.result_item_id;

    INSERT INTO dbo.result_duplicate
    SELECT source.* FROM dbo.desd_result_duplicate_source source JOIN inserted item ON item.id = source.result_item_id;
END;
');

INSERT INTO dbo.result_prediction
SELECT source.* FROM dbo.desd_result_prediction_source source
WHERE NOT EXISTS (SELECT 1 FROM dbo.result_prediction detail WHERE detail.result_item_id = source.result_item_id);

INSERT INTO dbo.result_duplicate
SELECT source.* FROM dbo.desd_result_duplicate_source source
WHERE NOT EXISTS (SELECT 1 FROM dbo.result_duplicate detail WHERE detail.result_item_id = source.result_item_id);
