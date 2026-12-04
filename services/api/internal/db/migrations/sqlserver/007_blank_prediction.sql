-- Predicción del modelo de páginas en blanco por página.
ALTER TABLE dbo.result_prediction ADD
    blanco bit NOT NULL CONSTRAINT df_result_prediction_blanco DEFAULT 0,
    blanco_confianza_pct decimal(19, 8) NULL;

EXEC(N'
ALTER VIEW dbo.desd_result_page_source AS
SELECT ri.result_id, ri.result_file_id, f.pagina,
       CONVERT(bit, MAX(CASE WHEN f.modelo = N''rode'' THEN 1 ELSE 0 END)) AS rotacion,
       MAX(CASE WHEN f.modelo = N''rode'' THEN f.confianza_pct END) AS rotacion_confianza_pct,
       CONVERT(bit, MAX(CASE WHEN f.modelo = N''tilde'' THEN 1 ELSE 0 END)) AS inclinacion,
       MAX(CASE WHEN f.modelo = N''tilde'' THEN f.confianza_pct END) AS inclinacion_confianza_pct,
       CONVERT(bit, MAX(CASE WHEN f.modelo = N''cude'' THEN 1 ELSE 0 END)) AS corte,
       MAX(CASE WHEN f.modelo = N''cude'' THEN f.confianza_pct END) AS corte_confianza_pct,
       CONVERT(bit, MAX(CASE WHEN f.modelo = N''legibility'' THEN 1 ELSE 0 END)) AS legibilidad,
       MAX(CASE WHEN f.modelo = N''legibility'' THEN f.confianza_pct END) AS legibilidad_confianza_pct,
       SUM(f.tiempo_inferencia) AS tiempo_inferencia,
       CONVERT(bit, MAX(CASE WHEN f.modelo = N''blanco'' THEN 1 ELSE 0 END)) AS blanco,
       MAX(CASE WHEN f.modelo = N''blanco'' THEN f.confianza_pct END) AS blanco_confianza_pct
FROM dbo.result_item ri
CROSS APPLY dbo.desd_prediction_fields(ri.data) f
WHERE ri.result_file_id IS NOT NULL
GROUP BY ri.result_id, ri.result_file_id, f.pagina;
');

-- El tiempo de blanco ya estaba sumado en cada página.
EXEC(N'
UPDATE page SET blanco = source.blanco, blanco_confianza_pct = source.blanco_confianza_pct
FROM dbo.result_prediction page
JOIN dbo.desd_result_page_source source
  ON source.result_id = page.result_id AND source.result_file_id = page.result_file_id AND source.pagina = page.pagina
WHERE source.blanco = 1;
');

EXEC(N'
ALTER TRIGGER dbo.desd_sync_result_detail ON dbo.result_item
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
            tiempo_inferencia, blanco, blanco_confianza_pct)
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
        blanco bit, blanco_pct decimal(19, 8), blanco_t decimal(19, 8), total_t decimal(19, 8),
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
        MAX(CASE WHEN f.modelo = N''blanco'' THEN 1 ELSE 0 END),
        MAX(CASE WHEN f.modelo = N''blanco'' THEN f.confianza_pct END),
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
        blanco = page.blanco | n.blanco,
        blanco_confianza_pct = COALESCE(n.blanco_pct, page.blanco_confianza_pct),
        tiempo_inferencia = COALESCE(page.tiempo_inferencia, 0)
            + CASE WHEN page.rotacion = 0 THEN COALESCE(n.rotacion_t, 0) ELSE 0 END
            + CASE WHEN page.inclinacion = 0 THEN COALESCE(n.inclinacion_t, 0) ELSE 0 END
            + CASE WHEN page.corte = 0 THEN COALESCE(n.corte_t, 0) ELSE 0 END
            + CASE WHEN page.legibilidad = 0 THEN COALESCE(n.legibilidad_t, 0) ELSE 0 END
            + CASE WHEN page.blanco = 0 THEN COALESCE(n.blanco_t, 0) ELSE 0 END
    FROM @new n
    INNER LOOP JOIN dbo.result_prediction page WITH (UPDLOCK, FORCESEEK)
      ON page.result_id = n.result_id AND page.result_file_id = n.result_file_id AND page.pagina = n.pagina
    OPTION (FORCE ORDER);

    INSERT INTO dbo.result_prediction (result_id, result_file_id, pagina, rotacion, rotacion_confianza_pct,
        inclinacion, inclinacion_confianza_pct, corte, corte_confianza_pct, legibilidad, legibilidad_confianza_pct,
        tiempo_inferencia, blanco, blanco_confianza_pct)
    SELECT n.result_id, n.result_file_id, n.pagina, n.rotacion, n.rotacion_pct, n.inclinacion, n.inclinacion_pct,
           n.corte, n.corte_pct, n.legibilidad, n.legibilidad_pct, n.total_t, n.blanco, n.blanco_pct
    FROM @new n
    WHERE NOT EXISTS (SELECT 1 FROM dbo.result_prediction page WITH (FORCESEEK)
                      WHERE page.result_id = n.result_id AND page.result_file_id = n.result_file_id AND page.pagina = n.pagina);
END;
');
