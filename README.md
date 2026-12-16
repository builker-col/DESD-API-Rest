# DESD-API-Rest

Plataforma de microservicios de alto rendimiento para **control de calidad documental mediante visión por computador** y **detección de páginas duplicadas** sobre documentos escaneados (`PDF`, `TIFF`/`Multi-TIFF`, `JPG`, `PNG`, `ZIP`).

Diseñada con una arquitectura políglota orientada a eventos (**Go 1.25 + Python 3.12 + PostgreSQL o SQL Server + RabbitMQ 3**), capaz de procesar **>20 páginas por segundo a través de los 4 modelos simultáneamente** tanto por **API REST** como por **Hot-Folder local** sin latencia de red.

---

## Capacidades principales

| Módulo / Modelo | Función | Resolución | Clases de salida (español) |
|---|---|---|---|
| **`cude`** (`cude_v4`) | Detección de corte de información | `960×960` | `con corte de informacion` / `sin corte de informacion` |
| **`rode`** (`rode_v3`) | Detección de páginas rotadas | `960×960` | `rotado` / `no rotado` |
| **`legibility`** (`legibility_v2`) | Evaluación de legibilidad | `960×960` | `legible` / `no legible` |
| **`tilde`** (`tilde_v2`) | Detección de inclinación | `640×640` | `inclinado` / `no inclinado` |
| **`blanco`** (`v2` cascada) | Detección de páginas en blanco / sin contenido | `1400 px` (XGBoost) + `512×512` (MobileNetV3) | `con contenido` / `dudosa` / `en blanco` |
| **`dude`** (`duplicate`) | Detección de páginas duplicadas | pHash + SSIM (`512px`) | Pares `(pagina1, pagina2, similitud)` |

### Modos de ingesta y control de acceso
- **API REST v1 (Go):** subidas `multipart/form-data` en streaming, autenticación JWT (HS256) con **control de acceso basado en roles (`admin`, `encargado`, `user`)**, control de acceso por IP/CIDR cacheado en memoria, seguimiento de estado en tiempo real, extracción y descarga CSV de **metadatos de archivo** (`formato`, `dpi_x`, `dpi_y`, `tiene_ocr`, `compresion`), exportación CSV en streaming (`O(1)` en RAM) y **reporte Excel (`.xlsx`)** de archivos procesados y resumen por usuario.
- **Hot-Folder local integrado:** carpeta vigilada (`hotfolder/inbox/`) activada por archivo trigger (`trigger.txt` o `trigger.json`), con auto-exportación atómica de CSV en `hotfolder/results/` y gestión automática de originales (`move`, `delete`, `keep`).

### Estadísticas y bitácora

- `GET /api/v1/report/statistics` muestra lotes, archivos y páginas por día y usuario. Los encargados consultan sus propios procesamientos y los de sus usuarios asignados.
- `GET /api/v1/admin/activity` permite a los administradores consultar acciones registradas, filtrarlas por autor y fecha, y avanzar por páginas. [Referencia de estadísticas y bitácora](docs/api/README.md#estadísticas-y-bitácora)

### Roles y visibilidad
- **`user`:** solo puede ver, consultar y exportar sus propios procesamientos.
- **`encargado`:** puede ver, exportar y generar reportes Excel de sus propios procesamientos y los de los usuarios asignados a su cargo (`encargado_users`).
- **`admin`:** acceso global a todos los archivos/procesamientos, gestión de usuarios/roles, asignación de usuarios a encargados, IPs permitidas y reporte Excel global o por usuarios seleccionados.

---

## Arquitectura del sistema

```mermaid
flowchart LR
    subgraph Clientes
        C1["Cliente HTTP / Web"]
        C2["Carpeta local<br/>hotfolder/inbox"]
    end

    subgraph API["services/api (Go 1.25 · ~13 MB RAM)"]
        HTTP["REST API v1<br/>JWT · RBAC · CIDR Cache · /health"]
        HF["Hot-Folder Watcher"]
        CONV["Conversor y metadatos<br/>pdfimages · mutool · libvips · exiftool"]
        EXP["Exportador CSV (Resultados/Metadatos)<br/>& Reporte Excel (.xlsx)"]
    end

    TMP[("/shared-data<br/>volumen en disco")]
    RMQ[("RabbitMQ 3<br/>queue_worker · queue_dude<br/>+ DLX/DLQ")]
    DB[("PostgreSQL o SQL Server<br/>user · encargado_users<br/>result · result_file · result_item<br/>result_prediction · result_duplicate · activity_event")]

    subgraph Workers["Microservicios de Procesamiento (Python 3.12)"]
        W["services/worker<br/>5 modelos unificados<br/>Prefetch · ONNX / OpenVINO / XGBoost"]
        D["services/duplicate<br/>pHash paralelo · SSIM 512px"]
    end

    C1 -->|"HTTP multipart"| HTTP
    C2 -->|"trigger.txt / .json"| HF
    HTTP --> CONV
    HF --> CONV
    CONV -->|"JPEG ≤960px"| TMP
    CONV -->|"Streaming AMQP"| RMQ
    HTTP <--> DB
    HF <--> DB
    EXP <-->|"Lectura en streaming"| DB
    RMQ --> W
    RMQ --> D
    TMP -->|"Lectura + auto-limpieza"| W
    TMP -->|"Lectura + auto-limpieza"| D
    W -->|"Bulk INSERT + UPDATE atómico"| DB
    D -->|"Bulk INSERT + UPDATE"| DB
```

---

## Estructura del repositorio

```text
DESD-API-Rest/
├── docker-compose.yml              # Orquestación con healthchecks, volúmenes y restart policies
├── docker-compose.sqlserver.yml    # Variante para conectar con SQL Server
├── docker-compose.sqlserver.local.yml # Instancia SQL Server de desarrollo
├── .env.example                    # Plantilla de variables de entorno
├── services/
│   ├── api/                        # Microservicio API REST + Hot-Folder + Conversor (Go 1.25)
│   │   ├── Dockerfile
│   │   ├── go.mod
│   │   ├── cmd/api/main.go
│   │   └── internal/               # config, db, queue, converter, ingest, export, hotfolder, httpapi
│   ├── worker/                     # Microservicio unificado de inferencia IA (Python 3.12)
│   │   ├── Dockerfile
│   │   ├── worker.py
│   │   ├── services/               # inference_service, database_service, messaging_service (DLQ)
│   │   └── utils/                  # preprocess_image (cv2.dnn.blobFromImage)
│   └── duplicate/                  # Microservicio de detección de duplicados (Python 3.12)
│       ├── Dockerfile
│       ├── main.py
│       ├── services/               # search_service, database_service, messaging_service (DLQ)
│       └── utils/                  # images (pHash + SSIM 512px)
├── models/                         # Modelos ONNX y OpenVINO IR + metadata.yaml
├── hotfolder/                      # Carpetas operativas (inbox, processing, done, failed, results)
├── docs/                           # Arquitectura, referencia API y diagramas Mermaid
├── notebooks/                      # Exportación y experimentación de modelos
└── test/                           # Pruebas de integración
```

---

## Inicio rápido (Quick Start)

### Requisitos
- **Docker** 24+ y **Docker Compose** v2.24.4 o posterior para la variante SQL Server.

### 1. Configurar variables de entorno
```bash
cp .env.example .env
```

Crea la base de aplicación en tu instancia PostgreSQL externa y configura `POSTGRES_URI` en `.env`. La API, `worker` y `duplicate` comparten esta URI. El host debe ser accesible desde los contenedores y la cuenta debe tener permisos para aplicar las migraciones en el esquema de la aplicación.

```dotenv
POSTGRES_URI=postgresql://usuario:clave@servidor:5432/desd?sslmode=require
```

Usa el modo TLS indicado por tu servidor y codifica los caracteres reservados de la URI. Si vienes del Compose anterior con PostgreSQL interno, detén el stack con `docker compose down --remove-orphans` sin `-v` para conservar el volumen anterior. Restaura su respaldo en la instancia externa si quieres conservar el historial. [Formato de las URI de PostgreSQL](https://www.postgresql.org/docs/current/libpq-connect.html#LIBPQ-CONNSTRING-URIS)

> **Nota en macOS:** AirPlay Receiver ocupa el puerto `5000`; ajusta `API_PORT=5001` en `.env`. En Linux/Windows el puerto por defecto es `5000`.
> **Producción:** configura `JWT_SECRET_KEY` y `RABBITMQ_PASS` en `.env`.

### 2. Construir y levantar el stack con PostgreSQL
```bash
docker compose up -d --build --wait
```

Al iniciar por primera vez sobre una base vacía, `api` ejecuta automáticamente las migraciones y siembra:
- Usuario administrador inicial: `admin` / `admin`
- IPs permitidas locales: `127.0.0.1`, `::1`, `172.16.0.0/12`, `192.168.0.0/16`, `10.0.0.0/8`

### 3. Verificar salud de los servicios
```bash
docker compose ps
curl http://localhost:${API_PORT:-5000}/health
# {"postgres":true,"rabbitmq":true,"status":"ok"}
```

### 4. Primera prueba rápida (API REST)
```bash
# 1. Obtener token JWT
TOKEN=$(curl -s -X POST http://localhost:5000/api/v1/auth \
  -H "Content-Type: application/json" \
  -d '{"username":"admin","password":"admin"}' | jq -r '.access_token')

# 2. Enviar un PDF a los 5 modelos
curl -X POST http://localhost:5000/api/v1/worker \
  -H "Authorization: Bearer $TOKEN" \
  -F "models=cude,rode,legibility,tilde,blanco" \
  -F "task_id=prueba_01" \
  -F "files=@documento.pdf"

# 3. Consultar progreso
curl -H "Authorization: Bearer $TOKEN" http://localhost:5000/api/v1/task/prueba_01

# 4. Descargar CSV en streaming (normal o no_tecnico)
curl -H "Authorization: Bearer $TOKEN" \
  "http://localhost:5000/api/v1/export/prueba_01?formato=no_tecnico" -o resultado.csv

# 5. Descargar CSV de metadatos de los archivos del lote
curl -H "Authorization: Bearer $TOKEN" \
  "http://localhost:5000/api/v1/export/prueba_01/metadata" -o prueba_01_metadatos.csv

# 6. Descargar reporte Excel (.xlsx) de archivos procesados (admin o encargado)
curl -H "Authorization: Bearer $TOKEN" \
  "http://localhost:5000/api/v1/report/excel" -o reporte_archivos.xlsx
```

### 5. Pruebas automatizadas
```bash
API_BASE_URL=http://localhost:${API_PORT:-5000} python3 test/test_rbac.py
```

La API también incluye pruebas de persistencia para verificar la bitácora y las estadísticas en ambos motores. [Configurar las pruebas de integración](services/api/README.md#pruebas-de-integración)

### Carpetas locales para Docker Compose

Compose monta `./hotfolder` y `./models` por defecto. Si Docker Desktop no puede acceder a esas carpetas en un disco externo, cópialas a un directorio local accesible desde Docker y configura ambas rutas en `.env` antes de volver a levantar el stack.

```dotenv
DESD_HOTFOLDER_HOST_PATH=/Users/usuario/.local/share/desd-api-rest/hotfolder
DESD_MODELS_HOST_PATH=/Users/usuario/.local/share/desd-api-rest/models
```

Los nuevos lotes de Hot-Folder entran por `inbox` de la ruta configurada y los CSV se generan en su subcarpeta `results`. [Configuración de archivos compartidos de Docker Desktop](https://docs.docker.com/desktop/settings-and-maintenance/settings/#file-sharing)

### Usar SQL Server con Docker Compose

#### SQL Server externo

1. Crea la base de aplicación si aún no existe. En este ejemplo se llama `desd`. El nivel de compatibilidad de la base debe ser 130 o superior.

   ```sql
   CREATE DATABASE [desd];
   ```

2. Configura las dos URI en `.env`. La API en Go usa `SQLSERVER_URI` con `go-mssqldb`. Los servicios `worker` y `duplicate` usan `SQLSERVER_ODBC_URI` con SQLAlchemy y Microsoft ODBC Driver 18. Ambas URI deben apuntar a la misma base en un host accesible desde los contenedores.

   ```dotenv
   SQLSERVER_URI=sqlserver://usuario:clave@servidor:1433?database=desd&encrypt=true
   SQLSERVER_ODBC_URI=mssql+pyodbc://usuario:clave@servidor:1433/desd?driver=ODBC+Driver+18+for+SQL+Server&Encrypt=yes
   ```

   Si la contraseña contiene caracteres con significado en la URI, codifícalos en ambas cadenas. Por ejemplo, un `%` literal se representa como `%25`, y un `@` como `%40`. La contraseña almacenada en SQL Server sigue siendo la misma.

3. Levanta el stack. La cuenta de la API debe poder crear tablas, índices y funciones en `dbo` y leer y escribir en las tablas. Los workers arrancan cuando la API termina de aplicar las migraciones y pasa el chequeo de salud.

   ```bash
   docker compose -f docker-compose.yml -f docker-compose.sqlserver.yml up -d --build --wait
   curl -fsS http://localhost:${API_PORT:-5000}/health
   # {"rabbitmq":true,"sqlserver":true,"status":"ok"}
   ```

   Si `API_PORT` está definido solo en `.env`, usa ese valor en el comando `curl`.

La migración del modelo de datos (`006` en SQL Server, `005` en PostgreSQL) no es compatible con versiones anteriores de los servicios. En un despliegue existente, espera a que se vacíen las colas, haz una copia de seguridad, detén `api`, `worker` y `duplicate`, y arranca los tres con la versión nueva. La cuenta que aplica la migración necesita crear y eliminar tablas, vistas, funciones y triggers.

La migración enlaza el historial de `result_item` con `result_file` por nombre y reconstruye `result_prediction` y `result_duplicate` a partir de `result_item.data`.

La API aplica las migraciones pendientes en cada arranque. En una base vacía crea todas las tablas y registra cada versión. La bitácora se incorpora en la versión `004` de SQL Server y en la `003` de PostgreSQL; los metadatos de archivos en `result_file` se incorporan en la versión `005` de SQL Server y en la `004` de PostgreSQL. Para comprobar el registro, ejecuta esta consulta en la base de la aplicación:

```sql
SELECT version, applied_at
FROM dbo.desd_schema_migrations
ORDER BY version;
```

#### Diagnóstico del arranque con SQL Server

Si Compose indica que la API está `unhealthy` y los workers esperan, revisa el primer error de la API:

```bash
docker compose -f docker-compose.yml -f docker-compose.sqlserver.yml logs --tail=60 api
```

- **`SQLSERVER_URI inválida`**. Comprueba el formato y la codificación de la contraseña en ambas URI.
- **`TLS Handshake failed`, `x509` o certificado autofirmado**. En producción, instala un certificado emitido por una autoridad confiable para los contenedores y usa en ambas URI el nombre DNS que figura en el certificado. Si conectas por IP, el certificado debe incluirla en sus nombres alternativos. [Diagnóstico de certificados de Microsoft](https://learn.microsoft.com/en-us/sql/connect/odbc/connection-troubleshooting?view=sql-server-ver17)

En un entorno de pruebas con un certificado autofirmado, agrega `&TrustServerCertificate=true` a `SQLSERVER_URI` y `&TrustServerCertificate=yes` a `SQLSERVER_ODBC_URI`, manteniendo los parámetros `encrypt`. Esta excepción mantiene el cifrado y desactiva la verificación de la identidad del servidor. Vuelve a ejecutar `up -d --wait` con los mismos archivos Compose para que los contenedores carguen el cambio. [Configuración de cifrado y validación en ODBC](https://learn.microsoft.com/en-us/sql/connect/odbc/linux-mac/connection-string-keywords-and-data-source-names-dsns?view=sql-server-ver17)

#### SQL Server local de desarrollo

Define `MSSQL_SA_PASSWORD` en `.env`. Puedes generar una clave alfanumérica con `printf 'Aa1%s\n' "$(openssl rand -hex 24)"`. Si la clave contiene caracteres reservados en URI, define además `MSSQL_SA_PASSWORD_URLENCODED` con su valor codificado. Esta variante usa SQL Server 2022 Developer, crea la base `desd` y conserva los datos en `sqlserver-data`. Compose genera las dos URI y aplica la excepción de certificado de desarrollo. La imagen oficial usa Linux x86-64. [Plataformas soportadas por Microsoft](https://learn.microsoft.com/sql/linux/quickstart-install-connect-docker)

```bash
docker compose -f docker-compose.yml -f docker-compose.sqlserver.yml -f docker-compose.sqlserver.local.yml up -d --build --wait
curl http://localhost:${API_PORT:-5000}/health
# {"rabbitmq":true,"sqlserver":true,"status":"ok"}
```

Si vas a cambiar de motor en un proyecto Compose existente, primero ejecuta `down` con los mismos archivos que usaste para levantarlo y omite `-v` para conservar sus datos. Cada motor usa su propia base. El cambio de configuración no transfiere el historial.

---

## Rendimiento medido (Docker local)

Pruebas end-to-end sobre los 4 modelos simultáneos (`cude`, `rode`, `legibility`, `tilde`) con `tmpfs`, `mutool`/`pdfimages`/`libvips`, pipeline prefetch de 3 etapas y PostgreSQL 16:

| Escenario | Conversión | Tiempo total (`COMPLETED`) | Rendimiento |
|---|---|---|---|
| **PDF 50 págs × 4 modelos** (`200` inferencias, `mutool` paralelo a `960px`) | `0.038 s` (`0.76 ms/pág`) | **`2.305 s`** | **`21.7 págs/s`** (`0.046 s/pág`) |
| **Multi-TIFF 10 págs · 54.9 MB × 4 modelos** (`40` inferencias, `libvips` SIMD) | `0.100 s` (`10 ms/pág`) | **`0.598 s`** | **`16.7 págs/s`** (`0.060 s/pág`) |
| **Duplicados · 5 págs escaneadas** (`10` pares, `pdfimages` + SSIM `512px`) | `0.010 s` (`2 ms/pág`) | **`0.106 s`** | **`47.2 págs/s`** |
| **Hot-Folder local · 5 págs × 4 modelos + 2 CSVs + borrado** | `0.053 s` | **`0.394 s`** | **`12.7 págs/s`** |
| **Exportación HTTP CSV en streaming (200 filas)** | — | **`1.4 ms`** | Memoria constante `O(1)` |
| **Memoria RAM de `api` (Go REST + Hot-Folder)** | — | **`~13 MiB`** | — |

---

## Operación y escalado

### Escalado horizontal de workers
En servidores con muchos núcleos de CPU puedes levantar múltiples réplicas de `worker` o `duplicate` sin cambiar configuración:
```bash
docker compose up -d --scale worker=2 --scale duplicate=2
```
*(Cada worker calcula solo sus hilos de inferencia según las CPUs disponibles y el número de réplicas. Si cambias la cantidad de réplicas, ejecuta `docker compose restart worker`.)*

### Volumen compartido
`shared-data` es un volumen en disco. La conversión se pausa cuando queda menos del 10 % libre (máximo 2 GB) y, tras 5 minutos sin espacio, la tarea queda `FAILED`. Cada hora se borran los restos con más de 24 h de tareas terminadas.

Si la instalación ya tenía el volumen `tmpfs`, hay que recrearlo una vez, con las colas vacías (borra su contenido): `docker compose down`, `docker volume rm <proyecto>_shared-data`, `docker compose up -d --build`.

### Colas y Dead-Letter Queues (RabbitMQ)
- RabbitMQ no publica puertos. Para ver las colas: `docker compose exec rabbitmq rabbitmqctl list_queues name messages`
- Colas activas: `queue_worker`, `queue_dude`
- Colas de mensajes fallidos (exchange `desd.dlx`): `queue_worker_dlq`, `queue_dude_dlq`

### Reporte de errores (GlitchTip)
Con `SENTRY_DSN` en `.env`, la API, `worker` y `duplicate` envían sus errores a GlitchTip mediante el SDK de Sentry. Sin esa variable, el reporte queda desactivado.
- **API:** pánicos de los handlers, respuestas `5xx` agrupadas por ruta, fallos de arranque (base de datos, RabbitMQ) y errores del hot-folder.
- **Workers:** páginas o documentos que fallan y se envían a la DLQ, y errores al guardar resultados. Cada evento lleva las etiquetas `service`, `stage` y `task_id`.
- `SENTRY_ENVIRONMENT` separa entornos (`production` por defecto) y `SENTRY_TRACES_SAMPLE_RATE` fija la fracción de trazas (`0.01`).

### Endpoints de servicios locales
- **API REST:** `http://localhost:${API_PORT:-5000}`
- **Healthcheck:** `http://localhost:${API_PORT:-5000}/health`
- **PostgreSQL:** `localhost:5432`

---

## Documentación detallada

- **Arquitectura y decisiones técnicas:** [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)
- **Referencia completa de la API REST v1:** [docs/api/README.md](docs/api/README.md)
- **Microservicio API & Conversor (Go):** [services/api/README.md](services/api/README.md)
- **Microservicio Worker IA (Python):** [services/worker/README.md](services/worker/README.md)
- **Microservicio Duplicados (Python):** [services/duplicate/README.md](services/duplicate/README.md)
- **Guía de uso del Hot-Folder local:** [hotfolder/README.md](hotfolder/README.md)
