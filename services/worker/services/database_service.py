import json
import time
from datetime import datetime, timezone
from typing import Any

from sqlalchemy import MetaData, and_, bindparam, case, cast, create_engine, func, insert, select, update
from sqlalchemy.engine import Connection, make_url

from config import Config


class DatabaseService:
    """Persiste resultados y actualiza el progreso de cada tarea en una sola transacción."""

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
        required_status_cols = {"total_items_expected", "total_items_processed"}
        for attempt in range(1, 31):
            metadata = MetaData()
            metadata.reflect(
                bind=self.engine, schema=schema, only=lambda name, _: name in required_tables,
                resolve_fks=False,
            )
            tables = {table.name: table for table in metadata.tables.values()}
            if (
                required_tables.issubset(tables)
                and required_status_cols.issubset(tables["result_status"].c.keys())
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
        self.result_item_table = tables["result_item"]
        self.result_file_table = tables["result_file"]
        self.activity_table = tables["activity_event"]
        self.user_table = tables["user"]
        status_table = tables["result_status"]
        columns = status_table.c
        processed = func.coalesce(columns.total_items_processed, 0) + bindparam("added")
        files_processed = func.coalesce(columns.total_files_processed, 0)
        file_index = bindparam("max_file_idx")
        status = case(
            (and_(columns.total_items_expected.is_not(None), processed >= columns.total_items_expected), "COMPLETED"),
            else_="RUNNING",
        )
        if not self.sqlserver:
            # PostgreSQL stores this field as an enum. SQL Server stores it as a string.
            status = cast(status, columns.status.type)

        self.update_progress = (
            update(status_table)
            .where(columns.result_id == bindparam("result_pk"))
            .values(
                total_items_processed=processed,
                total_files_processed=case((file_index > files_processed, file_index), else_=files_processed),
                current_file=bindparam("filename"),
                status=status,
                last_updated=bindparam("updated_at", type_=columns.last_updated.type),
            )
        )
        self.update_failed_page = self.update_progress.values(
            current_file=func.coalesce(func.nullif(bindparam("filename"), ""), columns.current_file)
        )

    def _now(self) -> datetime:
        if self.sqlserver:
            return datetime.now(timezone.utc).replace(tzinfo=None)
        return datetime.now()

    def _get_result_pk(self, connection: Connection, task_id: str) -> int | None:
        return connection.scalar(
            select(self.results_table.c.id).where(self.results_table.c.collection_id == task_id)
        )

    def _get_result_keys(self, connection: Connection, task_id: str) -> tuple[int | None, int | None]:
        """Devuelve (id, empresa_id) del resultado, o (None, None) si no existe."""
        results = self.results_table.c
        row = connection.execute(
            select(results.id, results.empresa_id).where(results.collection_id == task_id)
        ).first()
        return (row[0], row[1]) if row else (None, None)

    def _get_file_pk(self, connection: Connection, result_pk: int, filename: str) -> int | None:
        """Resuelve el archivo por nombre para mensajes que no traen result_file_id."""
        files = self.result_file_table.c
        ids = connection.scalars(
            select(files.id).where(files.result_id == result_pk, files.filename == filename)
        ).all()
        return ids[0] if len(ids) == 1 else None

    def flush_page_batch(self, records: list[dict[str, Any]]) -> None:
        """Inserta los resultados en lote y actualiza los contadores por tarea."""
        if not records:
            return

        now = self._now()
        all_rows = []
        task_agg: dict[str, dict[str, Any]] = {}
        for record in records:
            items = record["items"]
            if not items:
                continue

            task_id = str(record["task_id"])
            all_rows.extend({
                "task_id": task_id,
                "result_file_id": record.get("result_file_id") or None,
                "data": json.dumps(item, ensure_ascii=False, allow_nan=False) if self.sqlserver else item,
                "created_at": now,
            } for item in items)

            agg = task_agg.setdefault(task_id, {"added": 0, "max_file_idx": 0, "filename": ""})
            agg["added"] += len(items)
            file_index = record.get("file_index") or 0
            if file_index >= agg["max_file_idx"]:
                agg["max_file_idx"] = file_index
                agg["filename"] = record.get("current_file") or agg["filename"]

        if not all_rows:
            return

        with self.engine.begin() as connection:
            result_keys = {task_id: self._get_result_keys(connection, task_id) for task_id in task_agg}
            result_ids = {task_id: keys[0] for task_id, keys in result_keys.items()}
            file_ids: dict[tuple[int, str], int | None] = {}
            for row in all_rows:
                result_pk, row["empresa_id"] = result_keys[row["task_id"]]
                row["result_id"] = result_pk
                if result_pk is None:
                    row["result_file_id"] = None
                elif row["result_file_id"] is None:
                    item = row["data"] if isinstance(row["data"], dict) else json.loads(row["data"])
                    key = (result_pk, item.get("nombre_archivo", ""))
                    if key not in file_ids:
                        file_ids[key] = self._get_file_pk(connection, *key)
                    row["result_file_id"] = file_ids[key]
            # SQL Server rejects OUTPUT without INTO on tables with a trigger.
            connection.execute(insert(self.result_item_table).inline(), all_rows)

            # Lock status rows in a consistent order across worker replicas.
            updates = sorted((pk, task_id) for task_id, pk in result_ids.items() if pk is not None)
            for result_pk, task_id in updates:
                connection.execute(
                    self.update_progress,
                    {**task_agg[task_id], "updated_at": now, "result_pk": result_pk},
                )

    def record_failed_page(
        self,
        task_id: str,
        failed_items: int,
        current_file: str = "",
        file_index: int = 0,
        *,
        result_file_id: int | None = None,
        page: int | None = None,
        models: list[str] | None = None,
        stage: str = "",
        error_code: str = "",
        message_id: str | None = None,
        attempt: int = 1,
    ) -> None:
        """Avanza el progreso de una página enviada a DLQ y registra el fallo."""
        if failed_items <= 0:
            return
        now = self._now()
        with self.engine.begin() as connection:
            result_pk = self._get_result_pk(connection, str(task_id))
            if result_pk is None:
                return
            connection.execute(
                self.update_failed_page,
                {
                    "added": failed_items,
                    "max_file_idx": file_index or 0,
                    "filename": current_file or "",
                    "updated_at": now,
                    "result_pk": result_pk,
                },
            )
            results, users = self.results_table.c, self.user_table.c
            actor_id, actor_name = connection.execute(
                select(users.id, users.username)
                .join_from(self.results_table, self.user_table, results.user_id == users.id)
                .where(results.id == result_pk)
            ).one()
            if result_file_id is None and current_file:
                result_file_id = self._get_file_pk(connection, result_pk, current_file)
            event = {
                "actor_id": actor_id,
                "actor_name": actor_name,
                "action": "page_failed",
                "target_id": str(task_id),
                "event_source": "PROCESSING",
                "result_id": result_pk,
                "result_file_id": result_file_id,
                "page_number": page,
                "processing_stage": stage or None,
                "attempt_number": attempt,
                "message_id": message_id,
                "error_code": error_code[:64] or None,
            }
            connection.execute(
                insert(self.activity_table),
                [{**event, "model_name": model} for model in (models or [None])],
            )

    def close(self) -> None:
        self.engine.dispose()
