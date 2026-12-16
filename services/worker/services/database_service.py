import time
from datetime import datetime, timezone
from typing import Any

from sqlalchemy import MetaData, and_, bindparam, case, cast, create_engine, func, insert, select, text, update
from sqlalchemy.dialects.postgresql import insert as pg_insert
from sqlalchemy.engine import Connection, make_url

from config import Config
from services.db_retry import run_with_deadlock_retry
from services.deleted_tasks import DeletedTaskCache
from services.page_row import build_result_page_row, merge_result_page_rows


_SQLSERVER_UPSERT_PAGE = text("""
    UPDATE dbo.result_page
    SET es_rotado = CASE WHEN :conf_rotacion IS NOT NULL THEN :es_rotado ELSE es_rotado END,
        conf_rotacion = COALESCE(:conf_rotacion, conf_rotacion),
        es_inclinado = CASE WHEN :conf_inclinacion IS NOT NULL THEN :es_inclinado ELSE es_inclinado END,
        conf_inclinacion = COALESCE(:conf_inclinacion, conf_inclinacion),
        tiene_corte = CASE WHEN :conf_corte IS NOT NULL THEN :tiene_corte ELSE tiene_corte END,
        conf_corte = COALESCE(:conf_corte, conf_corte),
        es_ilegible = CASE WHEN :conf_legibilidad IS NOT NULL THEN :es_ilegible ELSE es_ilegible END,
        conf_legibilidad = COALESCE(:conf_legibilidad, conf_legibilidad),
        es_blanco = CASE WHEN :conf_blanco IS NOT NULL THEN :es_blanco ELSE es_blanco END,
        es_blanco_dudoso = CASE WHEN :conf_blanco IS NOT NULL THEN :es_blanco_dudoso ELSE es_blanco_dudoso END,
        conf_blanco = COALESCE(:conf_blanco, conf_blanco),
        fallo = :fallo,
        tiempo_inferencia = COALESCE(:tiempo_inferencia, tiempo_inferencia)
    WHERE result_file_id = :result_file_id AND pagina = :pagina;

    IF @@ROWCOUNT = 0
    BEGIN
        BEGIN TRY
            INSERT INTO dbo.result_page (
                result_file_id, pagina,
                es_rotado, conf_rotacion,
                es_inclinado, conf_inclinacion,
                tiene_corte, conf_corte,
                es_ilegible, conf_legibilidad,
                es_blanco, es_blanco_dudoso, conf_blanco,
                fallo, tiempo_inferencia
            ) VALUES (
                :result_file_id, :pagina,
                :es_rotado, :conf_rotacion,
                :es_inclinado, :conf_inclinacion,
                :tiene_corte, :conf_corte,
                :es_ilegible, :conf_legibilidad,
                :es_blanco, :es_blanco_dudoso, :conf_blanco,
                :fallo, :tiempo_inferencia
            );
        END TRY
        BEGIN CATCH
            IF ERROR_NUMBER() IN (2601, 2627) AND XACT_STATE() = 1
                UPDATE dbo.result_page
                SET es_rotado = CASE WHEN :conf_rotacion IS NOT NULL THEN :es_rotado ELSE es_rotado END,
                    conf_rotacion = COALESCE(:conf_rotacion, conf_rotacion),
                    es_inclinado = CASE WHEN :conf_inclinacion IS NOT NULL THEN :es_inclinado ELSE es_inclinado END,
                    conf_inclinacion = COALESCE(:conf_inclinacion, conf_inclinacion),
                    tiene_corte = CASE WHEN :conf_corte IS NOT NULL THEN :tiene_corte ELSE tiene_corte END,
                    conf_corte = COALESCE(:conf_corte, conf_corte),
                    es_ilegible = CASE WHEN :conf_legibilidad IS NOT NULL THEN :es_ilegible ELSE es_ilegible END,
                    conf_legibilidad = COALESCE(:conf_legibilidad, conf_legibilidad),
                    es_blanco = CASE WHEN :conf_blanco IS NOT NULL THEN :es_blanco ELSE es_blanco END,
                    es_blanco_dudoso = CASE WHEN :conf_blanco IS NOT NULL THEN :es_blanco_dudoso ELSE es_blanco_dudoso END,
                    conf_blanco = COALESCE(:conf_blanco, conf_blanco),
                    fallo = :fallo,
                    tiempo_inferencia = COALESCE(:tiempo_inferencia, tiempo_inferencia)
                WHERE result_file_id = :result_file_id AND pagina = :pagina;
            ELSE
                THROW;
        END CATCH
    END
""")

_SQLSERVER_MARK_PAGE_FAILED = text("""
    UPDATE dbo.result_page
    SET fallo = 1
    WHERE result_file_id = :result_file_id AND pagina = :pagina;

    IF @@ROWCOUNT = 0
    BEGIN
        BEGIN TRY
            INSERT INTO dbo.result_page (result_file_id, pagina, fallo)
            VALUES (:result_file_id, :pagina, 1);
        END TRY
        BEGIN CATCH
            IF ERROR_NUMBER() IN (2601, 2627) AND XACT_STATE() = 1
                UPDATE dbo.result_page
                SET fallo = 1
                WHERE result_file_id = :result_file_id AND pagina = :pagina;
            ELSE
                THROW;
        END CATCH
    END
""")


class DatabaseService:
    """Persiste resultados por página en result_page y actualiza el progreso en una transacción."""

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
        required_tables = {"result", "result_status", "result_page", "result_file", "activity_event", "user"}
        required_status_cols = {"total_items_expected", "total_items_processed"}
        required_page_cols = {"result_file_id", "pagina", "es_rotado", "es_blanco_dudoso", "fallo"}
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
                and required_page_cols.issubset(tables["result_page"].c.keys())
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
        self.result_page_table = tables["result_page"]
        self.result_file_table = tables["result_file"]
        self.activity_table = tables["activity_event"]
        self.user_table = tables["user"]
        status_table = tables["result_status"]
        columns = status_table.c
        processed = func.coalesce(columns.total_items_processed, 0) + bindparam("added")
        files_processed = func.coalesce(columns.total_files_processed, 0)
        file_index = bindparam("max_file_idx")
        status = case(
            # El API marca FAILED los lotes incompletos; el progreso no debe deshacerlo.
            (columns.status == "FAILED", "FAILED"),
            (and_(columns.total_items_expected.is_not(None), processed >= columns.total_items_expected), "COMPLETED"),
            else_="RUNNING",
        )
        if not self.sqlserver:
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

    def is_task_cached_deleted(self, task_id: str) -> bool:
        return self._deleted_tasks.contains(str(task_id or ""))

    def is_task_deleted(self, task_id: str) -> bool:
        """Devuelve True si la tarea fue eliminada (soft o hard delete) y cachea soft-deletes."""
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

    def _get_result_pk(self, connection: Connection, task_id: str) -> int | None:
        if self._deleted_tasks.contains(task_id):
            return None
        results = self.results_table.c
        cols = (results.id, results.deleted_at) if self.has_deleted_at else (results.id,)
        row = connection.execute(
            select(*cols).where(results.collection_id == task_id)
        ).first()
        if row is None:
            return None
        if self.has_deleted_at and row[1] is not None:
            self._deleted_tasks.add(task_id)
            return None
        return row[0]

    def _get_file_pk(self, connection: Connection, result_pk: int, filename: str) -> int | None:
        """Resuelve el archivo por nombre para mensajes que no traen result_file_id."""
        files = self.result_file_table.c
        ids = connection.scalars(
            select(files.id).where(files.result_id == result_pk, files.filename == filename)
        ).all()
        return ids[0] if len(ids) == 1 else None

    def _upsert_pages(self, connection: Connection, rows: list[dict[str, Any]]) -> None:
        if not rows:
            return
        deduped = merge_result_page_rows(rows)
        if self.sqlserver:
            for row in deduped:
                connection.execute(_SQLSERVER_UPSERT_PAGE, row)
            return

        table = self.result_page_table
        stmt = pg_insert(table).values(deduped)
        ex = stmt.excluded
        c = table.c
        stmt = stmt.on_conflict_do_update(
            index_elements=["result_file_id", "pagina"],
            set_={
                "es_rotado": case((ex.conf_rotacion.is_not(None), ex.es_rotado), else_=c.es_rotado),
                "conf_rotacion": func.coalesce(ex.conf_rotacion, c.conf_rotacion),
                "es_inclinado": case((ex.conf_inclinacion.is_not(None), ex.es_inclinado), else_=c.es_inclinado),
                "conf_inclinacion": func.coalesce(ex.conf_inclinacion, c.conf_inclinacion),
                "tiene_corte": case((ex.conf_corte.is_not(None), ex.tiene_corte), else_=c.tiene_corte),
                "conf_corte": func.coalesce(ex.conf_corte, c.conf_corte),
                "es_ilegible": case((ex.conf_legibilidad.is_not(None), ex.es_ilegible), else_=c.es_ilegible),
                "conf_legibilidad": func.coalesce(ex.conf_legibilidad, c.conf_legibilidad),
                "es_blanco": case((ex.conf_blanco.is_not(None), ex.es_blanco), else_=c.es_blanco),
                "es_blanco_dudoso": case((ex.conf_blanco.is_not(None), ex.es_blanco_dudoso), else_=c.es_blanco_dudoso),
                "conf_blanco": func.coalesce(ex.conf_blanco, c.conf_blanco),
                "fallo": ex.fallo,
                "tiempo_inferencia": func.coalesce(ex.tiempo_inferencia, c.tiempo_inferencia),
            },
        )
        connection.execute(stmt)

    def flush_page_batch(self, records: list[dict[str, Any]]) -> None:
        """Inserta/actualiza las páginas en result_page y actualiza el progreso por tarea."""
        if not records:
            return

        now = self._now()
        task_agg: dict[str, dict[str, Any]] = {}
        valid_records: list[dict[str, Any]] = []
        for record in records:
            predictions = record.get("predictions") or []
            if not predictions:
                continue
            task_id = str(record["task_id"])
            valid_records.append(record)
            agg = task_agg.setdefault(task_id, {"added": 0, "max_file_idx": 0, "filename": ""})
            agg["added"] += len(predictions)
            file_index = record.get("file_index") or 0
            if file_index >= agg["max_file_idx"]:
                agg["max_file_idx"] = file_index
                agg["filename"] = record.get("current_file") or agg["filename"]

        if not valid_records:
            return

        def _run() -> None:
            with self.engine.begin() as connection:
                result_ids = {task_id: self._get_result_pk(connection, task_id) for task_id in task_agg}
                file_ids: dict[tuple[int, str], int | None] = {}
                page_rows: list[dict[str, Any]] = []

                for record in valid_records:
                    task_id = str(record["task_id"])
                    result_pk = result_ids.get(task_id)
                    if result_pk is None:
                        continue
                    file_pk = record.get("result_file_id") or None
                    if file_pk is None:
                        fname = record.get("current_file") or ""
                        key = (result_pk, fname)
                        if key not in file_ids:
                            file_ids[key] = self._get_file_pk(connection, result_pk, fname)
                        file_pk = file_ids[key]
                    if file_pk is not None and record.get("page") is not None:
                        page_rows.append(build_result_page_row(file_pk, record["page"], record["predictions"]))

                self._upsert_pages(connection, page_rows)

                updates = sorted((pk, task_id) for task_id, pk in result_ids.items() if pk is not None)
                for result_pk, task_id in updates:
                    connection.execute(
                        self.update_progress,
                        {**task_agg[task_id], "updated_at": now, "result_pk": result_pk},
                    )

        run_with_deadlock_retry(_run)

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
        """Avanza el progreso de una página enviada a DLQ, marca fallo en result_page y registra el evento."""
        if failed_items <= 0:
            return
        now = self._now()
        def _run() -> None:
            with self.engine.begin() as connection:
                result_pk = self._get_result_pk(connection, str(task_id))
                if result_pk is None:
                    return
                resolved_file_id = result_file_id
                if resolved_file_id is None and current_file:
                    resolved_file_id = self._get_file_pk(connection, result_pk, current_file)
                if resolved_file_id is not None and page is not None:
                    if self.sqlserver:
                        connection.execute(
                            _SQLSERVER_MARK_PAGE_FAILED,
                            {"result_file_id": int(resolved_file_id), "pagina": int(page)},
                        )
                    else:
                        stmt = pg_insert(self.result_page_table).values(
                            result_file_id=int(resolved_file_id), pagina=int(page), fallo=True
                        ).on_conflict_do_update(
                            index_elements=["result_file_id", "pagina"],
                            set_={"fallo": True},
                        )
                        connection.execute(stmt)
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
                event = {
                    "actor_id": actor_id,
                    "actor_name": actor_name,
                    "action": "page_failed",
                    "target_id": str(task_id),
                    "event_source": "PROCESSING",
                    "result_id": result_pk,
                    "result_file_id": resolved_file_id,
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

        run_with_deadlock_retry(_run)

    def close(self) -> None:
        self.engine.dispose()
