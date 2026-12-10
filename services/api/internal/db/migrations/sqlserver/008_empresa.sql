-- Proyecto (empresa) de cada resultado de auditoría.
-- La aplicación de producción también puede crear empresa y empresa_usuario:
-- si ya existen, se reutilizan sin cambios.
IF OBJECT_ID(N'dbo.empresa', N'U') IS NULL
    CREATE TABLE dbo.empresa (
        id int IDENTITY PRIMARY KEY,
        codigo_visible nvarchar(100) COLLATE Latin1_General_100_BIN2 NOT NULL CONSTRAINT uq_empresa_codigo UNIQUE,
        nombre nvarchar(250) NOT NULL,
        is_active bit NOT NULL CONSTRAINT df_empresa_active DEFAULT 1,
        nivel_confianza int NULL
    );

IF OBJECT_ID(N'dbo.empresa_usuario', N'U') IS NULL
BEGIN
    CREATE TABLE dbo.empresa_usuario (
        empresa_id int NOT NULL CONSTRAINT fk_empresa_usuario_empresa REFERENCES dbo.empresa (id),
        user_id int NOT NULL CONSTRAINT fk_empresa_usuario_user REFERENCES dbo.[user] (id) ON DELETE CASCADE,
        role varchar(50) COLLATE Latin1_General_100_BIN2 NOT NULL,
        is_active bit NOT NULL CONSTRAINT df_empresa_usuario_active DEFAULT 1,
        CONSTRAINT pk_empresa_usuario PRIMARY KEY (empresa_id, user_id)
    );
    CREATE INDEX ix_empresa_usuario_user ON dbo.empresa_usuario (user_id);
END;

-- Los resultados anteriores a esta migración pasan al proyecto por defecto.
EXEC(N'
IF NOT EXISTS (SELECT 1 FROM dbo.empresa WHERE codigo_visible = N''DEFAULT'')
    INSERT INTO dbo.empresa (codigo_visible, nombre) VALUES (N''DEFAULT'', N''Proyecto por defecto'');
');

ALTER TABLE dbo.result ADD empresa_id int NULL;
ALTER TABLE dbo.result_status ADD empresa_id int NULL;
ALTER TABLE dbo.result_file ADD empresa_id int NULL;
ALTER TABLE dbo.result_item ADD empresa_id int NULL;
ALTER TABLE dbo.result_prediction ADD empresa_id int NULL;
ALTER TABLE dbo.result_duplicate ADD empresa_id int NULL;

-- result_item no cambia data ni result_file_id, así que su trigger no recalcula nada.
EXEC(N'
UPDATE dbo.result SET empresa_id = (SELECT id FROM dbo.empresa WHERE codigo_visible = N''DEFAULT'');
UPDATE child SET empresa_id = parent.empresa_id
FROM dbo.result_status child JOIN dbo.result parent ON parent.id = child.result_id;
UPDATE child SET empresa_id = parent.empresa_id
FROM dbo.result_file child JOIN dbo.result parent ON parent.id = child.result_id;
UPDATE child SET empresa_id = parent.empresa_id
FROM dbo.result_item child JOIN dbo.result parent ON parent.id = child.result_id;
UPDATE child SET empresa_id = parent.empresa_id
FROM dbo.result_prediction child JOIN dbo.result parent ON parent.id = child.result_id;
UPDATE child SET empresa_id = parent.empresa_id
FROM dbo.result_duplicate child JOIN dbo.result_item parent ON parent.id = child.result_item_id;
');

EXEC(N'
ALTER TABLE dbo.result ALTER COLUMN empresa_id int NOT NULL;
ALTER TABLE dbo.result_status ALTER COLUMN empresa_id int NOT NULL;
ALTER TABLE dbo.result_file ALTER COLUMN empresa_id int NOT NULL;
ALTER TABLE dbo.result_prediction ALTER COLUMN empresa_id int NOT NULL;
');

-- Cada FK hacia un resultado o archivo incluye empresa_id, para que un hijo no
-- pueda quedar en un proyecto distinto del de su resultado.
EXEC(N'
ALTER TABLE dbo.result ADD
    CONSTRAINT fk_result_empresa FOREIGN KEY (empresa_id) REFERENCES dbo.empresa (id),
    CONSTRAINT uq_result_empresa UNIQUE (empresa_id, id);

ALTER TABLE dbo.result_status ADD
    CONSTRAINT fk_result_status_result_empresa FOREIGN KEY (empresa_id, result_id) REFERENCES dbo.result (empresa_id, id);

ALTER TABLE dbo.result_file ADD
    CONSTRAINT fk_result_file_result_empresa FOREIGN KEY (empresa_id, result_id) REFERENCES dbo.result (empresa_id, id),
    CONSTRAINT uq_result_file_empresa_result UNIQUE (empresa_id, result_id, id),
    CONSTRAINT uq_result_file_empresa UNIQUE (empresa_id, id);

ALTER TABLE dbo.result_item DROP CONSTRAINT fk_result_item_file;
ALTER TABLE dbo.result_item ADD
    CONSTRAINT ck_result_item_empresa CHECK ((result_id IS NULL AND empresa_id IS NULL)
                                          OR (result_id IS NOT NULL AND empresa_id IS NOT NULL)),
    CONSTRAINT fk_result_item_result_empresa FOREIGN KEY (empresa_id, result_id) REFERENCES dbo.result (empresa_id, id),
    CONSTRAINT fk_result_item_file FOREIGN KEY (empresa_id, result_id, result_file_id)
        REFERENCES dbo.result_file (empresa_id, result_id, id),
    CONSTRAINT uq_result_item_empresa UNIQUE (empresa_id, id);

ALTER TABLE dbo.result_prediction DROP CONSTRAINT fk_result_prediction_file;
ALTER TABLE dbo.result_prediction ADD
    CONSTRAINT fk_result_prediction_file FOREIGN KEY (empresa_id, result_id, result_file_id)
        REFERENCES dbo.result_file (empresa_id, result_id, id) ON DELETE CASCADE;

ALTER TABLE dbo.result_duplicate ADD
    CONSTRAINT fk_result_duplicate_item_empresa FOREIGN KEY (empresa_id, result_item_id)
        REFERENCES dbo.result_item (empresa_id, id);
');

EXEC(N'
ALTER VIEW dbo.desd_result_page_source AS
SELECT ri.empresa_id, ri.result_id, ri.result_file_id, f.pagina,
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
GROUP BY ri.empresa_id, ri.result_id, ri.result_file_id, f.pagina;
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

    INSERT INTO dbo.result_duplicate (result_item_id, empresa_id, filename, pagina1, pagina2, similitud, message)
    SELECT item.id, item.empresa_id, f.filename, f.pagina1, f.pagina2, f.similitud, f.message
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

        INSERT INTO dbo.result_prediction (empresa_id, result_id, result_file_id, pagina, rotacion, rotacion_confianza_pct,
            inclinacion, inclinacion_confianza_pct, corte, corte_confianza_pct, legibilidad, legibilidad_confianza_pct,
            tiempo_inferencia, blanco, blanco_confianza_pct)
        SELECT source.empresa_id, source.result_id, source.result_file_id, source.pagina,
               source.rotacion, source.rotacion_confianza_pct, source.inclinacion, source.inclinacion_confianza_pct,
               source.corte, source.corte_confianza_pct, source.legibilidad, source.legibilidad_confianza_pct,
               source.tiempo_inferencia, source.blanco, source.blanco_confianza_pct
        FROM @pages p
        JOIN dbo.desd_result_page_source source
          ON source.result_id = p.result_id AND source.result_file_id = p.result_file_id AND source.pagina = p.pagina;
        RETURN;
    END;

    DECLARE @new TABLE (empresa_id int, result_id int, result_file_id int, pagina int,
        rotacion bit, rotacion_pct decimal(19, 8), rotacion_t decimal(19, 8),
        inclinacion bit, inclinacion_pct decimal(19, 8), inclinacion_t decimal(19, 8),
        corte bit, corte_pct decimal(19, 8), corte_t decimal(19, 8),
        legibilidad bit, legibilidad_pct decimal(19, 8), legibilidad_t decimal(19, 8),
        blanco bit, blanco_pct decimal(19, 8), blanco_t decimal(19, 8), total_t decimal(19, 8),
        PRIMARY KEY (result_id, result_file_id, pagina));
    INSERT INTO @new
    SELECT MAX(item.empresa_id), item.result_id, item.result_file_id, f.pagina,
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

    INSERT INTO dbo.result_prediction (empresa_id, result_id, result_file_id, pagina, rotacion, rotacion_confianza_pct,
        inclinacion, inclinacion_confianza_pct, corte, corte_confianza_pct, legibilidad, legibilidad_confianza_pct,
        tiempo_inferencia, blanco, blanco_confianza_pct)
    SELECT n.empresa_id, n.result_id, n.result_file_id, n.pagina, n.rotacion, n.rotacion_pct, n.inclinacion,
           n.inclinacion_pct, n.corte, n.corte_pct, n.legibilidad, n.legibilidad_pct, n.total_t, n.blanco, n.blanco_pct
    FROM @new n
    WHERE NOT EXISTS (SELECT 1 FROM dbo.result_prediction page WITH (FORCESEEK)
                      WHERE page.result_id = n.result_id AND page.result_file_id = n.result_file_id AND page.pagina = n.pagina);
END;
');
