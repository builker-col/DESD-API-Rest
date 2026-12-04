# Arquitectura del Sistema — DESD-API-Rest

Este documento detalla el diseño técnico, el flujo de datos, el modelo de persistencia y las decisiones de arquitectura que permiten procesar documentos a alta velocidad con baja huella de recursos.

---

## 1. Visión general de componentes

Docker Compose coordina **cuatro contenedores de aplicación y mensajería**. Los tres servicios de aplicación usan una misma base de datos.

| Servicio | Tecnología | Rol | Estado / Escalado |
|---|---|---|---|
| `api` | **Go 1.25** (`net/http`, `pgx/v5`, `go-mssqldb`, `amqp091-go`, `excelize/v2`) | API REST v1, Auth JWT + RBAC (`admin`, `encargado`, `user`), CIDR allowlist, Hot-Folder local, conversión de documentos, extracción de metadatos de archivo (`ExifTool`, Poppler, MuPDF), exportación CSV de resultados y metadatos, reporte Excel (`.xlsx`), estadísticas y bitácora | Stateless HTTP + watcher singleton (`HOTFOLDER_ENABLED`) |
| `worker` | **Python 3.12** (`onnxruntime`, `openvino`, `xgboost`, `opencv`, `SQLAlchemy`) | Inferencia paralela de los 5 modelos (`cude`, `rode`, `legibility`, `tilde`, `blanco`) con prefetch de 3 etapas | Escalable horizontalmente (`--scale worker=N`) |
| `duplicate` | **Python 3.12** (`imagehash`, `scikit-image`, `opencv`, `SQLAlchemy`) | Detección de páginas duplicadas (pHash paralelo + SSIM `512px`) | Escalable horizontalmente (`--scale duplicate=N`) |
| Base de datos | **PostgreSQL 16 o SQL Server 2022** | Persiste usuarios, IPs, tareas, estados, resultados y eventos de actividad | PostgreSQL externo mediante `POSTGRES_URI`. SQL Server externo mediante `SQLSERVER_URI` y `SQLSERVER_ODBC_URI`, con variante local de desarrollo |
| `rabbitmq` | **RabbitMQ 3 Management** | Bus de mensajería duradero con Dead-Letter Exchange (`desd.dlx`) | Colas `queue_worker`, `queue_dude` + `*_dlq` |

La API aplica las migraciones al iniciar. Compose espera a que la API pase su chequeo de salud antes de iniciar los workers. [Configuración de las bases de datos](../README.md#inicio-rápido-quick-start)

Almacenamiento transitorio:
- **`/shared-data` (`tmpfs` 2 GB en RAM).** Volumen compartido entre `api`, `worker` y `duplicate` para las imágenes intermedias. Los workers eliminan los archivos temporales al terminar de procesarlos.

---

## 2. Flujo de procesamiento en streaming

```mermaid
sequenceDiagram
    autonumber
    participant Client as Cliente / Hot-Folder
    participant API as services/api (Go)
    participant TMP as /shared-data (tmpfs)
    participant RMQ as RabbitMQ (queue_worker)
    participant W as services/worker (3 etapas)
    participant DB as PostgreSQL o SQL Server

    Client->>API: Subida multipart streaming / trigger.txt
    API->>DB: INSERT result + result_status (UPLOADING, expected=NULL)
    par Conversión paralela por archivo / bloque
        API->>TMP: pdfimages -j / mutool 960px / vips thumbnail
        API->>RMQ: PublishJSON por página (streaming)
    end
    Note over API,W: El worker infiere páginas iniciales mientras continúan convirtiéndose más páginas
    RMQ->>W: Entrega mensaje (prefetch=8)
    W->>TMP: Etapa 1 (Prefetch): cv2.imread + blobFromImage (960/640)
    W->>W: Etapa 2 (Inferencia): 5 modelos en paralelo (YOLO + cascada blanco)
    W->>DB: Inserta en result_item y actualiza el progreso en una transacción
    Note right of DB: El trigger resume cada página en result_prediction
    W->>TMP: Elimina JPEG y directorio vacío (os.rmdir)
    W->>RMQ: basic_ack (thread-safe)
    API->>DB: FinalizeIngestion (UPDATE atómico expected = total, status = COMPLETED si ya terminó)
    API-->>Client: 202 { task_id } (o CSV automático en hotfolder/results/)
```

---

## 3. Optimizaciones clave del pipeline

### 3.1 Motor de conversión inteligente (`services/api/internal/converter`)
La conversión elige automáticamente el camino más rápido por tipo de documento sin perder exactitud visual:
1. **PDF escaneado con JPEGs embebidos (sin rotación):** detectado mediante `pdfinfo` + `pdfimages -list`. Usa `pdfimages -j` para extraer los JPEGs crudos sin rasterizar (**0 decodificación/recodificación**).
2. **PDF vectorial, texto o mixto:** divide las páginas en bloques (`CONVERTER_PDF_CHUNK_SIZE=8`) y ejecuta `mutool draw -q -w 960 -h 960` en goroutines paralelas (con fallback automático a `pdftoppm -scale-to 960`). Cada bloque publica inmediatamente sus páginas en RabbitMQ.
3. **TIFF y Multi-TIFF:** lee el conteo con `vipsheader -f n-pages` y convierte cada página en paralelo con `vips thumbnail "archivo.tif[page=N]" ... 960` usando `libjpeg-turbo` SIMD (**sin `tiffsplit` ni archivos temporales**).
4. **Imágenes JPG/PNG grandes (>300 KB o PNG):** `vips thumbnail` con shrink-on-load DCT directo a `960px`; JPEGs pequeños se copian directo a `tmpfs`.
5. **Inspección de metadatos originales (`metadata.go`, `pdf_metadata.go`):** durante la ingesta (API y Hot-Folder, incluyendo archivos internos de ZIP), la API inspecciona formato, resolución (`dpi_x`, `dpi_y`), presencia de capa OCR invisible en PDF (`has_ocr`) y códec de compresión (`compression`) mediante `exiftool` (JPG/PNG/TIFF) y `pdfimages`/`mutool` (PDF), y persiste los valores en `result_file`.

### 3.2 Worker multi-modelo con pipeline solapado de 3 etapas (`services/worker`)
- **Decodificación y tensores compartidos:** una página se lee y decodifica del `tmpfs` **una sola vez**. Los modelos `cude`, `rode` y `legibility` comparten exactamente el mismo tensor `1×3×960×960` generado con `cv2.dnn.blobFromImage` (C++/SIMD, sin copias `float64`), `tilde` recibe `1×3×640×640` y `blanco` recibe la página en escala de grises (`lado mayor 1400 px`) para su cascada **XGBoost (38 características) → MobileNetV3-Large ONNX (`512×512`)**.
- **Etapa 1 (Prefetch threads):** decodifica y preprocesa la página `N+1` mientras la etapa 2 infiere la página `N`.
- **Etapa 2 (Inferencia paralela):** ejecuta todos los modelos solicitados en paralelo (ONNX Runtime / OpenVINO liberan el GIL). En CPUs Intel usa OpenVINO IR; en ARM64/otros usa ONNX Runtime (`ORT_ENABLE_ALL`, soporte opset 22).
- **Etapa 3 (Escritura en microlotes).** Agrupa hasta `WORKER_DB_BATCH_SIZE` páginas en una transacción con una inserción por lote y una actualización atómica por tarea. Elimina las imágenes de `tmpfs` y confirma los mensajes a RabbitMQ después de persistir los resultados.

### 3.3 Sincronización atómica sin condiciones de carrera
Para soportar streaming real (el worker puede terminar antes o después de que la API acabe de convertir el último PDF) sin `SELECT COUNT(*)`:
- Mientras se ingieren archivos, `result_status.total_items_expected` permanece `NULL`.
- Cada commit del worker incrementa atómicamente `total_items_processed = total_items_processed + :added` y pasa a `COMPLETED` solo si `total_items_expected IS NOT NULL AND total_items_processed >= total_items_expected`.
- Al terminar la ingesta, `api` fija `total_items_expected = :expected` y actualiza el estado en la misma sentencia según el número de resultados procesados. PostgreSQL devuelve el estado con `RETURNING` y SQL Server con `OUTPUT INSERTED.status`.

### 3.4 Tolerancia a fallos con Dead-Letter Queues (DLQ)
- Exchange `desd.dlx` (`direct`, durable) enlazado a `queue_worker_dlq` y `queue_dude_dlq`.
- Si una página llega corrupta o falta un archivo, el worker hace `basic_nack(requeue=False)`, enrutando el mensaje a la DLQ para auditoría/reintento sin detener el procesamiento del resto de la cola.

---

## 4. Modelo de datos

Ambos motores usan las mismas entidades. `result` representa el lote, `result_status` guarda progreso, `result_file` registra cada archivo antes de publicar sus páginas y `result_item` guarda cada resultado en `data`, enlazado a su archivo. Un trigger sobre `result_item` mantiene `result_prediction` (una fila por lote, archivo y página; cada bit indica si se usó el modelo) y `result_duplicate`. Las clases detectadas se consultan en `result_item.data`, de donde salen las exportaciones. Eliminar un lote marca `result.deleted_at`: deja de listarse y de contar en reportes, conserva su traza y mantiene reservado el `task_id`.

PostgreSQL almacena el JSON en `JSONB` y el estado en un enum. SQL Server usa `nvarchar(max)` con validación `ISJSON` y `varchar` con una restricción `CHECK` para los estados. [Modelo de datos](api/er-model.mmd) · [Migraciones PostgreSQL](../services/api/internal/db/migrations/postgres) · [Migraciones SQL Server](../services/api/internal/db/migrations/sqlserver)

```mermaid
erDiagram
    USER ||--o{ RESULT : owns
    USER ||--o{ ENCARGADO_USERS : supervises
    USER ||--o{ ENCARGADO_USERS : assigned_to
    RESULT ||--|| RESULT_STATUS : tracks
    RESULT ||--o{ RESULT_FILE : registers
    RESULT o|--o{ RESULT_ITEM : contains
    RESULT ||--o{ RESULT_PREDICTION : summarizes
    RESULT_FILE ||--o{ RESULT_PREDICTION : pages
    RESULT_FILE o|--o{ RESULT_ITEM : produces
    RESULT o|--o{ ACTIVITY_EVENT : traces
    RESULT_FILE o|--o{ ACTIVITY_EVENT : traces
    RESULT_ITEM ||--o| RESULT_DUPLICATE : details

    USER {
      int id PK
      varchar username UK
      varchar password "bcrypt hash"
      varchar role "admin|encargado|user"
      boolean is_admin
      boolean is_active
      timestamp created_at
      timestamp updated_at
    }

    ENCARGADO_USERS {
      int encargado_id PK,FK "ON DELETE CASCADE"
      int user_id PK,FK "ON DELETE CASCADE"
      timestamp created_at
    }

    ALLOWED_IPS {
      int id PK
      varchar ip UK "IP exacta o CIDR"
      boolean is_active
      timestamp created_at
      timestamp updated_at
    }

    RESULT {
      int id PK
      varchar collection_id UK "task_id público"
      int user_id FK
      timestamp created_at
      timestamp updated_at
      timestamp deleted_at "borrado lógico"
    }

    RESULT_STATUS {
      int id PK
      int result_id FK
      resultstatusenum status "UPLOADING|PENDING|RUNNING|COMPLETED|FAILED"
      int total_files
      int total_files_processed
      int total_items_expected "NULL durante streaming"
      int total_items_processed "contador atómico"
      varchar models
      varchar current_file
      timestamp last_updated
    }

    RESULT_FILE {
      int id PK
      int result_id FK "ON DELETE CASCADE"
      varchar task_id "indexado"
      varchar filename
      text file_path "ruta origen o destino"
      varchar source "api|hotfolder"
      int pages
      bigint size_bytes
      varchar file_format "pdf|tiff|jpeg|png"
      float dpi_x "resolución horizontal"
      float dpi_y "resolución vertical"
      boolean has_ocr "texto invisible en PDF"
      varchar compression "jpeg|deflate|lzw|mixed|..."
      timestamp created_at
    }

    RESULT_ITEM {
      int id PK
      int result_id FK "ON DELETE CASCADE"
      int result_file_id FK "junto con result_id"
      varchar task_id "indexado"
      json data "JSON de compatibilidad"
      timestamp created_at
    }

    RESULT_PREDICTION {
      bigint id PK
      int result_id FK
      int result_file_id FK "junto con result_id"
      int pagina "única por lote y archivo"
      bit rotacion "1 si se usó el modelo"
      numeric rotacion_confianza_pct
      bit inclinacion
      numeric inclinacion_confianza_pct
      bit corte
      numeric corte_confianza_pct
      bit legibilidad
      numeric legibilidad_confianza_pct
      bit blanco
      numeric blanco_confianza_pct
      numeric tiempo_inferencia "total por página"
    }

    RESULT_DUPLICATE {
      bigint id PK
      int result_item_id FK,UK
      text filename
      int pagina1
      int pagina2
      numeric similitud
      text message
    }

    ACTIVITY_EVENT {
      bigint id PK
      timestamp occurred_at
      int actor_id "referencia histórica"
      varchar actor_name
      varchar action
      varchar target_id
      smallint http_status "NULL en PROCESSING"
      varchar event_source "HTTP|PROCESSING"
      int result_id FK
      int result_file_id FK "junto con result_id"
      int page_number
      varchar model_name
      varchar processing_stage
      int attempt_number
      varchar message_id
      varchar error_code
    }
```

### Bitácora y estadísticas

La API registra en `activity_event` los inicios de sesión exitosos y las solicitudes seleccionadas que llegan a su controlador, junto con su estado HTTP. El ID y nombre del autor se guardan como los tenía al realizar la acción. La bitácora comienza con la versión `003` en PostgreSQL y la `004` en SQL Server. Los errores de escritura se registran en el log de la API. Los workers añaden eventos `PROCESSING` cuando falla una página o un lote de duplicados, con archivo, página, modelo, etapa, intento y código de error.

Las estadísticas agrupan `result`, `result_status` y `result_file` por fecha de creación del lote y usuario. Para tareas históricas sin archivos registrados consultan `result_item` y deduplican predicciones de una misma página. La migración crea los índices de `result` por fecha y por usuario más fecha. [Contrato HTTP](api/README.md#estadísticas-y-bitácora)

### Metadatos de archivos

Las columnas `file_format`, `dpi_x`, `dpi_y`, `has_ocr` y `compression` en `result_file` se incorporan con la migración `004` en PostgreSQL y `005` en SQL Server, conservando el historial en `NULL`. La API expone su descarga por lote en `GET /api/v1/export/{task_id}/metadata` y registra el evento `metadata_csv_requested` en `activity_event`. [CSV de metadatos](api/README.md#csv-de-metadatos-por-lote) · [Detalle de extracción](../services/api/README.md#metadatos-de-archivos)

---

## 5. Registro de decisiones de arquitectura (ADR)

| Decisión | Alternativa descartada | Justificación |
|---|---|---|
| **Una base relacional por despliegue** | MongoDB + PostgreSQL | PostgreSQL o SQL Server concentran resultados y estados en una misma base y permiten actualizarlos en una transacción. |
| **API + Hot-Folder + Conversor en Go** | Flask + microservicio gRPC aparte | Reduce RAM de ~115 MiB a ~13 MiB, elimina serialización de megabytes por gRPC y habilita streaming real en subidas y exportaciones CSV. |
| **Worker único multi-modelo en Python** | 4 contenedores `worker_*` separados | Elimina 75% de lecturas/decodificaciones JPEG repetidas, comparte tensores `960×960`, permite limpieza atómica de temporales y escala con `--scale worker=N`. |
| **`/shared-data` en `tmpfs` (single-host)** | MinIO / S3 local | Latencia de memoria (~0.05 ms vs 5–25 ms HTTP+disco por página) y 0 RAM fija extra. Si en el futuro se migra a Kubernetes multi-nodo, puede sustituirse por un adaptador S3/MinIO. |
| **SSIM escalado a `512px` en `duplicate`** | SSIM a resolución completa | Acelera detección de duplicados ~18× preservando la similitud estructural del documento. |
