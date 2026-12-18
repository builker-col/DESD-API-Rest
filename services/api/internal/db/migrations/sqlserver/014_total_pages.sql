-- En los lotes completos total_pages es igual a pages. Los archivos con 0 páginas
-- se omiten porque pueden estar todavía convirtiéndose.
UPDATE dbo.result_file SET total_pages = pages WHERE total_pages IS NULL AND pages > 0;
