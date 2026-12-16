-- Modelos que cada proyecto puede usar. Un proyecto sin filas no puede subir lotes.
CREATE TABLE dbo.empresa_modelo (
    empresa_id int NOT NULL CONSTRAINT fk_empresa_modelo_empresa REFERENCES dbo.empresa (id) ON DELETE CASCADE,
    modelo varchar(32) NOT NULL,
    CONSTRAINT pk_empresa_modelo PRIMARY KEY (empresa_id, modelo)
);

-- Los proyectos que ya existían conservan acceso a todos los modelos.
EXEC(N'
INSERT INTO dbo.empresa_modelo (empresa_id, modelo)
SELECT e.id, m.modelo FROM dbo.empresa e
CROSS JOIN (VALUES (''cude''), (''rode''), (''legibility''), (''tilde''), (''blanco''), (''dude'')) AS m (modelo);
');
