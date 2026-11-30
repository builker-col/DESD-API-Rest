# Microservicio API, Conversor y Hot-Folder (`services/api`)

Binario estático compilado en **Go 1.25** (`CGO_ENABLED=0`) que concentra en un solo servicio ligero (~13 MiB de RAM en operación):

1. **API REST v1** (`net/http` + JWT HS256 + RBAC `admin`/`encargado`/`user` + `bcrypt` + caché CIDR de `allowed_ips`).
2. **Motor de conversión ultrarrápido** (`pdfimages -j`, `mutool draw` paralelo por bloques a `960px`, `libvips` SIMD para Multi-TIFF e imágenes grandes).
3. **Ingesta en streaming** hacia `/shared-data` (`tmpfs`), registro de metadatos de archivo en `result_file` y publicación a RabbitMQ (`queue_worker` / `queue_dude` con DLQ).
4. **Exportación CSV en streaming** desde PostgreSQL o SQL Server y **reporte Excel (`.xlsx`)** con `excelize/v2` (detalle de archivos procesados + resumen por usuario).
5. **Hot-Folder Watcher integrado** (opcional vía `HOTFOLDER_ENABLED=true`).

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
    ├── converter/           # pdfimages -j, mutool paralelo, pdftoppm fallback, libvips
    ├── ingest/              # Pool de goroutines para PDF, TIFF, JPG/PNG y ZIP en streaming
    ├── export/              # Streaming CSV (normal y no_tecnico) a HTTP o archivo atómico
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
| `SHARED_DATA_DIR` | `/shared-data` | Volumen compartido (`tmpfs`) |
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

Para ejecutar la prueba de persistencia, define `DESD_TEST_SQLSERVER_URI` con la URI de una base dedicada a pruebas y ejecuta `go test -v ./internal/db` desde `services/api`.

## Healthcheck integrado

El binario incluye modo healthcheck sin depender de `curl`:
```bash
/usr/local/bin/desd-api -healthcheck
```
Consulta `GET http://127.0.0.1:5000/health` y retorna código `0` si el motor seleccionado y RabbitMQ están sanos o `1` en caso contrario. La respuesta incluye la clave `postgres` o `sqlserver` según `DB_ENGINE`.

---

## Referencia de endpoints

Consulta la documentación completa de endpoints, payloads y ejemplos `curl` en [docs/api/README.md](../../docs/api/README.md).
