from collections import OrderedDict
import threading


class DeletedTaskCache:
    """Caché thread-safe y acotada de task_ids confirmados como eliminados."""

    def __init__(self, max_size: int = 512) -> None:
        self._max_size = max(1, max_size)
        self._lock = threading.Lock()
        self._items: OrderedDict[str, None] = OrderedDict()

    def contains(self, task_id: str) -> bool:
        if not task_id:
            return False
        with self._lock:
            if task_id not in self._items:
                return False
            self._items.move_to_end(task_id)
            return True

    def add(self, task_id: str) -> None:
        if not task_id:
            return
        with self._lock:
            self._items[task_id] = None
            self._items.move_to_end(task_id)
            while len(self._items) > self._max_size:
                self._items.popitem(last=False)
