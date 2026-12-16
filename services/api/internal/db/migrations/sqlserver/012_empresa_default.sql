-- El proyecto por defecto deja de depender del código: se marca con is_default.
-- EXEC: la columna nueva no se puede usar en el mismo lote que la crea.
IF COL_LENGTH('dbo.empresa', 'is_default') IS NULL
BEGIN
    ALTER TABLE dbo.empresa ADD is_default bit NOT NULL CONSTRAINT empresa_is_default_df DEFAULT 0;
    EXEC(N'UPDATE dbo.empresa SET is_default = 1, is_active = 1 WHERE codigo_visible = ''DEFAULT''');
    -- Solo puede haber uno, y siempre activo.
    EXEC(N'CREATE UNIQUE INDEX empresa_default_uidx ON dbo.empresa (is_default) WHERE is_default = 1');
    EXEC(N'ALTER TABLE dbo.empresa ADD CONSTRAINT empresa_default_active CHECK (is_default = 0 OR is_active = 1)');
END
