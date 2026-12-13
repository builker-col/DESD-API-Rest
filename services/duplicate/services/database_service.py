import time
from datetime import datetime, timezone
from typing import Any

from sqlalchemy import MetaData, create_engine, insert, select, text, update
from sqlalchemy.dialects.postgresql import insert as pg_insert
from sqlalchemy.engine import make_url

from config import Config
from services.duplicate_rows import normalize_duplicate_pairs


_SQLSERVER_UPSERT_DUPLICATE = text("""
    IF NOT EXISTS (
        SELECT 1 FROM dbo.result_duplicate WITH (UPDLOCK, HOLDLOCK)
        WHERE result_file_id = :result_file_id AND pagina1 = :pagina1 AND pagina2 = :pagina2
    )
        INSERT INTO dbo.result_duplicate (result_file_id, pagina1, pagina2, similitud)
        VALUES (:result_file_id, :pagina1, :pagina2, :similitud);
""")


class DatabaseService:
    """Persiste los hallazgos en result_duplicate y marca result_file.dup_revisado."""

    def __init__(self) -> None:
        self.sqlserver = Config.DB_ENGINE == "sqlserver"
        if self.sqlserver:
            if not Config.SQLSERVER_ODBC_URI or make_url(Config.SQLSERVER_ODBC_URI).drivername != "mssql+pyodbc":
                raise ValueError("SQLSERVER_ODBC_URI debe usar el formato mssql+pyodbc://")
            self.engine = create_engine(Config.SQLSERVER_ODBC_URI, pool_pre_ping=True, fast_executemany=True)
        elif Config.DB_ENGINE == "postgres":
            if not Config.POSTGRES_URI:
                raise ValueError("POSTGRES_URI es obligatoria para usar PostgreSQL")
            self.engine = create_engine(Config.POSTGRES_URI, pool_pre_ping=True)
        else:
            raise ValueError(f"DB_ENGINE no válido: {Config.DB_ENGINE}")

        schema = "dbo" if self.sqlserver else None
        required_tables = {"result", "result_status", "result_duplicate", "result_file", "activity_event", "user"}
        required_dup_cols = {"result_file_id", "pagina1", "pagina2", "similitud"}
        for attempt in range(1, 31):
            metadata = MetaData()
            metadata.reflect(
                bind=self.engine, schema=schema, only=lambda name, _: name in required_tables,
                resolve_fks=False,
            )
            tables = {table.name: table for table in metadata.tables.values()}
            if (
                required_tables.issubset(tables)
                and required_dup_cols.issubset(tables["result_duplicate"].c.keys())
                and "dup_revisado" in tables["result_file"].c
                and "event_source" in tables["activity_event"].c
            ):
                break
            if attempt == 30:
                raise RuntimeError(f"El esquema de resultados en {Config.DB_ENGINE} está incompleto")
            print(f"[DatabaseService] Esperando esquema en {Config.DB_ENGINE} (intento {attempt}/30)...", flush=True)
            time.sleep(2)

        self.results_table = tables["result"]
        self.result_status_table = tables["result_status"]
        self.result_duplicate_table = tables["result_duplicate"]
        self.result_file_table = tables["result_file"]
        self.activity_table = tables["activity_event"]
        self.user_table = tables["user"]

    def _result_id(self, task_id: str):
        return select(self.results_table.c.id).where(self.results_table.c.collection_id == task_id)

    def _file_id(self, connection, result_id: int, filename: str) -> int | None:
        files = self.result_file_table.c
        ids = connection.scalars(
            select(files.id).where(files.result_id == result_id, files.filename == filename)
        ).all()
        return ids[0] if len(ids) == 1 else None

    def record_failure(
        self,
        task_id: Any,
        *,
        filename: str = "",
        error_code: str = "",
        message_id: str | None = None,
        attempt: int = 1,
    ) -> None:
        """Registra en la actividad un lote de duplicados que no se pudo procesar."""
        results, users = self.results_table.c, self.user_table.c
        with self.engine.begin() as connection:
            row = connection.execute(
                select(results.id, users.id, users.username)
                .join_from(self.results_table, self.user_table, results.user_id == users.id)
                .where(results.collection_id == str(task_id))
            ).first()
            if row is None:
                return
            result_id, actor_id, actor_name = row
            connection.execute(insert(self.activity_table).values(
                actor_id=actor_id,
                actor_name=actor_name,
                action="document_failed",
                target_id=str(task_id),
                event_source="PROCESSING",
                result_id=result_id,
                result_file_id=self._file_id(connection, result_id, filename) if filename else None,
                model_name="dude",
                processing_stage="duplicate",
                attempt_number=attempt,
                message_id=message_id,
                error_code=error_code[:64] or None,
            ))

    def save_file_duplicates(self, task_id: Any, filename: str, pairs: list[dict[str, Any]]) -> None:
        """Guarda los pares duplicados de un archivo y marca dup_revisado = 1 en una transacción."""
        task_id_str = str(task_id)
        with self.engine.begin() as connection:
            result_id = connection.scalar(self._result_id(task_id_str))
            if result_id is None:
                print(f"[DatabaseService] No se encontró result con collection_id={task_id_str} al guardar duplicados.")
                return
            file_id = self._file_id(connection, result_id, filename)
            if file_id is None:
                print(f"[DatabaseService] No se encontró result_file para task={task_id_str} filename={filename}.")
                return

            rows = normalize_duplicate_pairs(file_id, pairs)
            if rows:
                if self.sqlserver:
                    for row in rows:
                        connection.execute(_SQLSERVER_UPSERT_DUPLICATE, row)
                else:
                    stmt = pg_insert(self.result_duplicate_table).values(rows).on_conflict_do_nothing(
                        index_elements=["result_file_id", "pagina1", "pagina2"]
                    )
                    connection.execute(stmt)

            connection.execute(
                update(self.result_file_table)
                .where(self.result_file_table.c.id == file_id)
                .values(dup_revisado=True)
            )

    def update_result_status(self, result_id: Any, **kwargs: Any) -> None:
        """Actualiza campos de result_status a partir del identificador de la tarea."""
        last_updated = kwargs.get("last_updated")
        if self.sqlserver and isinstance(last_updated, datetime):
            kwargs["last_updated"] = last_updated.astimezone(timezone.utc).replace(tzinfo=None)

        with self.engine.begin() as connection:
            result_pk = connection.scalar(self._result_id(str(result_id)))
            if result_pk is None:
                print(f"[DatabaseService] No se encontró result con collection_id={result_id} para actualizar status.")
                return
            connection.execute(
                update(self.result_status_table)
                .where(self.result_status_table.c.result_id == result_pk)
                .values(**kwargs)
            )

    def get_result_status(self, result_id: Any) -> dict[str, Any]:
        """Obtiene el estado asociado al identificador de la tarea."""
        columns = self.result_status_table.c
        with self.engine.connect() as connection:
            result_pk = connection.scalar(self._result_id(str(result_id)))
            if result_pk is None:
                print(f"[DatabaseService] No se encontró result con collection_id={result_id} al consultar status.")
                return {"total_files": 0, "total_files_processed": 0, "status": "PENDING"}

            row = connection.execute(
                select(columns.total_files, columns.total_files_processed, columns.status)
                .where(columns.result_id == result_pk)
            ).first()
            if row is None:
                return {"total_files": 0, "total_files_processed": 0, "status": "PENDING"}

            total_files, total_files_processed, status = row
            return {
                "total_files": total_files or 0,
                "total_files_processed": total_files_processed or 0,
                "status": getattr(status, "value", status) or "PENDING",
            }

    def close(self) -> None:
        self.engine.dispose()
