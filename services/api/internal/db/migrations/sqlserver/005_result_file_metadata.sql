-- Allow the columns to be installed before deploying the API that registers migration 005.
IF COL_LENGTH(N'dbo.result_file', N'file_format') IS NULL
    ALTER TABLE dbo.result_file ADD file_format varchar(16) NULL;

IF COL_LENGTH(N'dbo.result_file', N'dpi_x') IS NULL
    ALTER TABLE dbo.result_file ADD dpi_x float NULL;

IF COL_LENGTH(N'dbo.result_file', N'dpi_y') IS NULL
    ALTER TABLE dbo.result_file ADD dpi_y float NULL;

IF COL_LENGTH(N'dbo.result_file', N'has_ocr') IS NULL
    ALTER TABLE dbo.result_file ADD has_ocr bit NULL;

IF COL_LENGTH(N'dbo.result_file', N'compression') IS NULL
    ALTER TABLE dbo.result_file ADD compression varchar(64) NULL;
