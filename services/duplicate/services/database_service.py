import time
from datetime import datetime, timezone
from typing import Any

from sqlalchemy import MetaData, create_engine, insert, select, text, update
from sqlalchemy.dialects.postgresql import insert as pg_insert
from sqlalchemy.engine import make_url

from config import Config
from services.db_retry import run_with_deadlock_retry
from services.deleted_tasks import DeletedTaskCache
from services.duplicate_rows import normalize_duplicate_pairs


_SQLSERVER_UPSERT_DUPLICATE = text("""
    BEGIN TRY
        INSERT INTO dbo.result_duplicate (result_file_id, pagina1, pagina2, similitud)
        VALUES (:result_file_id, :pagina1, :pagina2, :similitud);
    END TRY
    BEGIN CATCH
        IF ERROR_NUMBER() NOT IN (2601, 2627) OR XACT_STATE() <> 1
            THROW;
    END CATCH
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
        self.has_deleted_at = "deleted_at" in self.results_table.c
        self._deleted_tasks = DeletedTaskCache()
        self.result_status_table = tables["result_status"]
        self.result_duplicate_table = tables["result_duplicate"]
        self.result_file_table = tables["result_file"]
        self.activity_table = tables["activity_event"]
        self.user_table = tables["user"]

    def is_task_deleted(self, task_id: Any) -> bool:
        """Devuelve True si la tarea fue eliminada (soft o hard delete)."""
        task_key = str(task_id or "")
        if not task_key:
            return False
        if self._deleted_tasks.contains(task_key):
            return True
        results = self.results_table.c
        cols = (results.id, results.deleted_at) if self.has_deleted_at else (results.id,)
        with self.engine.connect() as connection:
            row = connection.execute(
                select(*cols).where(results.collection_id == task_key)
            ).first()
        if row is None:
            return True
        if self.has_deleted_at and row[1] is not None:
            self._deleted_tasks.add(task_key)
            return True
        return False

    def _result_id(self, task_id: str):
        results = self.results_table.c
        stmt = select(results.id).where(results.collection_id == task_id)
        if self.has_deleted_at:
            stmt = stmt.where(results.deleted_at.is_(None))
        return stmt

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
        file_id: int | None = None,
        error_code: str = "",
        message_id: str | None = None,
        attempt: int = 1,
    ) -> None:
        """Registra en la actividad un lote de duplicados que no se pudo procesar."""
        results, users = self.results_table.c, self.user_table.c
        def _run() -> None:
            with self.engine.begin() as connection:
                query = (
                    select(results.id, users.id, users.username)
                    .join_from(self.results_table, self.user_table, results.user_id == users.id)
                    .where(results.collection_id == str(task_id))
                )
                if self.has_deleted_at:
                    query = query.where(results.deleted_at.is_(None))
                row = connection.execute(query).first()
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
                    result_file_id=file_id or (self._file_id(connection, result_id, filename) if filename else None),
                    model_name="dude",
                    processing_stage="duplicate",
                    attempt_number=attempt,
                    message_id=message_id,
                    error_code=error_code[:64] or None,
                ))

        run_with_deadlock_retry(_run)

    def save_file_duplicates(
        self, task_id: Any, filename: str, pairs: list[dict[str, Any]], *, file_id: int | None = None
    ) -> None:
        """Guarda los pares duplicados de un archivo y marca dup_revisado = 1 en una transacción."""
        task_id_str = str(task_id)
        def _run() -> None:
            with self.engine.begin() as connection:
                result_id = connection.scalar(self._result_id(task_id_str))
                if result_id is None:
                    print(f"[DatabaseService] No se encontró result con collection_id={task_id_str} al guardar duplicados.")
                    return
                # El nombre puede repetirse en el lote; solo se usa en tareas sin id.
                resolved_id = file_id or self._file_id(connection, result_id, filename)
                if resolved_id is None:
                    print(f"[DatabaseService] No se encontró result_file para task={task_id_str} filename={filename}.")
                    return

                rows = normalize_duplicate_pairs(resolved_id, pairs)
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
                    .where(self.result_file_table.c.id == resolved_id)
                    .values(dup_revisado=True)
                )

        run_with_deadlock_retry(_run)

    def update_result_status(self, result_id: Any, **kwargs: Any) -> None:
        """Actualiza campos de result_status a partir del identificador de la tarea."""
        last_updated = kwargs.get("last_updated")
        if self.sqlserver and isinstance(last_updated, datetime):
            kwargs["last_updated"] = last_updated.astimezone(timezone.utc).replace(tzinfo=None)

        def _run() -> None:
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

        run_with_deadlock_retry(_run)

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
