# Microservicio de Detección de Páginas Duplicadas (`services/duplicate`)

Microservicio en **Python 3.12** que consume tareas desde RabbitMQ (`queue_dude`) y detecta páginas duplicadas dentro de documentos multipágina (`PDF`, `TIFF`/`Multi-TIFF`). Guarda los hallazgos en **PostgreSQL o SQL Server** y elimina las imágenes temporales de `/shared-data` al terminar.

---

## Algoritmo optimizado en 2 fases

1. **Filtrado rápido por hash perceptual (pHash en paralelo):**
   - Calcula el `pHash` (`32×32`) de todas las páginas del documento concurrentemente con `ThreadPoolExecutor`.
   - Solo los pares `(i, j)` con distancia de Hamming `<= 5` pasan a la fase de verificación estructural, evitando comparaciones innecesarias `O(N²)`.
2. **Verificación estructural SSIM con caché en memoria y escalado `512px`:**
   - Carga en escala de grises **una sola vez** las páginas candidatas, redimensionadas a un lado máximo de `DUPLICATE_SSIM_MAX_DIM` (`512px`, `cv2.INTER_AREA`).
   - Evalúa `structural_similarity (SSIM)` en paralelo y registra los pares con similitud `> 0.95` en una sola transacción.

---

## Persistencia de resultados

Cada hallazgo o mensaje de archivo se guarda en `result_item.data`. El trigger sincroniza su detalle en `result_duplicate` en la misma transacción.

### Formato JSON de escritura

- **Cuando se encuentran duplicados:**
```json
{
  "task_id": "lote_dup_01",
  "filename": "contrato.pdf",
  "pagina1": 1,
  "pagina2": 4,
  "similitud": 0.9942
}
```
- **Cuando un documento no tiene páginas duplicadas:**
```json
{
  "task_id": "lote_dup_01",
  "filename": "anexo.pdf",
  "message": "No se encontraron duplicados."
}
```

---

## Variables de entorno

| Variable | Valor por defecto | Descripción |
|---|---|---|
| `RABBITMQ_HOST` | `rabbitmq` | Host de RabbitMQ |
| `RABBITMQ_USER` / `RABBITMQ_PASS` | `user` / `password` | Credenciales AMQP |
| `RABBITMQ_DLX` | `desd.dlx` | Exchange Dead-Letter (`queue_dude_dlq`) |
| `QUEUE_NAME` | `queue_dude` | Cola de consumo |
| `DB_ENGINE` | `postgres` | Motor de base de datos. Valores admitidos `postgres` y `sqlserver` |
| `POSTGRES_URI` | — | URI de la instancia PostgreSQL externa |
| `SQLSERVER_ODBC_URI` | — | URI SQLAlchemy `mssql+pyodbc` para SQL Server |
| `DUPLICATE_SSIM_MAX_DIM` | `512` | Lado máximo en píxeles antes de calcular SSIM (`0` desactiva el escalado) |

Para SQL Server, usa la misma base de la API y la [configuración de conexión del worker](../worker/README.md). La imagen incluye Microsoft ODBC Driver 18.

---

## Manejo de errores y DLQ

Ante un fallo durante el procesamiento de un lote, el servicio intenta registrar `result_status.status = 'FAILED'` y envía `basic_nack(requeue=False)` para enrutar el mensaje a `queue_dude_dlq`.
