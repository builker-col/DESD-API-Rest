"""Reporte de errores a GlitchTip mediante el SDK de Sentry.

Sin SENTRY_DSN no se inicializa, y capture() no hace nada.
"""

import os

import sentry_sdk


def init_error_reporting(service: str) -> None:
    dsn = os.getenv("SENTRY_DSN", "").strip()
    if not dsn:
        return
    try:
        rate = float(os.getenv("SENTRY_TRACES_SAMPLE_RATE", "0.01"))
    except ValueError:
        rate = 0.01
    try:
        sentry_sdk.init(
            dsn=dsn,
            environment=os.getenv("SENTRY_ENVIRONMENT", "").strip() or "production",
            server_name=service,
            traces_sample_rate=rate,
        )
    except Exception as exc:  # Un DSN inválido no debe detener el worker.
        print(f"[error_reporting] GlitchTip desactivado: {exc}", flush=True)
        return
    sentry_sdk.set_tag("service", service)
    print("[error_reporting] Reporte de errores a GlitchTip activo", flush=True)


def capture(exc: BaseException, **tags) -> None:
    """Reporta una excepción ya manejada con etiquetas de contexto."""
    with sentry_sdk.new_scope() as scope:
        for key, value in tags.items():
            if value not in (None, ""):
                scope.set_tag(key, str(value))
        sentry_sdk.capture_exception(exc)
