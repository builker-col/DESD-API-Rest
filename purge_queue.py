"""Quita de la cola del worker las páginas cuyo archivo ya no existe (lotes eliminados).

Ejecutar con el worker detenido. Sin --apply solo cuenta y no cambia nada.
"""
import collections
import json
import os
import sys

import pika

SHARED_DIR = "/shared-data"
apply = "--apply" in sys.argv
queue = os.getenv("QUEUE_NAME", "queue_worker")

if not os.path.isdir(SHARED_DIR) or not os.listdir(SHARED_DIR):
    sys.exit(f"{SHARED_DIR} está vacío o sin montar: no se toca la cola.")

connection = pika.BlockingConnection(pika.ConnectionParameters(
    host=os.getenv("RABBITMQ_HOST", "rabbitmq"),
    credentials=pika.PlainCredentials(os.environ["RABBITMQ_USER"], os.environ["RABBITMQ_PASS"]),
    heartbeat=0,
))
channel = connection.channel()
channel.confirm_delivery()

total = channel.queue_declare(queue=queue, passive=True).method.message_count
keep, drop = collections.Counter(), collections.Counter()

for _ in range(total):
    method, properties, body = channel.basic_get(queue=queue, auto_ack=False)
    if method is None:
        break
    try:
        task = json.loads(body)
        task_id, missing = task["task_id"], not os.path.exists(task["file_path"])
    except (ValueError, KeyError, TypeError):
        task_id, missing = "(mensaje no reconocido)", False
    (drop if missing else keep)[task_id] += 1
    if apply:
        if not missing:
            # Se vuelve a encolar antes de confirmar, para no perderlo si algo falla.
            channel.basic_publish("", queue, body, properties=properties, mandatory=True)
        channel.basic_ack(method.delivery_tag)

# Sin --apply, cerrar la conexión devuelve a la cola todo lo leído.
connection.close()

for title, counts in (("SE DESCARTAN" if apply else "Se descartarían", drop),
                      ("SE CONSERVAN" if apply else "Se conservarían", keep)):
    print(f"\n{title}: {sum(counts.values())} páginas")
    for task_id, pages in sorted(counts.items()):
        print(f"  {task_id}: {pages}")
if not apply:
    print("\nSimulación: no se cambió nada. Repite con --apply para descartar.")
