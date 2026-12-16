"""Calcula cuántos hilos de inferencia le tocan a cada modelo según el servidor y las réplicas."""

import os
import socket
import time


def available_cpus(cgroup_root: str = '/sys/fs/cgroup') -> float:
    """CPUs que este contenedor puede usar: afinidad y, si existe, el límite de cgroup."""
    if hasattr(os, 'sched_getaffinity'):
        cpus = float(len(os.sched_getaffinity(0)))
    else:
        cpus = float(os.cpu_count() or 4)

    try:  # cgroup v2: "max 100000" o "400000 100000"
        with open(os.path.join(cgroup_root, 'cpu.max')) as fh:
            quota, period = fh.read().split()
        if quota != 'max':
            cpus = min(cpus, int(quota) / int(period))
    except (OSError, ValueError):
        try:  # cgroup v1
            with open(os.path.join(cgroup_root, 'cpu', 'cpu.cfs_quota_us')) as fh:
                quota_us = int(fh.read())
            with open(os.path.join(cgroup_root, 'cpu', 'cpu.cfs_period_us')) as fh:
                period_us = int(fh.read())
            if quota_us > 0:
                cpus = min(cpus, quota_us / period_us)
        except (OSError, ValueError):
            pass
    return cpus


def replica_count(service: str = 'worker', attempts: int = 10, delay: float = 1.0) -> int:
    """Cuenta las IPs del servicio en la red de compose (una por réplica).

    Las réplicas arrancan casi a la vez, así que espera a que el conteo se repita tres veces.
    Fuera de compose el nombre no resuelve y devuelve 1.
    """
    last, stable = 0, 0
    for _ in range(attempts):
        try:
            infos = socket.getaddrinfo(service, None, socket.AF_INET)
            count = len({info[4][0] for info in infos})
        except socket.gaierror:
            count = 1
        stable = stable + 1 if count == last else 0
        last = count
        if stable >= 2:
            break
        time.sleep(delay)
    return max(1, last)


def threads_per_model(num_models: int) -> int:
    """Hilos por modelo según las CPUs del contenedor y las réplicas levantadas."""
    cpus = available_cpus()
    replicas = replica_count()
    threads = max(1, int(cpus / replicas) // max(1, num_models))
    print(
        f"[cpu_budget] cpus={cpus:g} replicas={replicas} modelos={num_models} -> {threads} hilo(s) por modelo",
        flush=True,
    )
    return threads
