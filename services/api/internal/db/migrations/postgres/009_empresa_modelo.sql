-- Modelos que cada proyecto puede usar. Un proyecto sin filas no puede subir lotes.
CREATE TABLE empresa_modelo (
    empresa_id integer NOT NULL CONSTRAINT fk_empresa_modelo_empresa REFERENCES empresa (id) ON DELETE CASCADE,
    modelo varchar(32) NOT NULL,
    CONSTRAINT pk_empresa_modelo PRIMARY KEY (empresa_id, modelo)
);

-- Los proyectos que ya existían conservan acceso a todos los modelos.
INSERT INTO empresa_modelo (empresa_id, modelo)
SELECT e.id, m.modelo FROM empresa e
CROSS JOIN (VALUES ('cude'), ('rode'), ('legibility'), ('tilde'), ('blanco'), ('dude')) AS m (modelo);
