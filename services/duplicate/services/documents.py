"""Localiza los documentos de una tarea de duplicados en el volumen compartido."""

import os


def list_documents(folder_path: str) -> list[tuple[str, str, int | None]]:
    """Devuelve (carpeta de páginas, nombre del archivo, result_file.id) por documento.

    El API escribe <tarea>/<file_id>/<nombre>/ para que dos archivos con el mismo
    nombre no se mezclen. Las tareas encoladas antes usan <tarea>/<nombre>/ y no
    llevan id.
    """
    documents: list[tuple[str, str, int | None]] = []
    for entry in sorted(os.listdir(folder_path)):
        path = os.path.join(folder_path, entry)
        if not os.path.isdir(path):
            continue
        nested = [n for n in os.listdir(path) if os.path.isdir(os.path.join(path, n))]
        if entry.isdigit() and nested:
            documents.extend((os.path.join(path, name), name, int(entry)) for name in nested)
        else:
            documents.append((path, entry, None))
    return sorted(documents, key=lambda d: (d[2] or 0, d[1]))
