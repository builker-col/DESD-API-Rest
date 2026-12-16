import importlib.util
import os
import pathlib
import socket
import tempfile
import unittest
from unittest import mock

_MODULE_PATH = pathlib.Path(__file__).resolve().parents[1] / "utils" / "cpu_budget.py"
_SPEC = importlib.util.spec_from_file_location("worker_cpu_budget", _MODULE_PATH)
assert _SPEC is not None and _SPEC.loader is not None
cpu_budget = importlib.util.module_from_spec(_SPEC)
_SPEC.loader.exec_module(cpu_budget)


def _addrs(n):
    return [(socket.AF_INET, 0, 0, '', (f'10.0.0.{i}', 0)) for i in range(n)]


class TestAvailableCpus(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = pathlib.Path(self.tmp.name)
        patcher = mock.patch.object(cpu_budget.os, 'sched_getaffinity', lambda _pid: set(range(16)), create=True)
        patcher.start()
        self.addCleanup(patcher.stop)

    def test_cgroup_v2_quota(self) -> None:
        (self.root / 'cpu.max').write_text('400000 100000\n')
        self.assertEqual(cpu_budget.available_cpus(str(self.root)), 4)

    def test_cgroup_v2_without_limit(self) -> None:
        (self.root / 'cpu.max').write_text('max 100000\n')
        self.assertEqual(cpu_budget.available_cpus(str(self.root)), 16)

    def test_cgroup_v1_quota(self) -> None:
        (self.root / 'cpu').mkdir()
        (self.root / 'cpu' / 'cpu.cfs_quota_us').write_text('200000')
        (self.root / 'cpu' / 'cpu.cfs_period_us').write_text('100000')
        self.assertEqual(cpu_budget.available_cpus(str(self.root)), 2)


class TestReplicaCount(unittest.TestCase):
    def test_waits_for_late_replicas(self) -> None:
        results = [_addrs(1), _addrs(3), _addrs(4), _addrs(4), _addrs(4)]
        with mock.patch.object(cpu_budget.socket, 'getaddrinfo', side_effect=results):
            self.assertEqual(cpu_budget.replica_count(delay=0), 4)

    def test_outside_compose_is_one(self) -> None:
        with mock.patch.object(cpu_budget.socket, 'getaddrinfo', side_effect=socket.gaierror):
            self.assertEqual(cpu_budget.replica_count(delay=0), 1)


class TestThreadsPerModel(unittest.TestCase):
    def _threads(self, cpus, replicas):
        with mock.patch.dict(os.environ, {}, clear=True), \
                mock.patch.object(cpu_budget, 'available_cpus', return_value=cpus), \
                mock.patch.object(cpu_budget, 'replica_count', return_value=replicas):
            return cpu_budget.threads_per_model(5)

    def test_splits_cpus_between_replicas_and_models(self) -> None:
        self.assertEqual(self._threads(16, 1), 3)
        self.assertEqual(self._threads(32, 2), 3)
        self.assertEqual(self._threads(16, 4), 1)

    def test_ignores_env_variable(self) -> None:
        with mock.patch.dict(os.environ, {'INFERENCE_NUM_THREADS': '7'}), \
                mock.patch.object(cpu_budget, 'available_cpus', return_value=16), \
                mock.patch.object(cpu_budget, 'replica_count', return_value=1):
            self.assertEqual(cpu_budget.threads_per_model(5), 3)


if __name__ == '__main__':
    unittest.main()
