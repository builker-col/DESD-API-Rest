import json
import time
from datetime import datetime, timezone
from typing import Any

from sqlalchemy import MetaData, create_engine, insert, select, update
from sqlalchemy.engine import make_url

from config import Config


class DatabaseService:
    """Persiste los resultados y estados de la detección de duplicados."""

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
        required_tables = {"result", "result_status", "result_item", "result_file", "activity_event", "user"}
        for attempt in range(1, 31):
            metadata = MetaData()
            metadata.reflect(
                bind=self.engine, schema=schema, only=lambda name, _: name in required_tables,
                resolve_fks=False,
            )
            tables = {table.name: table for table in metadata.tables.values()}
            if (
                required_tables.issubset(tables)
                and "result_file_id" in tables["result_item"].c
                and "empresa_id" in tables["result_item"].c
                and "event_source" in tables["activity_event"].c
            ):
                break
            if attempt == 30:
                raise RuntimeError(f"El esquema de resultados en {Config.DB_ENGINE} está incompleto")
            print(f"[DatabaseService] Esperando esquema en {Config.DB_ENGINE} (intento {attempt}/30)...", flush=True)
            time.sleep(2)

        self.results_table = tables["result"]
        self.result_status_table = tables["result_status"]
        self.result_item_table = tables["result_item"]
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

    def save_result_item(self, task_id: Any, data: dict[str, Any]) -> None:
        self.save_result_items(task_id, [data])

    def save_result_items(self, task_id: Any, items: list[dict[str, Any]]) -> None:
        """Inserta los hallazgos de un archivo en una sola transacción."""
        if not items:
            return

        task_id = str(task_id)
        now = datetime.now(timezone.utc).replace(tzinfo=None) if self.sqlserver else datetime.now()
        rows = [
            {
                "task_id": task_id,
                "data": json.dumps(item, ensure_ascii=False, allow_nan=False) if self.sqlserver else item,
                "created_at": now,
            }
            for item in items
        ]
        with self.engine.begin() as connection:
            results = self.results_table.c
            keys = connection.execute(
                select(results.id, results.empresa_id).where(results.collection_id == task_id)
            ).first()
            result_id, empresa_id = keys if keys else (None, None)
            file_ids: dict[str, int | None] = {}
            for row, item in zip(rows, items):
                filename = item.get("filename", "")
                if result_id is not None and filename not in file_ids:
                    file_ids[filename] = self._file_id(connection, result_id, filename)
                row["result_id"] = result_id
                row["empresa_id"] = empresa_id
                row["result_file_id"] = file_ids.get(filename)
            # SQL Server rejects OUTPUT without INTO on tables with a trigger.
            connection.execute(insert(self.result_item_table).inline(), rows)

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
