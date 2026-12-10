import json
import os
import shutil
from datetime import datetime
from config import Config
from error_reporting import capture, init_error_reporting

init_error_reporting("duplicate")

from services import *
from services import find_duplicate_pages


def process_file(task_id, folder_path, progress):
    """Procesa el archivo usando el modelo correspondiente."""
    foldernames = [name for name in os.listdir(folder_path) if os.path.isdir(os.path.join(folder_path, name))]
    for index, foldername in enumerate(foldernames, start=1):
        image_paths = [f'{folder_path}/{foldername}/{name}' for name in os.listdir(os.path.join(folder_path, foldername)) if name.endswith('.jpg')]
        image_paths = sorted(image_paths, key=lambda x: int(x.split('_')[-1].split('.')[0]))

        progress['filename'] = foldername
        database_service.update_result_status(task_id, total_files_processed=index, current_file=foldername, last_updated=datetime.now())

        _, report = find_duplicate_pages(image_paths)
        if report:
            report = [{'task_id': task_id, 'filename': foldername, **item} for item in report]
            database_service.save_result_items(task_id, report)
        else:
            database_service.save_result_item(
                task_id,
                {'task_id': task_id, 'filename': foldername, 'message': 'No se encontraron duplicados.'},
            )

    status = database_service.get_result_status(task_id)
    if status['total_files_processed'] == status['total_files']:
        database_service.update_result_status(task_id, status='COMPLETED', last_updated=datetime.now())

    # Eliminar la carpeta
    for foldername in foldernames:
        shutil.rmtree(os.path.join(folder_path, foldername))

    shutil.rmtree(folder_path)


def callback(ch, method, properties, body):
    """Callback que se ejecuta cuando se recibe una tarea."""
    task = json.loads(body)
    folder_path = task['folder_path']
    task_id = task['task_id']

    progress = {'filename': ''}
    try:
        database_service.update_result_status(task_id, status='RUNNING', last_updated=datetime.now())
        process_file(task_id, folder_path, progress)
        ch.basic_ack(delivery_tag=method.delivery_tag)
    except Exception as exc:
        print(f"[duplicate] Error procesando task={task_id}: {exc}", flush=True)
        capture(exc, stage='duplicate', task_id=task_id, filename=progress['filename'])
        try:
            database_service.update_result_status(task_id, status='FAILED', last_updated=datetime.now())
            database_service.record_failure(
                task_id,
                filename=progress['filename'],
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
