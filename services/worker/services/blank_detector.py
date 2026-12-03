"""Runner de cascada (XGBoost + MobileNetV3-Large ONNX) para detección de páginas en blanco."""

import json
import os
import time
from typing import Tuple

import cv2
import numpy as np
import onnxruntime as ort
import xgboost as xgb

FEATURE_VERSION = "1"
GRID_SIZE = 3
DARK_LEVELS = (100, 160, 210, 235)
DPI = 200
LONG_EDGE = 1400
CNN_SIZE = 512
ENGINES = ("cascada", "xgboost", "mobilenet")


def resize_long_edge(gray: np.ndarray, longest: int) -> np.ndarray:
    height, width = gray.shape
    scale = longest / max(height, width)
    if scale == 1:
        return gray
    method = cv2.INTER_AREA if scale < 1 else cv2.INTER_LINEAR
    return cv2.resize(
        gray,
        (max(1, round(width * scale)), max(1, round(height * scale))),
        interpolation=method,
    )


def cnn_input(gray: np.ndarray, size: int = CNN_SIZE) -> np.ndarray:
    resized = resize_long_edge(gray, size)
    height, width = resized.shape
    canvas = np.full((size, size), 255, dtype=np.uint8)
    top, left = (size - height) // 2, (size - width) // 2
    canvas[top : top + height, left : left + width] = resized
    return canvas[np.newaxis]


def image_features(gray: np.ndarray, dpi: int = DPI) -> list[float]:
    height, width = gray.shape
    histogram = np.bincount(gray.ravel(), minlength=256) / gray.size
    nonzero = histogram[histogram > 0]
    entropy = -np.sum(nonzero * np.log2(nonzero))

    kernel_size = max(3, round(15 * dpi / 200) | 1)
    kernel = cv2.getStructuringElement(cv2.MORPH_RECT, (kernel_size, kernel_size))
    contrast = cv2.morphologyEx(gray, cv2.MORPH_BLACKHAT, kernel)
    ink = (gray < 210) | (contrast >= 16)

    margin_y, margin_x = round(height * 0.05), round(width * 0.05)
    center = ink[margin_y : height - margin_y, margin_x : width - margin_x]
    edge_pixels = ink.size - center.size
    edge_ink = (int(ink.sum()) - int(center.sum())) / max(1, edge_pixels)

    features = [
        *(histogram[:level].sum() for level in DARK_LEVELS),
        float(gray.mean()) / 255,
        float(gray.std()) / 255,
        entropy / 8,
        float(contrast.mean()) / 255,
        float(np.mean(contrast >= 8)),
        float(np.mean(contrast >= 25)),
        float(center.mean()),
        edge_ink,
    ]
    for projection in (ink.mean(axis=0), ink.mean(axis=1)):
        features.extend((projection.max(), projection.std(), np.quantile(projection, 0.95)))

    _, _, stats, _ = cv2.connectedComponentsWithStats(ink.astype(np.uint8))
    components = stats[1:]
    areas = components[:, cv2.CC_STAT_AREA]
    normalized_areas = areas / (dpi / 200) ** 2
    features.extend(
        np.count_nonzero((normalized_areas >= low) & (normalized_areas < high))
        for low, high in ((0, 5), (5, 25), (25, 200), (200, 2000), (2000, np.inf))
    )
    features.extend(
        (
            areas.max(initial=0) / gray.size,
            np.median(normalized_areas) if areas.size else 0,
            components[:, cv2.CC_STAT_WIDTH].max(initial=0) / width,
            components[:, cv2.CC_STAT_HEIGHT].max(initial=0) / height,
            np.count_nonzero(
                components[:, cv2.CC_STAT_WIDTH] >= 3 * components[:, cv2.CC_STAT_HEIGHT]
            ),
            np.count_nonzero(
                components[:, cv2.CC_STAT_HEIGHT] >= 3 * components[:, cv2.CC_STAT_WIDTH]
            ),
        )
    )
    row_regions = np.array_split(ink, GRID_SIZE, axis=0)
    for row in row_regions:
        for region in np.array_split(row, GRID_SIZE, axis=1):
            features.append(region.mean() if region.size else 0)
    return [float(value) for value in features]


class BlankCascadeRunner:
    """Ejecuta la cascada XGBoost + MobileNetV3-Large (ONNX) sobre páginas en escala de grises."""

    def __init__(self, name: str, spec: dict, num_threads: int) -> None:
        self.name = name
        self.engine = spec.get("engine", "cascada")
        if self.engine not in ENGINES:
            raise ValueError(f"Motor desconocido para {name}: {self.engine}")

        package_dir = spec["package_dir"]
        info_path = os.path.join(package_dir, "modelo.json")
        with open(info_path, "r", encoding="utf-8") as f:
            info = json.load(f)

        if (
            info.get("formato") != 1
            or info.get("caracteristicas") != FEATURE_VERSION
            or info.get("dpi") != DPI
            or info.get("lado_mayor") != LONG_EDGE
            or info.get("cnn_lado") != CNN_SIZE
        ):
            raise ValueError(f"El paquete de modelos en {package_dir} usa un preprocesamiento incompatible.")

        thresholds = info["umbrales"]
        self.keep_threshold = float(thresholds["keep"])
        self.blank_threshold = float(thresholds["blank"])
        self.dpi = int(info["dpi"])
        self.long_edge = int(info["lado_mayor"])
        self.cnn_size = int(info["cnn_lado"])

        self.booster: xgb.Booster | None = None
        if self.engine != "mobilenet":
            self.booster = xgb.Booster()
            self.booster.load_model(os.path.join(package_dir, "xgboost.json"))
            self.booster.set_param({"nthread": max(1, num_threads)})

        self.cnn: ort.InferenceSession | None = None
        if self.engine != "xgboost":
            ort.disable_telemetry_events()
            sess_options = ort.SessionOptions()
            sess_options.graph_optimization_level = ort.GraphOptimizationLevel.ORT_ENABLE_ALL
            sess_options.execution_mode = ort.ExecutionMode.ORT_SEQUENTIAL
            sess_options.intra_op_num_threads = max(1, num_threads)
            sess_options.inter_op_num_threads = 1
            self.cnn = ort.InferenceSession(
                os.path.join(package_dir, "mobilenet.onnx"),
                sess_options=sess_options,
                providers=["CPUExecutionProvider"],
            )

    def prepare(self, img: np.ndarray) -> np.ndarray:
        """Convierte a escala de grises y redimensiona al lado mayor esperado (hilo de prefetch)."""
        gray = cv2.cvtColor(img, cv2.COLOR_BGR2GRAY) if img.ndim == 3 else img
        return resize_long_edge(gray, self.long_edge)

    def _cnn_score(self, gray: np.ndarray) -> float:
        tensor = cnn_input(gray, self.cnn_size)[np.newaxis].astype(np.float32) / 255.0
        out = self.cnn.run(["puntaje_blanca"], {"pagina": tensor})[0]
        return float(out.reshape(-1)[0])

    def infer(self, gray: np.ndarray) -> Tuple[dict, float]:
        start_time = time.perf_counter()

        xgb_score = float("nan")
        if self.booster is not None:
            feats = np.asarray([image_features(gray, self.dpi)], dtype=np.float32)
            xgb_score = float(self.booster.predict(xgb.DMatrix(feats))[0])

        if self.engine == "xgboost":
            score = xgb_score
        elif self.engine == "mobilenet":
            score = self._cnn_score(gray)
        else:
            if xgb_score <= self.keep_threshold:
                score = xgb_score
            else:
                cnn_score = self._cnn_score(gray)
                score = min(xgb_score, cnn_score)

        if score <= self.keep_threshold:
            class_name = "con contenido"
            confidence = 1.0 - score
        elif score >= self.blank_threshold:
            class_name = "en blanco"
            confidence = score
        else:
            class_name = "dudosa"
            confidence = score

        elapsed = time.perf_counter() - start_time
        return {"class_name": class_name, "confidence": confidence, "score": score}, elapsed
