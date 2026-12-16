-- Versión de la API que procesó cada archivo. NULL en los anteriores a esta columna.
IF COL_LENGTH(N'dbo.result_file', N'api_version') IS NULL
    ALTER TABLE dbo.result_file ADD api_version varchar(32) NULL;
