-- Lotes que solo procesan una muestra de sus páginas. NULL = lote completo.
IF COL_LENGTH(N'dbo.result_status', N'sample_percent') IS NULL
    ALTER TABLE dbo.result_status ADD sample_percent int NULL, sample_seed bigint NULL, total_pages int NULL;
IF COL_LENGTH(N'dbo.result_file', N'total_pages') IS NULL
    ALTER TABLE dbo.result_file ADD total_pages int NULL, sampled_pages varchar(max) NULL;
