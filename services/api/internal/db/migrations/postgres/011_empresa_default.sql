-- El proyecto por defecto deja de depender del código: se marca con is_default.
ALTER TABLE empresa ADD COLUMN IF NOT EXISTS is_default boolean NOT NULL DEFAULT false;
UPDATE empresa SET is_default = true, is_active = true WHERE codigo_visible = 'DEFAULT';
-- Solo puede haber uno, y siempre activo.
CREATE UNIQUE INDEX IF NOT EXISTS empresa_default_uidx ON empresa (is_default) WHERE is_default;
ALTER TABLE empresa ADD CONSTRAINT empresa_default_active CHECK (NOT is_default OR is_active);
