ALTER TABLE result_file
    ADD COLUMN file_format varchar(16),
    ADD COLUMN dpi_x double precision,
    ADD COLUMN dpi_y double precision,
    ADD COLUMN has_ocr boolean,
    ADD COLUMN compression varchar(64);
