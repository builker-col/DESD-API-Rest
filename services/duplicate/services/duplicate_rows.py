from typing import Any


def normalize_duplicate_pairs(
    result_file_id: int,
    pairs: list[dict[str, Any]],
) -> list[dict[str, Any]]:
    """Normaliza pares a pagina1 < pagina2 y similitud en [0, 1] con 5 decimales."""
    deduped: dict[tuple[int, int], float] = {}
    for item in pairs:
        raw_p1 = item.get("pagina1")
        raw_p2 = item.get("pagina2")
        if raw_p1 is None or raw_p2 is None:
            continue
        p1, p2 = int(raw_p1), int(raw_p2)
        if p1 == p2:
            continue
        if p1 > p2:
            p1, p2 = p2, p1
        raw_sim = item.get("similitud")
        sim = float(raw_sim) if raw_sim is not None else 0.0
        if 1.0 < sim <= 100.0:
            sim /= 100.0
        sim = round(max(0.0, min(1.0, sim)), 5)
        key = (p1, p2)
        if key not in deduped or sim > deduped[key]:
            deduped[key] = sim

    file_id = int(result_file_id)
    return [
        {"result_file_id": file_id, "pagina1": p1, "pagina2": p2, "similitud": deduped[(p1, p2)]}
        for (p1, p2) in sorted(deduped)
    ]
