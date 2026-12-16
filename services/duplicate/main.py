import json
import os
import shutil
from datetime import datetime
from config import Config
from error_reporting import capture, init_error_reporting

init_error_reporting("duplicate")

from services import *
from services import find_duplicate_pages
from services.documents import list_documents


def process_file(task_id, folder_path, progress):
    """Procesa el archivo usando el modelo correspondiente."""
    for index, (doc_dir, filename, file_id) in enumerate(list_documents(folder_path), start=1):
        image_paths = [f'{doc_dir}/{name}' for name in os.listdir(doc_dir) if name.endswith('.jpg')]
        image_paths = sorted(image_paths, key=lambda x: int(x.split('_')[-1].split('.')[0]))

        progress['filename'] = filename
        progress['file_id'] = file_id
        database_service.update_result_status(task_id, total_files_processed=index, current_file=filename, last_updated=datetime.now())

        _, report = find_duplicate_pages(image_paths)
        database_service.save_file_duplicates(task_id, filename, report, file_id=file_id)

    status = database_service.get_result_status(task_id)
    if status['total_files_processed'] == status['total_files']:
        database_service.update_result_status(task_id, status='COMPLETED', last_updated=datetime.now())

    # Eliminar la carpeta
    shutil.rmtree(folder_path)


def callback(ch, method, properties, body):
    """Callback que se ejecuta cuando se recibe una tarea."""
    task = json.loads(body)
    folder_path = task['folder_path']
    task_id = task['task_id']

    progress = {'filename': ''}
    try:
        if database_service.is_task_deleted(task_id):
            print(f"[duplicate] Tarea {task_id} eliminada; descartando mensaje.", flush=True)
            shutil.rmtree(folder_path, ignore_errors=True)
            ch.basic_ack(delivery_tag=method.delivery_tag)
            return
        database_service.update_result_status(task_id, status='RUNNING', last_updated=datetime.now())
        process_file(task_id, folder_path, progress)
        ch.basic_ack(delivery_tag=method.delivery_tag)
    except Exception as exc:
        if not os.path.isdir(folder_path) and database_service.is_task_deleted(task_id):
            print(f"[duplicate] Tarea {task_id} eliminada durante el proceso; descartando mensaje.", flush=True)
            ch.basic_ack(delivery_tag=method.delivery_tag)
            return
        print(f"[duplicate] Error procesando task={task_id}: {exc}", flush=True)
        capture(exc, stage='duplicate', task_id=task_id, filename=progress['filename'])
        try:
            database_service.update_result_status(task_id, status='FAILED', last_updated=datetime.now())
            database_service.record_failure(
                task_id,
                filename=progress['filename'],
                file_id=progress.get('file_id'),
                error_code=type(exc).__name__,
                message_id=properties.message_id,
                attempt=2 if method.redelivered else 1,
            )
        except Exception as db_exc:
            print(f"[duplicate] Error registrando el fallo de task={task_id}: {db_exc}", flush=True)
            capture(db_exc, stage='duplicate_record_failure', task_id=task_id)
        ch.basic_nack(delivery_tag=method.delivery_tag, requeue=False)


if Config.DEBUG:
    database_service = DatabaseService()
    process_file('testing', 'data/', {})
else:
    messaging_service = MessagingService()
    database_service = DatabaseService()

    messaging_service.consume(callback)
