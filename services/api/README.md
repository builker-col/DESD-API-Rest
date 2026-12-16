# Microservicio API, Conversor y Hot-Folder (`services/api`)

Binario estático compilado en **Go 1.25** (`CGO_ENABLED=0`) que concentra en un solo servicio ligero (~13 MiB de RAM en operación):

1. **API REST v1** (`net/http` + JWT HS256 + RBAC `admin`/`encargado`/`user` + `bcrypt` + caché CIDR de `allowed_ips`).
2. **Motor de conversión ultrarrápido** (`pdfimages -j`, `mutool draw` paralelo por bloques a `960px`, `libvips` SIMD para Multi-TIFF e imágenes grandes).
3. **Ingesta en streaming** hacia `/shared-data` (volumen en disco), registro de metadatos de archivo en `result_file` y publicación a RabbitMQ (`queue_worker` / `queue_dude` con DLQ).
4. **Exportación CSV en streaming** desde PostgreSQL o SQL Server y **reporte Excel (`.xlsx`)** con `excelize/v2` (detalle de archivos procesados + resumen por usuario).
5. **Estadísticas diarias** por usuario y **bitácora administrativa** con filtros de fecha, autor y paginación.
6. **Hot-Folder Watcher integrado** (opcional vía `HOTFOLDER_ENABLED=true`).

---

## Estructura de paquetes

```text
services/api/
├── Dockerfile               # Build multi-stage (golang:1.25 -> debian:bookworm-slim)
├── go.mod
├── cmd/
│   └── api/
│       └── main.go          # Arranque HTTP, señalización, hot-folder y flag -healthcheck
└── internal/
    ├── config/              # Carga y validación de variables de entorno
    ├── db/                  # Adaptadores pgx/v5 y go-mssqldb, migraciones y caché CIDR
    ├── queue/               # Publicador AMQP persistente + declaración DLX/DLQ
    ├── converter/           # pdfimages -j, mutool paralelo, pdftoppm fallback, libvips y metadatos (ExifTool/Poppler/MuPDF)
    ├── ingest/              # Pool de goroutines para PDF, TIFF, JPG/PNG y ZIP en streaming
    ├── export/              # Streaming CSV (normal y no_tecnico) y CSV de metadatos de archivo
    ├── hotfolder/           # Watcher de trigger.txt / trigger.json y gestión de lotes
    └── httpapi/             # Handlers REST v1, middleware CORS/IP/JWT y GET /health
```

---

## Variables de entorno

| Variable | Valor por defecto | Descripción |
|---|---|---|
| `API_LISTEN_ADDR` | `:5000` | Dirección y puerto HTTP |
| `DB_ENGINE` | `postgres` | Motor de la API Go. Valores admitidos `postgres` y `sqlserver` |
| `POSTGRES_URI` | — | URI de la instancia PostgreSQL externa |
| `SQLSERVER_URI` | — | URI de SQL Server con el parámetro `database` |
| `RABBITMQ_HOST` | `rabbitmq` | Host de RabbitMQ |
| `RABBITMQ_USER` / `RABBITMQ_PASS` | `user` / `password` | Credenciales AMQP |
| `RABBITMQ_DLX` | `desd.dlx` | Exchange Dead-Letter |
| `JWT_SECRET_KEY` | `jwt_secret_key` | Clave de firma JWT HS256 (**cambiar en producción**) |
| `CONVERTER_MAX_DIM` | `960` | Lado máximo en píxeles para `mutool`, `pdftoppm` y `libvips` |
| `CONVERTER_DPI` | `150` | DPI de respaldo cuando `CONVERTER_MAX_DIM=0` |
| `CONVERTER_JPEG_QUALITY` | `85` | Calidad JPEG de salida |
| `CONVERTER_FAST_PDFIMAGES` | `1` | Activa extracción sin rasterizado para PDFs escaneados JPEG |
| `CONVERTER_PDF_CHUNK_SIZE` | `8` | Páginas por bloque paralelo en `mutool` |
| `INGEST_CONCURRENCY` | `4` | Goroutines simultáneas de conversión por lote |
| `SHARED_DATA_DIR` | `/shared-data` | Volumen compartido en disco |
| `HOTFOLDER_ENABLED` | `true` | Habilita el watcher local dentro del mismo proceso |
| `HOTFOLDER_ROOT` | `/hotfolder` | Carpeta raíz del hot-folder |
| `HOTFOLDER_POLL_INTERVAL` | `0.5` | Intervalo de sondeo en segundos |
| `HOTFOLDER_DEFAULT_USER` | `admin` | Usuario propietario por defecto para lotes del hot-folder |

---

## Persistencia en SQL Server

Para arrancar la API en este modo, crea primero una base de datos de aplicación con nivel de compatibilidad 130 o superior. El usuario de conexión debe poder aplicar las migraciones en el esquema `dbo` y leer y escribir en las tablas. En cada arranque la API aplica las versiones pendientes y las registra en `dbo.desd_schema_migrations`.

```bash
export DB_ENGINE=sqlserver
export SQLSERVER_URI='sqlserver://usuario:contraseña@sqlserver:1433?database=desd&encrypt=true'
go run ./cmd/api
```

Para procesar documentos en SQL Server, configura también `DB_ENGINE=sqlserver` en [worker](../worker/README.md) y [duplicate](../duplicate/README.md). Ambos servicios usan `SQLSERVER_ODBC_URI` para conectarse a la misma base que la API.

Para Docker Compose, consulta la [configuración de SQL Server externo](../../README.md#sql-server-externo) y el [diagnóstico de errores de URI y TLS](../../README.md#diagnóstico-del-arranque-con-sql-server).

## Migración de actividad

La API aplica `003_activity.sql` en PostgreSQL y `004_activity.sql` en SQL Server durante el arranque. Se crea `activity_event` con un índice por actor e ID, y se agregan índices de fecha y usuario sobre `result` para las estadísticas. La versión aplicada queda en `desd_schema_migrations` del esquema correspondiente. Los eventos se registran desde el arranque de esta versión. Las estadísticas usan los lotes existentes.

## Migración del modelo de datos

`005_data_model.sql` en PostgreSQL y `006_data_model.sql` en SQL Server añaden el borrado lógico de lotes, el enlace de resultados con su archivo, las predicciones por página y los eventos de procesamiento. `006_blank_prediction.sql` (PostgreSQL) y `007_blank_prediction.sql` (SQL Server) agregan el modelo de páginas en blanco a las predicciones. Requiere actualizar a la vez la API y los dos workers. [Orden de actualización](../../README.md#sql-server-externo)

## Metadatos de archivos

La API registra los metadatos de los originales en `result_file` para cargas por API y Hot-Folder. En un ZIP se registra cada archivo aceptado. La imagen Docker incluye ExifTool para JPG, PNG y TIFF, y usa Poppler y MuPDF para PDF.

| Columna | Valor |
|---|---|
| `file_format` | Formato detectado en el contenido. Valores `pdf`, `tiff`, `jpeg` y `png`. |
| `dpi_x` y `dpi_y` | Resolución horizontal y vertical original. En PDF se toma de las imágenes incrustadas. Si las resoluciones difieren dentro de un mismo archivo, ambos valores quedan en `NULL`. |
| `has_ocr` | Indica si se detectó texto invisible en una página PDF con imágenes. El texto nativo de un PDF digital queda fuera de este criterio. |
| `compression` | Códec de imagen, por ejemplo `jpeg`, `deflate`, `lzw` o `ccitt-g4`. En un PDF corresponde a las imágenes incrustadas. Si se detecta más de un códec, se guarda `mixed`. |

Los valores que no se pueden determinar quedan en `NULL`. La migración conserva el historial y deja en `NULL` sus metadatos. Versiones `004` en PostgreSQL y `005` en SQL Server. [Descarga CSV de metadatos](../../docs/api/README.md#csv-de-metadatos-por-lote)

## Pruebas de integración

Usa bases desechables de PostgreSQL y SQL Server. Las pruebas aplican migraciones y crean y eliminan sus propios datos. Desde `services/api`, configura ambas URI de prueba y ejecuta:

```bash
export DESD_TEST_POSTGRES_URI='postgresql://usuario:contraseña@localhost:5432/desd_test?sslmode=disable'
export DESD_TEST_SQLSERVER_URI='sqlserver://usuario:contraseña@localhost:1433?database=desd_test&encrypt=true&TrustServerCertificate=true'
go test -count=1 -v ./...
```

Para ejecutar la suite dentro de Docker, usa una red compartida con ambas bases y pon los nombres de sus contenedores en las URI:

```bash
docker run --rm --network desd-test -v "$PWD:/src:ro" -w /src \
  -e DESD_TEST_POSTGRES_URI -e DESD_TEST_SQLSERVER_URI \
  golang:1.25-bookworm go test -count=1 -v ./...
```

`TestActivityPersistence` cubre la persistencia de eventos, el cursor, los totales diarios y el recuento histórico de páginas. Si falta la URI de un motor, sus pruebas de integración se omiten.

## Healthcheck integrado

El binario incluye modo healthcheck sin depender de `curl`:
```bash
/usr/local/bin/desd-api -healthcheck
```
Consulta `GET http://127.0.0.1:5000/health` y retorna código `0` si el motor seleccionado y RabbitMQ están sanos o `1` en caso contrario. La respuesta incluye la clave `postgres` o `sqlserver` según `DB_ENGINE`.

---

## Modelos por proyecto

Cada proyecto solo puede usar los modelos que un administrador le asigne (`cude`, `rode`, `legibility`, `tilde`, `blanco` y `dude` para duplicados). El límite es del proyecto, así que aplica también a los administradores.

| Método y ruta | Quién | Uso |
|---|---|---|
| `GET /api/v1/admin/empresas/{empresa_id}/modelos` | admin | Modelos asignados |
| `PUT /api/v1/admin/empresas/{empresa_id}/modelos` | admin | Reemplaza la lista: `{"modelos": ["cude", "rode"]}` |
| `GET /api/v1/empresas` | usuario | Sus proyectos, cada uno con `modelos` |

- Un proyecto nuevo no tiene modelos. La migración dio todos a los que ya existían.
- Pedir un modelo no asignado responde `403` con la lista en `models`.
- En el hot-folder, sin `models` en el `trigger.txt` se usan los del proyecto; un lote no permitido pasa a `failed/`.

## Versión de la API

Cada archivo guarda en `result_file.api_version` el commit de Git con el que se compiló la API, y el CSV de metadatos lo muestra en `version_api`. Se toma solo al construir con Docker Compose; fuera de Docker queda `dev`. Los cambios sin commit no se reflejan: la imagen registra el último commit. Los archivos anteriores quedan en `NULL`.

Para construir sin Compose: `docker build --build-context gitdir=.git services/api`.

## Referencia de endpoints

Consulta la documentación completa de endpoints, payloads y ejemplos `curl` en [docs/api/README.md](../../docs/api/README.md).
