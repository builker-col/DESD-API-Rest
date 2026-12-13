-- Modelo compacto de resultados: result_file (dup_revisado, carpeta),
-- result_page (1 fila por página) y result_duplicate (por archivo y par).
-- Reemplaza result_item (JSON), result_prediction y el trigger de sincronización.

DROP TRIGGER IF EXISTS dbo.desd_sync_result_detail;

ALTER TABLE dbo.result_file ADD
    dup_revisado bit NOT NULL CONSTRAINT df_result_file_dup_revisado DEFAULT 0,
    carpeta nvarchar(50) NULL;

EXEC(N'
CREATE INDEX ix_result_file_carpeta
    ON dbo.result_file (empresa_id, carpeta)
    WHERE carpeta IS NOT NULL;
');

-- Backfill de carpeta (número de caja = carpeta padre inmediata de file_path).
EXEC(N'
UPDATE rf
SET carpeta = CASE
    WHEN seg2.s = N'''' OR RIGHT(seg2.s, 1) = N'':'' THEN NULL
    ELSE LEFT(seg2.s, 50)
END
FROM dbo.result_file rf
CROSS APPLY (VALUES (REPLACE(LTRIM(RTRIM(rf.file_path)), N''\'', N''/''))) norm(p)
CROSS APPLY (VALUES (CASE
    WHEN CHARINDEX(N''/'', norm.p) > 0
    THEN LEFT(norm.p, LEN(norm.p) - CHARINDEX(N''/'', REVERSE(norm.p)))
    ELSE N'''' END)) dir1(d)
CROSS APPLY (VALUES (CASE
    WHEN dir1.d = N'''' THEN N''''
    WHEN CHARINDEX(N''/'', dir1.d) > 0
    THEN RIGHT(dir1.d, CHARINDEX(N''/'', REVERSE(dir1.d)) - 1)
    ELSE dir1.d END)) seg1(s)
CROSS APPLY (VALUES (CASE
    WHEN LOWER(seg1.s) LIKE N''%.zip'' AND CHARINDEX(N''/'', dir1.d) > 0
    THEN LEFT(dir1.d, LEN(dir1.d) - CHARINDEX(N''/'', REVERSE(dir1.d)))
    ELSE dir1.d END)) dir2(d)
CROSS APPLY (VALUES (CASE
    WHEN dir2.d = N'''' THEN N''''
    WHEN CHARINDEX(N''/'', dir2.d) > 0
    THEN RIGHT(dir2.d, CHARINDEX(N''/'', REVERSE(dir2.d)) - 1)
    ELSE dir2.d END)) seg2(s);
');

CREATE TABLE dbo.result_page (
    result_file_id int NOT NULL
        CONSTRAINT fk_result_page_file REFERENCES dbo.result_file (id) ON DELETE CASCADE,
    pagina int NOT NULL,
    es_rotado bit NOT NULL CONSTRAINT df_result_page_es_rotado DEFAULT 0,
    conf_rotacion decimal(5, 2) NULL,
    es_inclinado bit NOT NULL CONSTRAINT df_result_page_es_inclinado DEFAULT 0,
    conf_inclinacion decimal(5, 2) NULL,
    tiene_corte bit NOT NULL CONSTRAINT df_result_page_tiene_corte DEFAULT 0,
    conf_corte decimal(5, 2) NULL,
    es_ilegible bit NOT NULL CONSTRAINT df_result_page_es_ilegible DEFAULT 0,
    conf_legibilidad decimal(5, 2) NULL,
    es_blanco bit NOT NULL CONSTRAINT df_result_page_es_blanco DEFAULT 0,
    es_blanco_dudoso bit NOT NULL CONSTRAINT df_result_page_es_blanco_dudoso DEFAULT 0,
    conf_blanco decimal(5, 2) NULL,
    fallo bit NOT NULL CONSTRAINT df_result_page_fallo DEFAULT 0,
    tiempo_inferencia decimal(9, 4) NULL,
    CONSTRAINT pk_result_page PRIMARY KEY (result_file_id, pagina),
    CONSTRAINT ck_result_page_blanco_exclusivo CHECK (es_blanco = 0 OR es_blanco_dudoso = 0)
);

-- Migra predicciones desde result_item (enlazando también filas históricas con result_file_id NULL).
EXEC(N'
WITH unique_files AS (
    SELECT result_id,
           LOWER(filename) COLLATE Latin1_General_100_BIN2 AS fname,
           MIN(id) AS id
    FROM dbo.result_file
    GROUP BY result_id, LOWER(filename) COLLATE Latin1_General_100_BIN2
    HAVING COUNT(*) = 1
),
parsed AS (
    SELECT COALESCE(ri.result_file_id, uf.id) AS result_file_id,
           TRY_CONVERT(int, NULLIF(payload.pagina, N'''')) AS pagina,
           LOWER(LTRIM(RTRIM(payload.modelo))) AS modelo,
           LOWER(LTRIM(RTRIM(COALESCE(payload.nombre_clase, N'''')))) AS clase,
           TRY_CONVERT(decimal(5, 2), CASE
               WHEN pct.v IS NULL THEN NULL
               WHEN pct.v < 0 THEN 0
               WHEN pct.v > 100 THEN 100
               ELSE pct.v END) AS conf_pct,
           TRY_CONVERT(float, NULLIF(payload.tiempo_inferencia, N'''')) AS tiempo_inf
    FROM dbo.result_item ri
    CROSS APPLY OPENJSON(CASE WHEN LEFT(LTRIM(ri.data), 1) = N''{'' THEN ri.data ELSE N''{}'' END) WITH (
        nombre_archivo nvarchar(500),
        pagina nvarchar(64),
        modelo nvarchar(64),
        nombre_clase nvarchar(128),
        confianza nvarchar(64),
        tiempo_inferencia nvarchar(64)
    ) payload
    LEFT JOIN unique_files uf
      ON ri.result_file_id IS NULL
     AND uf.result_id = ri.result_id
     AND uf.fname = LOWER(payload.nombre_archivo) COLLATE Latin1_General_100_BIN2
    CROSS APPLY (VALUES (LTRIM(RTRIM(payload.confianza)))) rawc(txt)
    CROSS APPLY (VALUES (TRY_CONVERT(float, NULLIF(LTRIM(RTRIM(
        CASE WHEN RIGHT(rawc.txt, 1) = N''%''
             THEN LEFT(rawc.txt, LEN(rawc.txt) - 1) ELSE rawc.txt END)), N'''')))) score(v)
    CROSS APPLY (VALUES (CASE
        WHEN score.v IS NULL THEN NULL
        WHEN RIGHT(rawc.txt, 1) <> N''%'' AND score.v >= 0 AND score.v <= 1 THEN score.v * 100.0
        ELSE score.v END)) pct(v)
    WHERE LOWER(LTRIM(RTRIM(payload.modelo))) IN (N''rode'', N''tilde'', N''cude'', N''legibility'', N''blanco'')
      AND TRY_CONVERT(int, NULLIF(payload.pagina, N'''')) IS NOT NULL
      AND COALESCE(ri.result_file_id, uf.id) IS NOT NULL
),
agg AS (
    SELECT result_file_id,
           pagina,
           CONVERT(bit, MAX(CASE WHEN modelo = N''rode'' AND clase = N''rotado'' THEN 1 ELSE 0 END)) AS es_rotado,
           MAX(CASE WHEN modelo = N''rode'' THEN conf_pct END) AS conf_rotacion,
           CONVERT(bit, MAX(CASE WHEN modelo = N''tilde'' AND clase = N''inclinado'' THEN 1 ELSE 0 END)) AS es_inclinado,
           MAX(CASE WHEN modelo = N''tilde'' THEN conf_pct END) AS conf_inclinacion,
           CONVERT(bit, MAX(CASE WHEN modelo = N''cude'' AND clase = N''con corte de informacion'' THEN 1 ELSE 0 END)) AS tiene_corte,
           MAX(CASE WHEN modelo = N''cude'' THEN conf_pct END) AS conf_corte,
           CONVERT(bit, MAX(CASE WHEN modelo = N''legibility'' AND clase = N''no legible'' THEN 1 ELSE 0 END)) AS es_ilegible,
           MAX(CASE WHEN modelo = N''legibility'' THEN conf_pct END) AS conf_legibilidad,
           MAX(CASE WHEN modelo = N''blanco'' AND clase = N''en blanco'' THEN 1 ELSE 0 END) AS raw_blanco,
           MAX(CASE WHEN modelo = N''blanco'' AND clase = N''dudosa'' THEN 1 ELSE 0 END) AS raw_dudoso,
           MAX(CASE WHEN modelo = N''blanco'' THEN conf_pct END) AS conf_blanco,
           SUM(tiempo_inf) AS sum_tiempo
    FROM parsed
    GROUP BY result_file_id, pagina
)
INSERT INTO dbo.result_page (
    result_file_id, pagina,
    es_rotado, conf_rotacion,
    es_inclinado, conf_inclinacion,
    tiene_corte, conf_corte,
    es_ilegible, conf_legibilidad,
    es_blanco, es_blanco_dudoso, conf_blanco,
    fallo, tiempo_inferencia
)
SELECT a.result_file_id, a.pagina,
       a.es_rotado, a.conf_rotacion,
       a.es_inclinado, a.conf_inclinacion,
       a.tiene_corte, a.conf_corte,
       a.es_ilegible, a.conf_legibilidad,
       CONVERT(bit, a.raw_blanco),
       CONVERT(bit, CASE WHEN a.raw_blanco = 1 THEN 0 ELSE a.raw_dudoso END),
       a.conf_blanco,
       CONVERT(bit, 0),
       TRY_CONVERT(decimal(9, 4), CASE
           WHEN a.sum_tiempo IS NULL THEN NULL
           WHEN a.sum_tiempo < 0 THEN 0
           WHEN a.sum_tiempo > 99999.9999 THEN 99999.9999
           ELSE a.sum_tiempo END)
FROM agg a
JOIN dbo.result_file rf ON rf.id = a.result_file_id;
');

-- Marca páginas fallidas registradas en activity_event.
EXEC(N'
UPDATE rp
SET fallo = 1
FROM dbo.result_page rp
JOIN dbo.activity_event ae
  ON ae.result_file_id = rp.result_file_id
 AND ae.page_number = rp.pagina
WHERE ae.action = ''page_failed'';

INSERT INTO dbo.result_page (result_file_id, pagina, fallo)
SELECT DISTINCT ae.result_file_id, ae.page_number, CONVERT(bit, 1)
FROM dbo.activity_event ae
JOIN dbo.result_file rf ON rf.id = ae.result_file_id
WHERE ae.action = ''page_failed''
  AND ae.result_file_id IS NOT NULL
  AND ae.page_number IS NOT NULL
  AND NOT EXISTS (
      SELECT 1 FROM dbo.result_page rp
      WHERE rp.result_file_id = ae.result_file_id AND rp.pagina = ae.page_number
  );
');

-- Respalda duplicados válidos y marca dup_revisado en result_file antes de recrear result_duplicate.
EXEC(N'
WITH unique_files AS (
    SELECT result_id,
           LOWER(filename) COLLATE Latin1_General_100_BIN2 AS fname,
           MIN(id) AS id
    FROM dbo.result_file
    GROUP BY result_id, LOWER(filename) COLLATE Latin1_General_100_BIN2
    HAVING COUNT(*) = 1
),
dup_files AS (
    SELECT DISTINCT COALESCE(ri.result_file_id, uf.id) AS result_file_id
    FROM dbo.result_item ri
    CROSS APPLY OPENJSON(CASE WHEN LEFT(LTRIM(ri.data), 1) = N''{'' THEN ri.data ELSE N''{}'' END) WITH (
        filename nvarchar(500),
        nombre_archivo nvarchar(500)
    ) payload
    LEFT JOIN unique_files uf
      ON ri.result_file_id IS NULL
     AND uf.result_id = ri.result_id
     AND uf.fname = LOWER(payload.filename) COLLATE Latin1_General_100_BIN2
    WHERE payload.filename IS NOT NULL AND payload.nombre_archivo IS NULL
      AND COALESCE(ri.result_file_id, uf.id) IS NOT NULL
)
UPDATE rf
SET dup_revisado = 1
FROM dbo.result_file rf
JOIN dup_files df ON df.result_file_id = rf.id;
');

CREATE TABLE dbo.result_duplicate_new (
    result_file_id int NOT NULL
        CONSTRAINT fk_result_duplicate_file REFERENCES dbo.result_file (id) ON DELETE CASCADE,
    pagina1 int NOT NULL,
    pagina2 int NOT NULL,
    similitud decimal(6, 5) NOT NULL,
    CONSTRAINT pk_result_duplicate PRIMARY KEY (result_file_id, pagina1, pagina2),
    CONSTRAINT ck_result_duplicate_pages CHECK (pagina1 < pagina2),
    CONSTRAINT ck_result_duplicate_similitud CHECK (similitud >= 0 AND similitud <= 1)
);

EXEC(N'
WITH unique_files AS (
    SELECT result_id,
           LOWER(filename) COLLATE Latin1_General_100_BIN2 AS fname,
           MIN(id) AS id
    FROM dbo.result_file
    GROUP BY result_id, LOWER(filename) COLLATE Latin1_General_100_BIN2
    HAVING COUNT(*) = 1
),
dup_rows AS (
    SELECT COALESCE(ri.result_file_id, uf.id) AS result_file_id,
           CASE WHEN p.p1 < p.p2 THEN p.p1 ELSE p.p2 END AS pagina1,
           CASE WHEN p.p1 < p.p2 THEN p.p2 ELSE p.p1 END AS pagina2,
           TRY_CONVERT(decimal(6, 5), CASE
               WHEN s.v IS NULL THEN 0
               WHEN s.v > 1 AND s.v <= 100 THEN s.v / 100.0
               WHEN s.v < 0 THEN 0
               WHEN s.v > 1 THEN 1
               ELSE s.v END) AS similitud
    FROM dbo.result_item ri
    CROSS APPLY OPENJSON(CASE WHEN LEFT(LTRIM(ri.data), 1) = N''{'' THEN ri.data ELSE N''{}'' END) WITH (
        filename nvarchar(500),
        nombre_archivo nvarchar(500),
        pagina1 nvarchar(64),
        pagina2 nvarchar(64),
        similitud nvarchar(64)
    ) payload
    LEFT JOIN unique_files uf
      ON ri.result_file_id IS NULL
     AND uf.result_id = ri.result_id
     AND uf.fname = LOWER(payload.filename) COLLATE Latin1_General_100_BIN2
    CROSS APPLY (VALUES (TRY_CONVERT(int, NULLIF(payload.pagina1, N'''')),
                         TRY_CONVERT(int, NULLIF(payload.pagina2, N'''')))) p(p1, p2)
    CROSS APPLY (VALUES (TRY_CONVERT(float, NULLIF(payload.similitud, N'''')))) s(v)
    WHERE payload.filename IS NOT NULL AND payload.nombre_archivo IS NULL
      AND COALESCE(ri.result_file_id, uf.id) IS NOT NULL
      AND p.p1 IS NOT NULL AND p.p2 IS NOT NULL AND p.p1 <> p.p2
)
INSERT INTO dbo.result_duplicate_new (result_file_id, pagina1, pagina2, similitud)
SELECT d.result_file_id, d.pagina1, d.pagina2, MAX(d.similitud)
FROM dup_rows d
JOIN dbo.result_file rf ON rf.id = d.result_file_id
GROUP BY d.result_file_id, d.pagina1, d.pagina2;
');

-- Limpieza del esquema anterior basado en result_item JSON y result_prediction.
DROP VIEW IF EXISTS dbo.desd_result_page_source;
DROP VIEW IF EXISTS dbo.desd_result_prediction_source;
DROP VIEW IF EXISTS dbo.desd_result_duplicate_source;
DROP FUNCTION IF EXISTS dbo.desd_prediction_fields;
DROP FUNCTION IF EXISTS dbo.desd_duplicate_fields;
DROP FUNCTION IF EXISTS dbo.desd_report_confidence;
DROP TABLE IF EXISTS dbo.result_prediction;
DROP TABLE IF EXISTS dbo.result_duplicate;
DROP TABLE IF EXISTS dbo.result_item;

EXEC sp_rename N'dbo.result_duplicate_new', N'result_duplicate';
