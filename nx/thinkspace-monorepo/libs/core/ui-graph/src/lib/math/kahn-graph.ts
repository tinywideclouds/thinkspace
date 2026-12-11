export interface KahnNodeSpec {
  id: string;
  dependsOn?: ReadonlyArray<string>;
  /** Exclusive mutex/resource keys; two nodes claiming the same key cannot share a wave */
  resourceKeys?: ReadonlyArray<string>;
  /** When true, isolates this node in its own solo execution wave */
  exclusive?: boolean;
}

export interface KahnWave<T extends KahnNodeSpec = KahnNodeSpec> {
  waveIndex: number; // 0-based execution wave
  nodes: T[];
  isExclusive: boolean;
}

export interface ResourceConflict {
  resource: string;
  nodeIds: string[];
}

export interface KahnScheduleResult<T extends KahnNodeSpec = KahnNodeSpec> {
  waves: KahnWave<T>[];
  rankById: Record<string, number>;
  hasCycle: boolean;
  resourceConflicts: ResourceConflict[];
}

export function detectSameWaveResourceConflicts(
  nodes: ReadonlyArray<KahnNodeSpec>,
): ResourceConflict[] {
  const ownersByResource = new Map<string, string[]>();
  for (const n of nodes) {
    for (const rawKey of n.resourceKeys ?? []) {
      const key = rawKey.trim();
      if (!key) continue;
      const list = ownersByResource.get(key) ?? [];
      if (!list.includes(n.id)) {
        list.push(n.id);
      }
      ownersByResource.set(key, list);
    }
  }

  const conflicts: ResourceConflict[] = [];
  for (const [resource, nodeIds] of ownersByResource.entries()) {
    if (nodeIds.length > 1) {
      conflicts.push({ resource, nodeIds });
    }
  }
  conflicts.sort((a, b) => a.resource.localeCompare(b.resource));
  return conflicts;
}

/**
 * Computes Kahn topological depths and schedules dependency-respecting parallel waves,
 * isolating `exclusive` nodes in solo waves and deferring nodes whose `resourceKeys` collide.
 */
export function scheduleKahnWaves<T extends KahnNodeSpec>(
  nodes: T[],
): KahnScheduleResult<T> {
  if (nodes.length === 0) {
    return { waves: [], rankById: {}, hasCycle: false, resourceConflicts: [] };
  }

  const byId = new Map<string, T>(nodes.map((n) => [n.id, n]));
  const inDegree = new Map<string, number>();
  const dependents = new Map<string, string[]>();

  for (const n of nodes) {
    inDegree.set(n.id, 0);
  }

  for (const n of nodes) {
    const seenDeps = new Set<string>();
    for (const rawDep of n.dependsOn ?? []) {
      const dep = rawDep.trim();
      if (!dep || seenDeps.has(dep) || !byId.has(dep)) continue;
      seenDeps.add(dep);
      inDegree.set(n.id, (inDegree.get(n.id) ?? 0) + 1);
      const list = dependents.get(dep) ?? [];
      list.push(n.id);
      dependents.set(dep, list);
    }
  }

  const rankById: Record<string, number> = {};
  const queue: string[] = [];
  for (const n of nodes) {
    if ((inDegree.get(n.id) ?? 0) === 0) {
      rankById[n.id] = 0;
      queue.push(n.id);
    }
  }

  let visited = 0;
  while (queue.length > 0) {
    const curr = queue.shift()!;
    visited++;
    const currRank = rankById[curr] ?? 0;
    for (const nextId of dependents.get(curr) ?? []) {
      rankById[nextId] = Math.max(rankById[nextId] ?? 0, currRank + 1);
      const nextDeg = (inDegree.get(nextId) ?? 1) - 1;
      inDegree.set(nextId, nextDeg);
      if (nextDeg === 0) {
        queue.push(nextId);
      }
    }
  }

  const hasCycle = visited !== nodes.length;
  const satisfied = new Set<string>();
  const scheduled = new Set<string>();
  const waves: KahnWave<T>[] = [];
  let waveIndex = 0;

  while (scheduled.size < nodes.length && waveIndex < nodes.length + 1) {
    const ready: T[] = [];
    for (const n of nodes) {
      if (scheduled.has(n.id)) continue;
      const deps = (n.dependsOn ?? []).filter((d) => byId.has(d.trim()));
      if (deps.every((d) => satisfied.has(d.trim()))) {
        ready.push(n);
      }
    }

    if (ready.length === 0) break;

    const getKeys = (n: T): string[] =>
      (n.resourceKeys ?? []).map((k) => k.trim()).filter(Boolean);

    let batch: T[] = [];
    let isExclusive = false;

    if (ready[0].exclusive) {
      batch = [ready[0]];
      isExclusive = true;
    } else {
      const claimed = new Set<string>();
      for (const n of ready) {
        if (n.exclusive) continue;
        const nKeys = getKeys(n);
        if (nKeys.length === 0) {
          if (batch.length === 0) {
            batch = [n];
          }
          break;
        }
        if (nKeys.some((k) => claimed.has(k))) continue;
        for (const k of nKeys) claimed.add(k);
        batch.push(n);
      }
    }

    if (batch.length === 0) break;

    waves.push({
      waveIndex,
      nodes: batch,
      isExclusive,
    });

    for (const n of batch) {
      scheduled.add(n.id);
      satisfied.add(n.id);
    }
    waveIndex++;
  }

  return {
    waves,
    rankById,
    hasCycle,
    resourceConflicts: detectSameWaveResourceConflicts(nodes),
  };
}