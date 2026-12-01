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
        required_tables = {"result", "result_status", "result_item"}
        required_status_cols = {"total_items_expected", "total_items_processed"}
        for attempt in range(1, 31):
            metadata = MetaData()
            metadata.reflect(
                bind=self.engine, schema=schema, only=lambda name, _: name in required_tables,
                resolve_fks=False,
            )
            tables = {table.name: table for table in metadata.tables.values()}
            if required_tables.issubset(tables) and required_status_cols.issubset(tables["result_status"].c.keys()):
                break
            if attempt == 30:
                raise RuntimeError(f"El esquema de resultados en {Config.DB_ENGINE} está incompleto")
            print(f"[DatabaseService] Esperando esquema en {Config.DB_ENGINE} (intento {attempt}/30)...", flush=True)
            time.sleep(2)

        self.results_table = tables["result"]
        self.result_item_table = tables["result_item"]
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
            result_ids = {task_id: self._get_result_pk(connection, task_id) for task_id in task_agg}
            for row in all_rows:
                row["result_id"] = result_ids[row["task_id"]]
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
    ) -> None:
        """Avanza el progreso por los resultados esperados de una página enviada a DLQ."""
        if failed_items <= 0:
            return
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
                    "updated_at": self._now(),
                    "result_pk": result_pk,
                },
            )

    def close(self) -> None:
        self.engine.dispose()
