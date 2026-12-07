export interface KahnNodeSpec {
  id: string;
  dependsOn?: string[];
  targetFiles?: string[];
  agentCount?: number;
}

export interface KahnWave<T extends KahnNodeSpec = KahnNodeSpec> {
  waveIndex: number; // 0-based execution wave
  nodes: T[];
  isCompetitive: boolean;
}

export interface KahnScheduleResult<T extends KahnNodeSpec = KahnNodeSpec> {
  waves: KahnWave<T>[];
  rankById: Record<string, number>;
  hasCycle: boolean;
  fileConflicts: { file: string; nodeIds: string[] }[];
}

export function normalizeGraphFilePath(raw: string): string {
  const slash = raw
    .trim()
    .replace(/\\/g, '/')
    .replace(/^\.\//, '')
    .replace(/\/+/g, '/');
  return slash === '.' ? '' : slash;
}

export function detectSameWaveFileConflicts(
  nodes: KahnNodeSpec[],
): { file: string; nodeIds: string[] }[] {
  const ownersByFile = new Map<string, string[]>();
  for (const n of nodes) {
    for (const rawPath of n.targetFiles ?? []) {
      const norm = normalizeGraphFilePath(rawPath);
      if (!norm) continue;
      const list = ownersByFile.get(norm) ?? [];
      if (!list.includes(n.id)) {
        list.push(n.id);
      }
      ownersByFile.set(norm, list);
    }
  }

  const conflicts: { file: string; nodeIds: string[] }[] = [];
  for (const [file, nodeIds] of ownersByFile.entries()) {
    if (nodeIds.length > 1) {
      conflicts.push({ file, nodeIds });
    }
  }
  conflicts.sort((a, b) => a.file.localeCompare(b.file));
  return conflicts;
}

/**
 * Computes Kahn topological depths and simulates constrained wave batches matching
 * EpicGraphPlan.NextReadyBatch (isolating multi-agent packages and enforcing disjoint target_files).
 */
export function scheduleKahnWaves<T extends KahnNodeSpec>(
  nodes: T[],
): KahnScheduleResult<T> {
  if (nodes.length === 0) {
    return { waves: [], rankById: {}, hasCycle: false, fileConflicts: [] };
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

    const agents = (n: T) => n.agentCount ?? 1;
    const files = (n: T) =>
      (n.targetFiles ?? []).map(normalizeGraphFilePath).filter(Boolean);

    let batch: T[] = [];
    let isCompetitive = false;

    if (agents(ready[0]) > 1) {
      batch = [ready[0]];
      isCompetitive = true;
    } else {
      const claimed = new Set<string>();
      for (const n of ready) {
        if (agents(n) > 1) continue;
        const nFiles = files(n);
        if (nFiles.length === 0) {
          if (batch.length === 0) {
            batch = [n];
          }
          break;
        }
        if (nFiles.some((f) => claimed.has(f))) continue;
        for (const f of nFiles) claimed.add(f);
        batch.push(n);
      }
    }

    if (batch.length === 0) break;

    waves.push({
      waveIndex,
      nodes: batch,
      isCompetitive,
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
    fileConflicts: detectSameWaveFileConflicts(nodes),
  };
}
