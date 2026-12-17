# Referencia de la API REST v1 — DESD-API-Rest

Referencia de los endpoints del servicio `api` (Go 1.25, puerto interno `5000`). La API admite PostgreSQL y SQL Server. [Configuración del despliegue](../../README.md#inicio-rápido-quick-start)

---

## Seguridad y acceso

### 1. Control de acceso por IP / CIDR
Todas las rutas (excepto `GET /health` y `OPTIONS`) validan la IP del cliente contra la tabla `allowed_ips` del motor configurado. La caché en memoria dura 15 segundos y se invalida al modificar la tabla mediante `/api/v1/admin/allowed_ips`.
- Soporta IPs exactas (`127.0.0.1`, `::1`) y subredes CIDR (`172.16.0.0/12`, `192.168.0.0/16`).
- Si hay proxy inverso, toma la primera IP de la cabecera `X-Forwarded-For`.
- Si la IP no está autorizada, responde `403 Forbidden`.

### 2. Autenticación JWT (HS256) y Roles (RBAC)
- Obtener token: `POST /api/v1/auth` con `{ "username": "...", "password": "..." }`.
- Vigencia del token: **24 horas** (`sub` = ID numérico del usuario en string).
- Uso en rutas protegidas: cabecera `Authorization: Bearer <access_token>`.
- Usuarios con `is_active = false` son rechazados tanto en login como en cualquier ruta protegida (`403 Forbidden`).

#### Roles y visibilidad de procesamientos
| Rol | Visibilidad de tareas y exportación CSV | Gestión |
|---|---|---|
| `user` | Solo sus propios procesamientos | Perfil propio y eliminación de sus propias tareas |
| `encargado` | Sus propios procesamientos **y** los de los usuarios que tenga asignados (`encargado_users`) | Puede consultar su lista de usuarios a cargo (`GET /api/v1/encargado/users`) y filtrar `GET /api/v1/task?user_id=...` dentro de su alcance |
| `admin` | **Todos** los procesamientos y archivos del sistema | Administración total de usuarios, roles, asignaciones de encargados, tareas e IPs permitidas |

> El campo booleano `is_admin` se mantiene sincronizado automáticamente con `role == "admin"` para compatibilidad retroactiva.

### 3. Códigos de estado HTTP y formato de error
Todos los errores responden JSON consistente: `{ "message": "<descripción>" }`.

| Código | Significado |
|---|---|
| `200 OK` | Solicitud exitosa (JSON o stream CSV) |
| `201 Created` | Recurso creado |
| `202 Accepted` | Lote aceptado y encolado para procesamiento asíncrono |
| `204 No Content` | Recurso eliminado |
| `400 Bad Request` | Parámetros inválidos o faltantes |
| `401 Unauthorized` | Token ausente, expirado o credenciales inválidas |
| `403 Forbidden` | IP no permitida, permisos de administrador requeridos o `empresa_id` no permitido |
| `404 Not Found` | Recurso o `task_id` no encontrado |
| `409 Conflict` | `task_id` ya existe |
| `503 Service Unavailable` | Dependencia degradada en `/health` |

---

## Resumen de endpoints

| Método | Ruta | Auth | Descripción |
|---|---|---|---|
| `GET` | `/health` | No (sin filtro IP) | Estado del motor de base de datos configurado y de RabbitMQ |
| `POST` | `/api/v1/auth` | No | Autenticación y emisión de JWT |
| `POST` | `/api/v1/user` | No | Registro de nuevo usuario (no admin) |
| `GET` / `PUT` / `DELETE` | `/api/v1/user` | JWT | Consultar, actualizar o eliminar el usuario autenticado |
| `PUT` | `/api/v1/user/password` | JWT | Cambiar la propia contraseña (valida `current_password`) |
| `POST` | `/api/v1/worker` | JWT | Sube archivos y encola inferencia multi-modelo |
| `POST` | `/api/v1/duplicate` | JWT | Sube documentos y encola detección de páginas duplicadas |
| `GET` | `/api/v1/task` | JWT | Lista tareas visibles según rol (`user`: propias, `encargado`: propias + asignados, `admin`: todas) |
| `GET` / `DELETE` | `/api/v1/task/{task_id}` | JWT | Consulta detalle (según rol) o elimina una tarea (propietario o `admin`) |
| `GET` | `/api/v1/export/{task_id}` | JWT | Exporta resultados en streaming CSV (según permisos del rol) |
| `GET` | `/api/v1/export/{task_id}/metadata` | JWT | Descarga el CSV de metadatos de los archivos del lote |
| `GET` | `/api/v1/report/excel` | JWT (`admin` / `encargado`) | Descarga reporte Excel (`.xlsx`) de archivos procesados y resumen por usuario |
| `GET` | `/api/v1/report/statistics` | JWT (`admin` / `encargado`) | Consulta totales diarios de procesamiento por usuario |
| `GET` | `/api/v1/admin/activity` | JWT (`admin`) | Consulta la bitácora de acciones con paginación |
| `GET` | `/api/v1/encargado/users` | JWT (`encargado` / `admin`) | Lista los usuarios asignados al encargado autenticado |
| `GET` / `POST` / `PUT` / `DELETE` | `/api/v1/admin/user[/{user_id}]` | JWT (`admin`) | Administración completa de usuarios y roles (`admin`, `encargado`, `user`) |
| `PUT` | `/api/v1/admin/user/{user_id}/password` | JWT (`admin`) | Restablecer la contraseña de cualquier usuario (`new_password`) |
| `GET` / `PUT` | `/api/v1/admin/encargado/{encargado_id}/users` | JWT (`admin`) | Lista o reemplaza los usuarios asignados a un `encargado` |
| `POST` / `DELETE` | `/api/v1/admin/encargado/{encargado_id}/users/{user_id}` | JWT (`admin`) | Asigna o desasigna un usuario específico a un `encargado` |
| `GET` / `DELETE` | `/api/v1/admin/task[/{task_id}]` | JWT (`admin`) | Administración global de tareas |
| `GET` / `POST` / `PUT` / `DELETE` | `/api/v1/admin/allowed_ips[/{id}]` | JWT (`admin`) | Gestión de IPs y rangos CIDR permitidos |
| `GET` | `/api/v1/empresas` | JWT | Lista los proyectos que el usuario puede indicar en `empresa_id` |
| `GET` / `POST` / `PUT` | `/api/v1/admin/empresas[/{empresa_id}]` | JWT (`admin`) | Administración de proyectos (empresas) |
| `GET` / `PUT` / `DELETE` | `/api/v1/admin/empresas/{empresa_id}/users[/{user_id}]` | JWT (`admin`) | Membresías de usuarios en un proyecto |

---

## Especificación de endpoints

### Healthcheck

#### `GET /health`
Comprueba la conectividad con la base de datos y RabbitMQ. La respuesta identifica el motor configurado con la clave `postgres` o `sqlserver`. Devuelve `200 OK` si ambas dependencias están disponibles. Si alguna falla, devuelve `503 Service Unavailable`, `"status": "degraded"` y `false` para la dependencia afectada.

Ejemplo con PostgreSQL.

```json
{
  "status": "ok",
  "postgres": true,
  "rabbitmq": true
}
```

Ejemplo con SQL Server.

```json
{
  "status": "ok",
  "sqlserver": true,
  "rabbitmq": true
}
```

---

### Estadísticas y bitácora

Ambos endpoints aceptan estos filtros de fechas.

| Parámetro | Descripción |
|---|---|
| `from` | Fecha inicial inclusiva en formato `YYYY-MM-DD`. Por defecto, 29 días antes de `to`. |
| `to` | Fecha final inclusiva en formato `YYYY-MM-DD`. Por defecto, el día actual en el desplazamiento seleccionado. |
| `tz_offset_minutes` | Desplazamiento fijo respecto de UTC entre `-840` y `840` minutos. Por defecto `0`. Para Colombia se usa `-300`. |

Un rango invertido o un parámetro inválido devuelve `400 Bad Request`. Las dos respuestas incluyen `Cache-Control: no-store`.

#### `GET /api/v1/report/statistics`

Disponible para `admin` y `encargado`. El administrador puede consultar todos los usuarios. El encargado puede consultar su propio procesamiento y el de los usuarios asignados. Pedir un usuario fuera de su alcance devuelve `403 Forbidden`.

- `user_id` y `user_ids` aceptan un identificador positivo y una lista separada por comas, respectivamente. Pueden combinarse.
- `status` filtra por estado actual del lote. Valores admitidos `UPLOADING`, `PENDING`, `RUNNING`, `COMPLETED` y `FAILED`.

La respuesta contiene una fila por día y usuario con lotes, ordenada por día y luego por ID de usuario. El día corresponde a la creación del lote, con el desplazamiento solicitado. `batches` cuenta todos los lotes incluidos en el filtro. `completed` y `failed` cuentan los que tienen esos estados. `files` y `pages` se toman de los archivos registrados. Para lotes históricos, se reconstruyen con el nombre y la página de cada resultado disponible, contando una vez cada página por archivo. Si faltan nombres, se usa el contador de archivos procesados de la tarea.

```bash
curl -fsS -G -H "Authorization: Bearer $TOKEN" \
  --data-urlencode 'from=2026-11-01' --data-urlencode 'to=2026-11-30' \
  --data-urlencode 'tz_offset_minutes=-300' --data-urlencode 'user_ids=2,3' \
  'http://localhost:5000/api/v1/report/statistics'
```

```json
{
  "daily": [
    {
      "day": "2026-11-30",
      "user_id": 2,
      "username": "operador",
      "batches": 3,
      "completed": 2,
      "failed": 1,
      "files": 5,
      "pages": 18
    }
  ]
}
```

Si el filtro no encuentra lotes, devuelve `{"daily":[]}`.

#### `GET /api/v1/admin/activity`

Disponible para `admin`. `user_id` filtra por el autor de la acción. La respuesta contiene hasta 50 eventos en orden descendente de ID. Si incluye `next_before_id`, usa ese valor en `before_id` con los mismos filtros para obtener la siguiente página. Si no hay eventos, devuelve `{"events":[]}`.

```bash
curl -fsS -G -H "Authorization: Bearer $TOKEN" \
  --data-urlencode 'user_id=2' --data-urlencode 'before_id=152' \
  'http://localhost:5000/api/v1/admin/activity'
```

```json
{
  "events": [
    {
      "id": 151,
      "occurred_at": "2026-11-30T16:48:00Z",
      "actor_id": 2,
      "actor_name": "operador",
      "action": "csv_requested",
      "target_id": "lote_2026_11",
      "http_status": 200,
      "event_source": "HTTP",
      "result_id": 12
    }
  ]
}
```

Los eventos con `event_source: "PROCESSING"` los escriben los workers (`page_failed`, `document_failed`). Tienen `http_status: 0` y pueden incluir `result_file_id`, `filename`, `page_number`, `model_name`, `processing_stage`, `attempt_number`, `message_id` y `error_code`.

| Acción | Operación registrada | `target_id` cuando aplica |
|---|---|---|
| `login` | Inicio de sesión exitoso | Omitido |
| `audit_upload` | Solicitud de auditoría con modelos | ID de tarea |
| `duplicate_upload` | Solicitud de detección de duplicados | ID de tarea |
| `csv_requested` | Solicitud de exportación CSV | ID de tarea |
| `metadata_csv_requested` | Solicitud de exportación CSV de metadatos | ID de tarea |
| `excel_requested` | Solicitud del reporte Excel | Omitido |
| `task_deleted` | Solicitud de eliminación de una tarea desde la ruta de usuario o de administración | ID de tarea |
| `users_bulk_created` | Carga masiva de usuarios | Cantidad de usuarios creados |
| `user_updated` / `user_role_changed` | Actualización por un administrador o cambio efectivo de rol | ID del usuario actualizado |
| `empresa_created` / `empresa_updated` | Creación o actualización de un proyecto | ID del proyecto |
| `empresa_default_changed` | Cambio del proyecto por defecto | ID del proyecto |
| `empresa_deleted` | Eliminación de un proyecto | ID del proyecto |
| `empresa_member_updated` / `empresa_member_removed` | Alta, cambio o baja de una membresía | ID del usuario |

Las operaciones protegidas se registran cuando llegan al controlador tras comprobar la autenticación y el rol de la ruta. El campo `http_status` permite distinguir el resultado de cada solicitud. La bitácora guarda el ID y nombre que tenía el autor al realizar la acción, incluso si luego cambia o se elimina su cuenta. Los eventos se registran desde que arranca la API con esta función. Las estadísticas pueden incluir lotes anteriores. Si falla la escritura de un evento, el error queda en el log de la API y se conserva la respuesta original.

---

### Cargas masivas *(rol `admin`)*

Cada elemento tiene su propio resultado, en el mismo orden de la petición. La respuesta es `200` aunque algunas filas fallen.

#### `POST /api/v1/admin/user/bulk`

Hasta 200 usuarios por petición. `role` (`user` por defecto) e `is_active` (`true`) son opcionales. Un usuario que ya existe no se modifica.

```json
{ "users": [ { "username": "1000000001", "password": "Cambiar123*", "role": "user", "is_active": true } ] }
```

```json
{ "results": [ { "username": "1000000001", "id": 12, "status": "created" } ] }
```

`status`: `created`, `exists` o `error` (con `message`).

#### `POST /api/v1/admin/empresas/members/bulk`

Hasta 500 operaciones por petición. `action` es `add` o `remove`; quitar una membresía que no existe devuelve `ok`.

```json
{ "operations": [ { "empresa_id": 1, "user_id": 12, "action": "add" } ] }
```

```json
{ "results": [ { "empresa_id": 1, "user_id": 12, "status": "ok" } ] }
```

---

### Modelos disponibles para el usuario

#### `GET /api/v1/user/models`

Unión de los modelos de sus proyectos; si no tiene exactamente uno, incluye los del proyecto por defecto. La app lo usa para ocultar las secciones que el usuario no puede usar. Respuesta: `{"modelos": ["rode", "dude"]}`.

---

### Proyecto por defecto *(rol `admin`)*

#### `PUT /api/v1/admin/empresas/{empresa_id}/default`

Recibe las cargas sin proyecto explícito de quien no tiene exactamente uno. Solo hay uno (`is_default`), siempre activo y no se puede eliminar. Responde `204` o `404`.

---

### Eliminar un proyecto *(rol `admin`)*

#### `DELETE /api/v1/admin/empresas/{empresa_id}`

Borra el proyecto, sus membresías y sus modelos. Responde `204`, `404` si no existe o `409` si es el proyecto por defecto o ya tiene procesamientos (en ese caso, desactívalo).

---

### Autenticación

#### `POST /api/v1/auth`
- **Body JSON:** `{ "username": "admin", "password": "admin" }`
- **Respuesta `200 OK`:**
```json
{
  "access_token": "eyJhbGciOiJIUzI1NiIs...",
  "role": "admin",
  "user": {
    "id": 1,
    "username": "admin",
    "role": "admin",
    "is_admin": true,
    "is_active": true
  }
}
```

---

### Procesamiento de documentos

#### `POST /api/v1/worker`
Convierte documentos en paralelo directo a `/shared-data` (`tmpfs`) y publica en streaming a `queue_worker`.
- **Content-Type:** `multipart/form-data`
- **Campos:**
  - `files` *(requerido, repetible)*: imágenes (`jpg`, `jpeg`, `png`), documentos (`pdf`, `tif`, `tiff`) o un `.zip`.
  - `models` *(requerido)*: lista CSV de modelos válidos `{cude, rode, tilde, legibility, blanco}`.
  - `task_id` *(opcional)*: identificador único; si se omite se genera automáticamente.
  - `source_path` *(opcional)*: prefijo de ruta de origen para registrar en `result_file` y mostrar en el reporte Excel.
  - `sample_percent` *(opcional, **solo admin**)*: entero de 1 a 100 (por defecto 100). Con menos de 100 se sortean páginas sobre el total del lote (redondeando hacia arriba) y solo esas se procesan; otros roles reciben `403`. No aplica a `/api/v1/duplicate` (`400`). La tarea devuelve `sample_percent` y `total_pages`, el CSV de metadatos `paginas_totales` y `paginas_muestra`, y el Excel las columnas "Muestra (%)" y "Páginas del archivo". El CSV detallado lista todas las páginas, con las no procesadas sin resultado.
  - `empresa_id` *(opcional)*: proyecto (`empresa.id`) del lote. El usuario debe tener una membresía activa en él (`empresa_usuario`), salvo que sea `admin`; si no, responde `403`. Si se omite, se usa la única membresía activa del usuario o, si tiene ninguna o varias, el proyecto `DEFAULT`.
- **Respuesta `202 Accepted`:**
```json
{
  "task_id": "lote_2026_01"
}
```
- **Ejemplo:**
```bash
curl -X POST http://localhost:5000/api/v1/worker \
  -H "Authorization: Bearer $TOKEN" \
  -F "models=cude,rode,legibility,tilde,blanco" \
  -F "task_id=lote_2026_01" \
  -F "files=@factura_1.pdf" \
  -F "files=@escaneo_2.tiff"
```

#### `POST /api/v1/duplicate`
Convierte documentos PDF/TIFF y encola detección de páginas duplicadas (`queue_dude`).
- **Content-Type:** `multipart/form-data`
- **Campos:**
  - `files` *(requerido, repetible)*: documentos (`pdf`, `tif`, `tiff`) o un `.zip`.
  - `task_id` *(opcional)*: identificador único.
  - `source_path` *(opcional)*: prefijo de ruta de origen para el reporte Excel.
  - `empresa_id` *(opcional)*: proyecto del lote, con las mismas reglas que en `POST /api/v1/worker`.
- **Respuesta `202 Accepted`:** `{ "task_id": "..." }`

---

### Seguimiento y gestión de tareas

#### `GET /api/v1/task`
Lista las tareas visibles según el rol del usuario autenticado:
- **`user`:** solo sus propias tareas.
- **`encargado`:** sus propias tareas + las de los usuarios asignados a su cargo.
- **`admin`:** todas las tareas del sistema.

- **Query params opcionales:**
  - `user_id`: filtra por un usuario específico (`admin` puede filtrar por cualquiera; `encargado` solo por sí mismo o sus usuarios asignados; `user` solo por sí mismo).
  - `status`: `UPLOADING` | `PENDING` | `RUNNING` | `COMPLETED` | `FAILED`
  - `order_type`: `created_at` *(defecto)* | `updated_at` | `id` | `collection_id`
  - `order_by`: `desc` *(defecto)* | `asc`
- **Respuesta `200 OK`:**
```json
{
  "total_results": 1,
  "results": [
    {
      "id": 12,
      "collection_id": "lote_2026_01",
      "user_id": 1,
      "username": "admin",
      "created_at": "2026-11-26T00:10:00Z",
      "updated_at": "2026-11-26T00:10:00Z",
      "status": {
        "id": 12,
        "result_id": 12,
        "status": "COMPLETED",
        "total_files": 2,
        "total_files_processed": 2,
        "total_items_expected": 80,
        "total_items_processed": 80,
        "models": "cude,rode,legibility,tilde,blanco",
        "current_file": "escaneo_2.tiff",
        "last_updated": "2026-11-26T00:10:01Z"
      }
    }
  ]
}
```

#### `GET /api/v1/task/{task_id}`
Devuelve el objeto de tarea individual con su estado detallado.

#### `DELETE /api/v1/task/{task_id}`
Marca la tarea como eliminada (`result.deleted_at`) y borra sus archivos temporales en `/shared-data/{task_id}` (requiere ser el propietario; devuelve `204 No Content`). Deja de aparecer en consultas y reportes; sus registros se conservan y el `task_id` no se puede reutilizar.

---

### Exportación CSV en streaming

#### `GET /api/v1/export/{task_id}`
Lee los resultados fila por fila desde la base configurada y escribe la respuesta HTTP como `text/csv; charset=utf-8`. Las filas se leen en orden ascendente por `result_item.id`. Los campos salen de `result_item.data` y la ruta, de `result_file`.

- **Query params:**
  - `formato` *(opcional)*: `normal` *(defecto)* | `no_tecnico`

#### Comportamiento de formatos
- **`normal`:**
  - Para inferencia (`worker`): columnas `task_id,nombre_archivo,pagina,confianza,nombre_clase,modelo,tiempo_inferencia`, seguidas de los campos adicionales y `file_path`.
  - Para duplicados (`dude`): columnas `task_id,filename,pagina1,pagina2,similitud` (y `message` si algún documento no tuvo duplicados), con `file_path` al final.
- **`no_tecnico`:**
  - Filtra únicamente hallazgos problemáticos con `nombre_clase` en: `inclinado`, `rotado`, `con corte de informacion`, `no legible` (con confianza `>= 80%`), además de `en blanco` y `dudosa` (del modelo `blanco`, siempre incluidos para revisión humana).
  - Requiere `confianza >= 80%` (acepta formato `"97.33%"` o numérico).
  - Convierte la confianza a etiqueta legible:
    - `>= 95%` → `muy probable`
    - `90% – 94.99%` → `probable`
    - `80% – 89.99%` → `quizás con error`
  - Columnas fijas en orden: `task_id,nombre_archivo,pagina,nombre_clase,confianza,file_path`.

`file_path` contiene la ruta registrada para el archivo. La celda queda vacía cuando no se conoce la ruta o hay varias rutas registradas con el mismo nombre en el lote.

```bash
curl -H "Authorization: Bearer $TOKEN" \
  "http://localhost:5000/api/v1/export/lote_2026_01?formato=no_tecnico" -o reporte.csv
```

---

### CSV de metadatos por lote

#### `GET /api/v1/export/{task_id}/metadata`

Descarga `{task_id}_metadatos.csv` en UTF-8 con una fila por archivo registrado en `result_file`, ordenada por ID de registro. El propietario, un encargado con acceso al propietario y los administradores pueden descargarlo.

```csv
task_id,nombre_archivo,formato,dpi_x,dpi_y,tiene_ocr,compresion,file_path
lote_01,expediente.pdf,pdf,300,300,si,jpeg,/documentos/expediente.pdf
lote_01,foto.png,png,,,no,deflate,/documentos/foto.png
```

Los campos desconocidos quedan vacíos. `tiene_ocr` admite `si`, `no` o una celda vacía. Un lote accesible sin archivos registrados devuelve un CSV que contiene solo el encabezado. Para abrir el CSV como hoja de cálculo, los identificadores y nombres con prefijos de fórmula se exportan con un apóstrofo al inicio.

```bash
curl -fsS -H "Authorization: Bearer $TOKEN" \
  "http://localhost:5000/api/v1/export/lote_01/metadata" -o lote_01_metadatos.csv
```

---

### Reporte Excel de archivos procesados

#### `GET /api/v1/report/excel` *(roles `admin` y `encargado`)*
Genera y descarga un libro Excel (`.xlsx`) con dos hojas:
1. **`Archivos Procesados`**: `Usuario`, `Rol`, `Task ID`, `Nombre de Archivo`, `Ruta`, `Fecha`, `Hora`, `Origen` (`api` / `hotfolder`), `Modelos`, `Páginas`, `Tamaño (KB)`, `Estado Tarea`, `Hallazgos / Alertas`.
2. **`Resumen por Usuario`**: totales agrupados por usuario (`Total Lotes`, `Total Archivos`, `Total Páginas`, `Total Alertas`, `Último Procesamiento`) y fila `TOTAL`.

- **Alcance por rol:**
  - `admin`: todos los usuarios, o los indicados en `user_id` / `user_ids`.
  - `encargado`: sus propios archivos y los de sus usuarios asignados, o el subconjunto indicado en `user_id` / `user_ids` (si incluye un usuario no asignado devuelve `403 Forbidden`).
  - `user`: `403 Forbidden`.
- **Query params opcionales:**
  - `user_id`: ID de un usuario específico.
  - `user_ids`: lista CSV de IDs de usuarios seleccionados (ej. `user_ids=2,3,4`).
  - `from` / `fecha_desde`: fecha inicial (`YYYY-MM-DD` o RFC3339).
  - `to` / `fecha_hasta`: fecha final (`YYYY-MM-DD` o RFC3339).
  - `status`: `UPLOADING` | `PENDING` | `RUNNING` | `COMPLETED` | `FAILED`.

```bash
# Admin: reporte de usuarios seleccionados
curl -H "Authorization: Bearer $ADMIN_TOKEN" \
  "http://localhost:5000/api/v1/report/excel?user_ids=2,3&from=2026-11-01" \
  -o reporte_archivos.xlsx
```

---

### Administración (requiere `role = "admin"`)

- **Usuarios y roles:**
  - `GET /api/v1/admin/user` *(opcional `?role=admin|encargado|user`)*
  - `GET /api/v1/admin/user/{user_id}`
  - `POST /api/v1/admin/user` — body: `{ "username": "...", "password": "...", "role": "encargado", "is_active": true, "assigned_user_ids": [2, 3] }`
  - `PUT /api/v1/admin/user/{user_id}` — permite actualizar `username`, `password`, `role`, `is_active` y `assigned_user_ids`
  - `PUT /api/v1/admin/user/{user_id}/password` — restablece contraseña de cualquier usuario: `{ "new_password": "..." }`
  - `DELETE /api/v1/admin/user/{user_id}`
- **Cambio de contraseña propia (cualquier rol autenticado):**
  - `PUT /api/v1/user/password` — body: `{ "current_password": "...", "new_password": "..." }` (valida contraseña actual)
- **Asignación de usuarios a encargados:**
  - `GET /api/v1/admin/encargado/{encargado_id}/users` — lista los usuarios asignados a ese encargado
  - `PUT /api/v1/admin/encargado/{encargado_id}/users` — reemplaza la lista completa con `{ "user_ids": [2, 3, 4] }`
  - `POST /api/v1/admin/encargado/{encargado_id}/users/{user_id}` — asigna un usuario al encargado
  - `DELETE /api/v1/admin/encargado/{encargado_id}/users/{user_id}` — desasigna un usuario del encargado
- **Tareas globales:** `GET /api/v1/admin/task` *(opcional `?user_id=&status=&order_type=&order_by=`)*, `GET /api/v1/admin/task/{task_id}`, `DELETE /api/v1/admin/task/{task_id}`
- **Lista blanca de IPs:** `GET /api/v1/admin/allowed_ips`, `GET /api/v1/admin/allowed_ips/{id}`, `POST /api/v1/admin/allowed_ips`, `PUT /api/v1/admin/allowed_ips/{id}`, `DELETE /api/v1/admin/allowed_ips/{id}`
- **Proyectos (empresas):** cada resultado pertenece a un proyecto (`empresa_id`). Los resultados anteriores a la migración están en el proyecto `DEFAULT`.
  - `GET /api/v1/empresas` *(cualquier rol)* — proyectos activos que el usuario puede elegir al subir un lote: todos para `admin`, sus membresías activas para el resto. Respuesta: `[{ "id": 3, "codigo_visible": "ACME", "nombre": "Acme", "is_active": true }]`
  - `GET /api/v1/admin/empresas` — todos los proyectos, incluidos los inactivos
  - `POST /api/v1/admin/empresas` — body: `{ "codigo_visible": "ACME", "nombre": "Acme", "is_active": true }`. `409` si el código ya existe
  - `PUT /api/v1/admin/empresas/{empresa_id}` — actualiza `codigo_visible`, `nombre` o `is_active` (solo los campos enviados)
  - `GET /api/v1/admin/empresas/{empresa_id}/users` — membresías: `[{ "user_id": 2, "username": "ana", "role": "user", "is_active": true }]`
  - `PUT /api/v1/admin/empresas/{empresa_id}/users/{user_id}` — crea o actualiza la membresía. Body opcional `{ "role": "...", "is_active": false }`; sin body la crea activa con rol `user` o conserva la existente. `404` si el proyecto o el usuario no existen
  - `DELETE /api/v1/admin/empresas/{empresa_id}/users/{user_id}`

---

## Diagramas

- [docs/api/endpoints-overview.mmd](endpoints-overview.mmd)
- [docs/api/auth-flow.mmd](auth-flow.mmd)
- [Modelo de datos con los tipos de PostgreSQL](er-model.mmd). [Migraciones de SQL Server](../../services/api/internal/db/migrations/sqlserver)
- [docs/api/sequence-export.mmd](sequence-export.mmd)
