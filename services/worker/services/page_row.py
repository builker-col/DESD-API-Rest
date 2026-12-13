from typing import Any


def build_result_page_row(
    result_file_id: int,
    page: int,
    predictions: list[dict[str, Any]],
) -> dict[str, Any]:
    """Convierte las predicciones de los modelos de una página en 1 fila de result_page."""
    row: dict[str, Any] = {
        "result_file_id": int(result_file_id),
        "pagina": int(page),
        "es_rotado": False,
        "conf_rotacion": None,
        "es_inclinado": False,
        "conf_inclinacion": None,
        "tiene_corte": False,
        "conf_corte": None,
        "es_ilegible": False,
        "conf_legibilidad": None,
        "es_blanco": False,
        "es_blanco_dudoso": False,
        "conf_blanco": None,
        "fallo": False,
        "tiempo_inferencia": None,
    }
    total_time = 0.0
    has_time = False

    for pred in predictions:
        model = str(pred.get("modelo", "")).strip().lower()
        cls = str(pred.get("nombre_clase", "")).strip().lower()
        raw_conf = pred.get("confianza_pct")
        conf = None
        if raw_conf is not None:
            conf = round(max(0.0, min(100.0, float(raw_conf))), 2)

        raw_time = pred.get("tiempo_inferencia")
        if raw_time is not None:
            total_time += max(0.0, float(raw_time))
            has_time = True

        if model == "rode":
            row["es_rotado"] = cls == "rotado"
            row["conf_rotacion"] = conf
        elif model == "tilde":
            row["es_inclinado"] = cls == "inclinado"
            row["conf_inclinacion"] = conf
        elif model == "cude":
            row["tiene_corte"] = cls == "con corte de informacion"
            row["conf_corte"] = conf
        elif model == "legibility":
            row["es_ilegible"] = cls == "no legible"
            row["conf_legibilidad"] = conf
        elif model == "blanco":
            is_blank = cls == "en blanco"
            row["es_blanco"] = is_blank
            row["es_blanco_dudoso"] = (not is_blank) and (cls == "dudosa")
            row["conf_blanco"] = conf

    if has_time:
        row["tiempo_inferencia"] = round(min(99999.9999, total_time), 4)
    return row


def merge_result_page_rows(rows: list[dict[str, Any]]) -> list[dict[str, Any]]:
    """Fusiona y ordena filas de un mismo lote por (result_file_id, pagina)."""
    merged: dict[tuple[int, int], dict[str, Any]] = {}
    for row in rows:
        key = (row["result_file_id"], row["pagina"])
        existing = merged.get(key)
        if existing is None:
            merged[key] = dict(row)
            continue
        if row["conf_rotacion"] is not None:
            existing["es_rotado"] = row["es_rotado"]
            existing["conf_rotacion"] = row["conf_rotacion"]
        if row["conf_inclinacion"] is not None:
            existing["es_inclinado"] = row["es_inclinado"]
            existing["conf_inclinacion"] = row["conf_inclinacion"]
        if row["conf_corte"] is not None:
            existing["tiene_corte"] = row["tiene_corte"]
            existing["conf_corte"] = row["conf_corte"]
        if row["conf_legibilidad"] is not None:
            existing["es_ilegible"] = row["es_ilegible"]
            existing["conf_legibilidad"] = row["conf_legibilidad"]
        if row["conf_blanco"] is not None:
            existing["es_blanco"] = row["es_blanco"]
            existing["es_blanco_dudoso"] = row["es_blanco_dudoso"]
            existing["conf_blanco"] = row["conf_blanco"]
        existing["fallo"] = bool(existing["fallo"] and row["fallo"])
        if row["tiempo_inferencia"] is not None:
            existing["tiempo_inferencia"] = row["tiempo_inferencia"]
    return [merged[k] for k in sorted(merged)]
