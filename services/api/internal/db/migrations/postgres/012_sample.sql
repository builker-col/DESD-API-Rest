-- Lotes que solo procesan una muestra de sus páginas. NULL = lote completo.
ALTER TABLE result_status
    ADD COLUMN IF NOT EXISTS sample_percent integer,
    ADD COLUMN IF NOT EXISTS sample_seed bigint,
    ADD COLUMN IF NOT EXISTS total_pages integer;
ALTER TABLE result_file
    ADD COLUMN IF NOT EXISTS total_pages integer,
    ADD COLUMN IF NOT EXISTS sampled_pages text;
