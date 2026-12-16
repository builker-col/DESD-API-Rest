-- Versión de la API que procesó cada archivo. NULL en los anteriores a esta columna.
ALTER TABLE result_file ADD COLUMN IF NOT EXISTS api_version varchar(32);
