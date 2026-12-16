"""Worker unificado multi-modelo con pipeline solapado de 3 etapas:

Etapa 1 (Prefetch threads): lee y decodifica la página N+1 y genera tensores compartidos (960/640) en paralelo.
Etapa 2 (Inference thread): ejecuta todos los modelos solicitados en paralelo sobre tensores ya listos.
Etapa 3 (Batched DB writer): agrupa páginas terminadas en 1 bulk INSERT + 1 UPDATE atómico en PostgreSQL,
                             elimina las imágenes de /shared-data (tmpfs) y envía ACK thread-safe a RabbitMQ.
"""

import json
import os
import queue
import threading
import time
from config import Config
from error_reporting import capture, init_error_reporting

init_error_reporting("worker")

from services import *
from utils.preprocess_image import load_image

PREFETCH_THREADS = int(os.getenv('WORKER_PREFETCH_THREADS', '2'))
DB_BATCH_SIZE = int(os.getenv('WORKER_DB_BATCH_SIZE', '8'))
DB_FLUSH_WINDOW_MS = float(os.getenv('WORKER_DB_FLUSH_WINDOW_MS', '15'))

messaging_service = MessagingService()
inference_service = InferenceService()
database_service = DatabaseService()

CLASS_TRANSLATION = {
    'tilted': 'inclinado',
    'no tilted': 'no inclinado',
    'rotated': 'rotado',
    'no_rotated': 'no rotado',
    'cut': 'con corte de informacion',
    'no_cut': 'sin corte de informacion',
    'unreadable': 'no legible',
    'readable': 'legible',
}

raw_queue: queue.Queue = queue.Queue(maxsize=16)
ready_queue: queue.Queue = queue.Queue(maxsize=6)
db_queue: queue.Queue = queue.Queue(maxsize=32)


def postprocess(model_name: str, results):
    """Postprocesa la salida de un modelo específico."""
    if isinstance(results, dict):
        return float(results['confidence']), results['class_name']
    output = results[0][0]
    raw_class = Config.MODELS[model_name]['names'][int(output.argmax())]
    class_name = CLASS_TRANSLATION.get(raw_class, raw_class)
    return float(output.max()), class_name


def _cleanup_file(file_path: str) -> None:
    """Elimina la imagen procesada y remueve el directorio de la tarea si ya quedó vacío."""
    try:
        os.remove(file_path)
    except FileNotFoundError:
        pass
    except OSError as exc:
        print(f"[cleanup] No se pudo eliminar {file_path}: {exc}", flush=True)

    parent_dir = os.path.dirname(file_path)
    if parent_dir and parent_dir.startswith('/shared-data/') and parent_dir != '/shared-data':
        try:
            os.rmdir(parent_dir)
        except OSError:
            pass


def _record_failure(task: dict, stage: str, exc: Exception) -> None:
    """Cuenta la página como procesada y deja constancia del error."""
    models = task.get('models') or ([task['model_name']] if 'model_name' in task else [])
    capture(exc, stage=stage, task_id=task.get('task_id'), filename=task.get('filename'), page=task.get('page'))
    try:
        database_service.record_failed_page(
            task_id=task.get('task_id', ''),
            failed_items=max(1, len(models)),
            current_file=task.get('filename', ''),
            file_index=task.get('file_index') or 0,
            result_file_id=task.get('result_file_id') or None,
            page=task.get('page'),
            models=models,
            stage=stage,
            error_code=type(exc).__name__,
            message_id=task.get('message_id'),
            attempt=task.get('attempt', 1),
        )
    except Exception as db_exc:
        print(f"[{stage}] Error actualizando contador tras fallo: {db_exc}", flush=True)
        capture(db_exc, stage=f"{stage}_record_failure", task_id=task.get('task_id'))


def _prefetch_loop() -> None:
    """Etapa 1: decodifica JPEG y genera blobs NCHW float32 mientras la etapa 2 infiere la página previa."""
    while True:
        delivery_tag, task = raw_queue.get()
        file_path = task['file_path']
        task_id = str(task.get('task_id') or '')
        models = task.get('models') or ([task['model_name']] if 'model_name' in task else [])
        try:
            if database_service.is_task_cached_deleted(task_id):
                _cleanup_file(file_path)
                messaging_service.ack_threadsafe(delivery_tag)
                continue
            if not os.path.exists(file_path):
                if database_service.is_task_deleted(task_id):
                    print(
                        f"[prefetch] Tarea {task_id} eliminada; descartando página {task.get('page')}",
                        flush=True,
                    )
                    messaging_service.ack_threadsafe(delivery_tag)
                    continue
                raise FileNotFoundError(f"File not found: {file_path}")
            img = load_image(file_path)
            valid_models, blobs_by_size = inference_service.prepare_blobs(img, models)
            ready_queue.put((delivery_tag, task, valid_models, blobs_by_size))
        except Exception as exc:
            if not os.path.exists(file_path) and database_service.is_task_deleted(task_id):
                print(
                    f"[prefetch] Tarea {task_id} eliminada durante lectura; descartando página {task.get('page')}",
                    flush=True,
                )
                messaging_service.ack_threadsafe(delivery_tag)
                continue
            print(f"[prefetch] Error en {file_path}: {exc}", flush=True)
            _cleanup_file(file_path)
            _record_failure(task, 'prefetch', exc)
            messaging_service.nack_threadsafe(delivery_tag, requeue=False)
        finally:
            raw_queue.task_done()


def _inference_loop() -> None:
    """Etapa 2: infiere todos los modelos solicitados en paralelo sobre tensores ya preprocesados."""
    while True:
        delivery_tag, task, valid_models, blobs_by_size = ready_queue.get()
        try:
            inferences = inference_service.infer_prepared(valid_models, blobs_by_size)
            predictions = []
            for model_name, raw_results, inference_time in inferences:
                confidence, class_name = postprocess(model_name, raw_results)
                predictions.append({
                    'modelo': model_name,
                    'nombre_clase': class_name,
                    'confianza_pct': round(max(0.0, min(100.0, float(confidence) * 100.0)), 2),
                    'tiempo_inferencia': max(0.0, float(inference_time)),
                })
            db_queue.put((delivery_tag, task, predictions))
        except Exception as exc:
            print(f"[inference] Error en {task.get('file_path')}: {exc}", flush=True)
            _cleanup_file(task['file_path'])
            _record_failure(task, 'inference', exc)
            messaging_service.nack_threadsafe(delivery_tag, requeue=False)
        finally:
            ready_queue.task_done()


def _db_writer_loop() -> None:
    """Etapa 3: agrupa páginas en micro-lotes (1 transacción PG), borra temporales y envía ACK."""
    flush_window_s = DB_FLUSH_WINDOW_MS / 1000.0
    while True:
        first = db_queue.get()
        batch = [first]
        deadline = time.perf_counter() + flush_window_s

        while len(batch) < DB_BATCH_SIZE:
            remaining = deadline - time.perf_counter()
            if remaining <= 0:
                break
            try:
                batch.append(db_queue.get(timeout=remaining))
            except queue.Empty:
                break

        records = [
            {
                'task_id': task['task_id'],
                'result_file_id': task.get('result_file_id'),
                'page': task['page'],
                'predictions': predictions,
                'current_file': task['filename'],
                'file_index': task['file_index'],
            }
            for (_tag, task, predictions) in batch
        ]

        try:
            database_service.flush_page_batch(records)
            for delivery_tag, task, _predictions in batch:
                _cleanup_file(task['file_path'])
                messaging_service.ack_threadsafe(delivery_tag)
            print(
                f"[db_writer] Flushed batch of {len(batch)} page(s) ({sum(len(r['predictions']) for r in records)} model predictions)",
                flush=True,
            )
        except Exception as exc:
            print(f"[db_writer] Error guardando lote en BD: {exc}", flush=True)
            capture(exc, stage='db_writer', batch_size=len(batch))
            for delivery_tag, _task, _predictions in batch:
                messaging_service.nack_threadsafe(delivery_tag, requeue=True)
        finally:
            for _ in batch:
                db_queue.task_done()


def callback(ch, method, properties, body):
    """Recibe el mensaje de RabbitMQ y lo inyecta sin bloquear al pipeline de prefetch."""
    task = json.loads(body)
    task['message_id'] = properties.message_id
    task['attempt'] = 2 if method.redelivered else 1
    raw_queue.put((method.delivery_tag, task))


# Lanzar hilos del pipeline de 3 etapas
for _i in range(max(1, PREFETCH_THREADS)):
    threading.Thread(target=_prefetch_loop, daemon=True, name=f"prefetch-{_i}").start()
threading.Thread(target=_inference_loop, daemon=True, name="inference").start()
threading.Thread(target=_db_writer_loop, daemon=True, name="db-writer").start()

# Conectar a RabbitMQ y consumir tareas en el hilo principal
messaging_service.consume(callback)
