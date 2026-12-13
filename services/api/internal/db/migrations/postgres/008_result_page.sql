-- Modelo compacto de resultados: result_file (dup_revisado, carpeta),
-- result_page (1 fila por página) y result_duplicate (por archivo y par).
-- Reemplaza result_item (JSON), result_prediction y el trigger de sincronización.

DROP TRIGGER IF EXISTS desd_sync_result_detail ON result_item;

ALTER TABLE result_file
    ADD COLUMN dup_revisado boolean NOT NULL DEFAULT FALSE,
    ADD COLUMN carpeta varchar(50);

CREATE INDEX ix_result_file_carpeta
    ON result_file (empresa_id, carpeta)
    WHERE carpeta IS NOT NULL;

-- Backfill de carpeta (número de caja = carpeta padre inmediata de file_path).
WITH normalized AS (
    SELECT id,
           regexp_replace(replace(btrim(file_path), '\', '/'), '/+$', '') AS p
    FROM result_file
),
dir1 AS (
    SELECT id,
           CASE WHEN position('/' IN p) > 0
                THEN regexp_replace(p, '/[^/]+$', '')
                ELSE '' END AS d1
    FROM normalized
),
seg1 AS (
    SELECT id, d1,
           CASE WHEN d1 = '' THEN ''
                ELSE regexp_replace(d1, '^.*/', '') END AS s1
    FROM dir1
),
dir2 AS (
    SELECT id,
           CASE WHEN lower(s1) LIKE '%.zip' AND position('/' IN d1) > 0
                THEN regexp_replace(d1, '/[^/]+$', '')
                ELSE d1 END AS d2
    FROM seg1
),
seg2 AS (
    SELECT id,
           CASE WHEN d2 = '' THEN ''
                ELSE regexp_replace(d2, '^.*/', '') END AS s2
    FROM dir2
)
UPDATE result_file rf
SET carpeta = CASE
    WHEN seg2.s2 = '' OR right(seg2.s2, 1) = ':' THEN NULL
    ELSE left(seg2.s2, 50)
END
FROM seg2
WHERE rf.id = seg2.id;

CREATE TABLE result_page (
    result_file_id integer NOT NULL
        CONSTRAINT fk_result_page_file REFERENCES result_file (id) ON DELETE CASCADE,
    pagina integer NOT NULL,
    es_rotado boolean NOT NULL DEFAULT FALSE,
    conf_rotacion numeric(5, 2),
    es_inclinado boolean NOT NULL DEFAULT FALSE,
    conf_inclinacion numeric(5, 2),
    tiene_corte boolean NOT NULL DEFAULT FALSE,
    conf_corte numeric(5, 2),
    es_ilegible boolean NOT NULL DEFAULT FALSE,
    conf_legibilidad numeric(5, 2),
    es_blanco boolean NOT NULL DEFAULT FALSE,
    es_blanco_dudoso boolean NOT NULL DEFAULT FALSE,
    conf_blanco numeric(5, 2),
    fallo boolean NOT NULL DEFAULT FALSE,
    tiempo_inferencia numeric(9, 4),
    CONSTRAINT pk_result_page PRIMARY KEY (result_file_id, pagina),
    CONSTRAINT ck_result_page_blanco_exclusivo CHECK (NOT (es_blanco AND es_blanco_dudoso))
);

-- Migra predicciones desde result_item (enlazando también filas históricas con result_file_id NULL).
WITH unique_files AS (
    SELECT result_id, lower(filename) AS fname, MIN(id) AS id
    FROM result_file
    GROUP BY result_id, lower(filename)
    HAVING COUNT(*) = 1
),
parsed AS (
    SELECT COALESCE(ri.result_file_id, uf.id) AS result_file_id,
           desd_result_int(ri.data->>'pagina') AS pagina,
           lower(btrim(ri.data->>'modelo')) AS modelo,
           lower(btrim(COALESCE(ri.data->>'nombre_clase', ''))) AS clase,
           CASE
               WHEN pct.v IS NULL THEN NULL
               WHEN pct.v < 0 THEN 0::numeric(5, 2)
               WHEN pct.v > 100 THEN 100::numeric(5, 2)
               ELSE round(pct.v, 2)::numeric(5, 2)
           END AS conf_pct,
           desd_result_number(btrim(ri.data->>'tiempo_inferencia')) AS tiempo_inf
    FROM result_item ri
    LEFT JOIN unique_files uf
      ON ri.result_file_id IS NULL
     AND uf.result_id = ri.result_id
     AND uf.fname = lower(ri.data->>'nombre_archivo')
    CROSS JOIN LATERAL (SELECT btrim(ri.data->>'confianza') AS txt) rawc
    CROSS JOIN LATERAL (SELECT desd_result_number(btrim(regexp_replace(rawc.txt, '%$', ''))) AS v) score
    CROSS JOIN LATERAL (SELECT CASE
        WHEN score.v IS NULL THEN NULL
        WHEN right(rawc.txt, 1) <> '%' AND score.v >= 0 AND score.v <= 1 THEN score.v * 100
        ELSE score.v END AS v) pct
    WHERE lower(btrim(ri.data->>'modelo')) IN ('rode', 'tilde', 'cude', 'legibility', 'blanco')
      AND desd_result_int(ri.data->>'pagina') IS NOT NULL
      AND COALESCE(ri.result_file_id, uf.id) IS NOT NULL
),
agg AS (
    SELECT result_file_id,
           pagina,
           bool_or(modelo = 'rode' AND clase = 'rotado') AS es_rotado,
           MAX(conf_pct) FILTER (WHERE modelo = 'rode') AS conf_rotacion,
           bool_or(modelo = 'tilde' AND clase = 'inclinado') AS es_inclinado,
           MAX(conf_pct) FILTER (WHERE modelo = 'tilde') AS conf_inclinacion,
           bool_or(modelo = 'cude' AND clase = 'con corte de informacion') AS tiene_corte,
           MAX(conf_pct) FILTER (WHERE modelo = 'cude') AS conf_corte,
           bool_or(modelo = 'legibility' AND clase = 'no legible') AS es_ilegible,
           MAX(conf_pct) FILTER (WHERE modelo = 'legibility') AS conf_legibilidad,
           bool_or(modelo = 'blanco' AND clase = 'en blanco') AS raw_blanco,
           bool_or(modelo = 'blanco' AND clase = 'dudosa') AS raw_dudoso,
           MAX(conf_pct) FILTER (WHERE modelo = 'blanco') AS conf_blanco,
           SUM(tiempo_inf) AS sum_tiempo
    FROM parsed
    GROUP BY result_file_id, pagina
)
INSERT INTO result_page (
    result_file_id, pagina,
    es_rotado, conf_rotacion,
    es_inclinado, conf_inclinacion,
    tiene_corte, conf_corte,
    es_ilegible, conf_legibilidad,
    es_blanco, es_blanco_dudoso, conf_blanco,
    fallo, tiempo_inferencia
)
SELECT a.result_file_id, a.pagina,
       COALESCE(a.es_rotado, FALSE), a.conf_rotacion,
       COALESCE(a.es_inclinado, FALSE), a.conf_inclinacion,
       COALESCE(a.tiene_corte, FALSE), a.conf_corte,
       COALESCE(a.es_ilegible, FALSE), a.conf_legibilidad,
       COALESCE(a.raw_blanco, FALSE),
       CASE WHEN COALESCE(a.raw_blanco, FALSE) THEN FALSE ELSE COALESCE(a.raw_dudoso, FALSE) END,
       a.conf_blanco,
       FALSE,
       CASE
           WHEN a.sum_tiempo IS NULL THEN NULL
           WHEN a.sum_tiempo < 0 THEN 0::numeric(9, 4)
           WHEN a.sum_tiempo > 99999.9999 THEN 99999.9999::numeric(9, 4)
           ELSE round(a.sum_tiempo, 4)::numeric(9, 4)
       END
FROM agg a
JOIN result_file rf ON rf.id = a.result_file_id;

-- Marca páginas fallidas registradas en activity_event.
UPDATE result_page rp
SET fallo = TRUE
FROM activity_event ae
WHERE ae.action = 'page_failed'
  AND ae.result_file_id = rp.result_file_id
  AND ae.page_number = rp.pagina;

INSERT INTO result_page (result_file_id, pagina, fallo)
SELECT DISTINCT ae.result_file_id, ae.page_number, TRUE
FROM activity_event ae
JOIN result_file rf ON rf.id = ae.result_file_id
WHERE ae.action = 'page_failed'
  AND ae.result_file_id IS NOT NULL
  AND ae.page_number IS NOT NULL
ON CONFLICT (result_file_id, pagina) DO UPDATE SET fallo = TRUE;

-- Marca dup_revisado en result_file para archivos con ítems de duplicados.
WITH unique_files AS (
    SELECT result_id, lower(filename) AS fname, MIN(id) AS id
    FROM result_file
    GROUP BY result_id, lower(filename)
    HAVING COUNT(*) = 1
),
dup_files AS (
    SELECT DISTINCT COALESCE(ri.result_file_id, uf.id) AS result_file_id
    FROM result_item ri
    LEFT JOIN unique_files uf
      ON ri.result_file_id IS NULL
     AND uf.result_id = ri.result_id
     AND uf.fname = lower(ri.data->>'filename')
    WHERE ri.data ? 'filename' AND NOT (ri.data ? 'nombre_archivo')
      AND COALESCE(ri.result_file_id, uf.id) IS NOT NULL
)
UPDATE result_file rf
SET dup_revisado = TRUE
FROM dup_files df
WHERE rf.id = df.result_file_id;

-- Recrea result_duplicate con clave compacta (result_file_id, pagina1, pagina2).
CREATE TABLE result_duplicate_new (
    result_file_id integer NOT NULL
        CONSTRAINT fk_result_duplicate_file REFERENCES result_file (id) ON DELETE CASCADE,
    pagina1 integer NOT NULL,
    pagina2 integer NOT NULL,
    similitud numeric(6, 5) NOT NULL,
    CONSTRAINT pk_result_duplicate PRIMARY KEY (result_file_id, pagina1, pagina2),
    CONSTRAINT ck_result_duplicate_pages CHECK (pagina1 < pagina2),
    CONSTRAINT ck_result_duplicate_similitud CHECK (similitud >= 0 AND similitud <= 1)
);

WITH unique_files AS (
    SELECT result_id, lower(filename) AS fname, MIN(id) AS id
    FROM result_file
    GROUP BY result_id, lower(filename)
    HAVING COUNT(*) = 1
),
dup_rows AS (
    SELECT COALESCE(ri.result_file_id, uf.id) AS result_file_id,
           LEAST(p1, p2) AS pagina1,
           GREATEST(p1, p2) AS pagina2,
           CASE
               WHEN sim IS NULL THEN 0::numeric(6, 5)
               WHEN sim > 1 AND sim <= 100 THEN round(sim / 100.0, 5)::numeric(6, 5)
               WHEN sim < 0 THEN 0::numeric(6, 5)
               WHEN sim > 1 THEN 1::numeric(6, 5)
               ELSE round(sim, 5)::numeric(6, 5)
           END AS similitud
    FROM result_item ri
    LEFT JOIN unique_files uf
      ON ri.result_file_id IS NULL
     AND uf.result_id = ri.result_id
     AND uf.fname = lower(ri.data->>'filename')
    CROSS JOIN LATERAL (
        SELECT desd_result_int(ri.data->>'pagina1') AS p1,
               desd_result_int(ri.data->>'pagina2') AS p2,
               desd_result_number(btrim(ri.data->>'similitud')) AS sim
    ) parsed
    WHERE ri.data ? 'filename' AND NOT (ri.data ? 'nombre_archivo')
      AND COALESCE(ri.result_file_id, uf.id) IS NOT NULL
      AND p1 IS NOT NULL AND p2 IS NOT NULL AND p1 <> p2
)
INSERT INTO result_duplicate_new (result_file_id, pagina1, pagina2, similitud)
SELECT d.result_file_id, d.pagina1, d.pagina2, MAX(d.similitud)
FROM dup_rows d
JOIN result_file rf ON rf.id = d.result_file_id
GROUP BY d.result_file_id, d.pagina1, d.pagina2;

-- Limpieza del esquema anterior basado en result_item JSON y result_prediction.
DROP FUNCTION IF EXISTS desd_sync_result_detail();
DROP FUNCTION IF EXISTS desd_refresh_result_page(integer, integer, integer);
DROP VIEW IF EXISTS desd_result_page_source;
DROP VIEW IF EXISTS desd_result_prediction_source;
DROP VIEW IF EXISTS desd_result_duplicate_source;
DROP FUNCTION IF EXISTS desd_result_int(text);
DROP FUNCTION IF EXISTS desd_result_number(text);
DROP TABLE IF EXISTS result_prediction;
DROP TABLE IF EXISTS result_duplicate;
DROP TABLE IF EXISTS result_item;

ALTER TABLE result_duplicate_new RENAME TO result_duplicate;
