-- Predicción del modelo de páginas en blanco por página.
ALTER TABLE result_prediction
    ADD COLUMN blanco bit(1) NOT NULL DEFAULT B'0',
    ADD COLUMN blanco_confianza_pct numeric;

CREATE OR REPLACE VIEW desd_result_page_source AS
SELECT result_id, result_file_id, pagina,
       CASE WHEN bool_or(modelo = 'rode') THEN B'1' ELSE B'0' END AS rotacion,
       MAX(confianza_pct) FILTER (WHERE modelo = 'rode') AS rotacion_confianza_pct,
       CASE WHEN bool_or(modelo = 'tilde') THEN B'1' ELSE B'0' END AS inclinacion,
       MAX(confianza_pct) FILTER (WHERE modelo = 'tilde') AS inclinacion_confianza_pct,
       CASE WHEN bool_or(modelo = 'cude') THEN B'1' ELSE B'0' END AS corte,
       MAX(confianza_pct) FILTER (WHERE modelo = 'cude') AS corte_confianza_pct,
       CASE WHEN bool_or(modelo = 'legibility') THEN B'1' ELSE B'0' END AS legibilidad,
       MAX(confianza_pct) FILTER (WHERE modelo = 'legibility') AS legibilidad_confianza_pct,
       SUM(tiempo_inferencia) AS tiempo_inferencia,
       CASE WHEN bool_or(modelo = 'blanco') THEN B'1' ELSE B'0' END AS blanco,
       MAX(confianza_pct) FILTER (WHERE modelo = 'blanco') AS blanco_confianza_pct
FROM desd_result_prediction_source
GROUP BY result_id, result_file_id, pagina;

-- El tiempo de blanco ya estaba sumado en cada página.
UPDATE result_prediction page SET blanco = source.blanco, blanco_confianza_pct = source.blanco_confianza_pct
FROM desd_result_page_source source
WHERE source.result_id = page.result_id AND source.result_file_id = page.result_file_id
  AND source.pagina = page.pagina AND source.blanco = B'1';

CREATE OR REPLACE FUNCTION desd_refresh_result_page(p_result integer, p_file integer, p_page integer)
RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    IF p_result IS NULL OR p_file IS NULL OR p_page IS NULL THEN
        RETURN;
    END IF;
    DELETE FROM result_prediction WHERE result_id = p_result AND result_file_id = p_file AND pagina = p_page;
    INSERT INTO result_prediction (result_id, result_file_id, pagina, rotacion, rotacion_confianza_pct,
        inclinacion, inclinacion_confianza_pct, corte, corte_confianza_pct, legibilidad, legibilidad_confianza_pct,
        tiempo_inferencia, blanco, blanco_confianza_pct)
    SELECT * FROM desd_result_page_source
    WHERE result_id = p_result AND result_file_id = p_file AND pagina = p_page
    ON CONFLICT (result_id, result_file_id, pagina) DO NOTHING;
END;
$$;

CREATE OR REPLACE FUNCTION desd_sync_result_detail() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' THEN
        DELETE FROM result_duplicate WHERE result_item_id = NEW.id;
    END IF;
    INSERT INTO result_duplicate (result_item_id, filename, pagina1, pagina2, similitud, message)
    SELECT * FROM desd_result_duplicate_source WHERE result_item_id = NEW.id;

    IF TG_OP = 'UPDATE' THEN
        PERFORM desd_refresh_result_page(OLD.result_id, OLD.result_file_id, desd_result_int(OLD.data->>'pagina'));
        PERFORM desd_refresh_result_page(NEW.result_id, NEW.result_file_id, desd_result_int(NEW.data->>'pagina'));
        RETURN NULL;
    END IF;

    -- El tiempo de un modelo ya registrado no se suma dos veces.
    INSERT INTO result_prediction AS page (result_id, result_file_id, pagina, rotacion, rotacion_confianza_pct,
        inclinacion, inclinacion_confianza_pct, corte, corte_confianza_pct, legibilidad, legibilidad_confianza_pct,
        tiempo_inferencia, blanco, blanco_confianza_pct)
    SELECT result_id, result_file_id, pagina,
        CASE WHEN modelo = 'rode' THEN B'1' ELSE B'0' END, CASE WHEN modelo = 'rode' THEN confianza_pct END,
        CASE WHEN modelo = 'tilde' THEN B'1' ELSE B'0' END, CASE WHEN modelo = 'tilde' THEN confianza_pct END,
        CASE WHEN modelo = 'cude' THEN B'1' ELSE B'0' END, CASE WHEN modelo = 'cude' THEN confianza_pct END,
        CASE WHEN modelo = 'legibility' THEN B'1' ELSE B'0' END, CASE WHEN modelo = 'legibility' THEN confianza_pct END,
        tiempo_inferencia,
        CASE WHEN modelo = 'blanco' THEN B'1' ELSE B'0' END, CASE WHEN modelo = 'blanco' THEN confianza_pct END
    FROM desd_result_prediction_source WHERE result_item_id = NEW.id
    ON CONFLICT (result_id, result_file_id, pagina) DO UPDATE SET
        rotacion = page.rotacion | excluded.rotacion,
        rotacion_confianza_pct = COALESCE(excluded.rotacion_confianza_pct, page.rotacion_confianza_pct),
        inclinacion = page.inclinacion | excluded.inclinacion,
        inclinacion_confianza_pct = COALESCE(excluded.inclinacion_confianza_pct, page.inclinacion_confianza_pct),
        corte = page.corte | excluded.corte,
        corte_confianza_pct = COALESCE(excluded.corte_confianza_pct, page.corte_confianza_pct),
        legibilidad = page.legibilidad | excluded.legibilidad,
        legibilidad_confianza_pct = COALESCE(excluded.legibilidad_confianza_pct, page.legibilidad_confianza_pct),
        blanco = page.blanco | excluded.blanco,
        blanco_confianza_pct = COALESCE(excluded.blanco_confianza_pct, page.blanco_confianza_pct),
        tiempo_inferencia = CASE
            WHEN (page.rotacion & excluded.rotacion) | (page.inclinacion & excluded.inclinacion)
               | (page.corte & excluded.corte) | (page.legibilidad & excluded.legibilidad)
               | (page.blanco & excluded.blanco) = B'1'
            THEN page.tiempo_inferencia
            ELSE COALESCE(page.tiempo_inferencia, 0) + COALESCE(excluded.tiempo_inferencia, 0) END;
    RETURN NULL;
END;
$$;
