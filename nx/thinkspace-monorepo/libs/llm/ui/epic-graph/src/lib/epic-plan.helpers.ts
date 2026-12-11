import { EpicGraphPlan, FanInMode, WorkPackage } from '@org/llm-core-facade';
import { normalizeRelativePath } from '@org/core-file-utils';
import { EpicFileOverlapNotice } from './epic-graph.models';

export function cloneWorkPackage(pkg: WorkPackage): WorkPackage {
  return {
    ...pkg,
    dependsOn: [...(pkg.dependsOn ?? [])],
    targetFiles: [...(pkg.targetFiles ?? [])],
  };
}

export function cloneEpicPlan(plan: EpicGraphPlan): EpicGraphPlan {
  return {
    goal: plan.goal,
    invariants: plan.invariants,
    packages: (plan.packages ?? []).map(cloneWorkPackage),
    defaultFanInMode: plan.defaultFanInMode,
    phaseFanInModes: plan.phaseFanInModes ? { ...plan.phaseFanInModes } : undefined,
  };
}

export function updateWorkPackageInPlan(
  plan: EpicGraphPlan,
  updated: WorkPackage
): EpicGraphPlan {
  return {
    ...cloneEpicPlan(plan),
    packages: plan.packages.map((pkg) =>
      pkg.id === updated.id ? cloneWorkPackage(updated) : cloneWorkPackage(pkg)
    ),
  };
}

export function setPhaseFanInModeInPlan(
  plan: EpicGraphPlan,
  waveIndex: number,
  mode: FanInMode
): EpicGraphPlan {
  const nextModes = { ...(plan.phaseFanInModes ?? {}) };
  nextModes[waveIndex] = mode;
  return {
    ...cloneEpicPlan(plan),
    phaseFanInModes: nextModes,
  };
}

export function getWaveFanInMode(plan: EpicGraphPlan, waveIndex: number): FanInMode {
  return (
    plan.phaseFanInModes?.[waveIndex] ??
    plan.defaultFanInMode ??
    'timeline_review'
  );
}

/**
 * Detects independent packages (neither depends transitively on the other) that touch
 * the same target file, explaining why Kahn wave scheduling serialized them across waves.
 */
export function detectIndependentFileOverlaps(
  packages: WorkPackage[]
): EpicFileOverlapNotice[] {
  const byId = new Map(packages.map((p) => [p.id, p]));
  const ancestorsCache = new Map<string, Set<string>>();

  const getAncestors = (id: string, visiting = new Set<string>()): Set<string> => {
    const cached = ancestorsCache.get(id);
    if (cached) return cached;
    if (visiting.has(id)) return new Set();

    visiting.add(id);
    const result = new Set<string>();
    const pkg = byId.get(id);
    for (const rawDep of pkg?.dependsOn ?? []) {
      const dep = rawDep.trim();
      if (!byId.has(dep)) continue;
      result.add(dep);
      for (const trans of getAncestors(dep, visiting)) {
        result.add(trans);
      }
    }
    visiting.delete(id);
    ancestorsCache.set(id, result);
    return result;
  };

  const ownersByFile = new Map<string, string[]>();
  for (const pkg of packages) {
    for (const rawFile of pkg.targetFiles ?? []) {
      const norm = normalizeRelativePath(rawFile);
      if (!norm) continue;
      const owners = ownersByFile.get(norm) ?? [];
      if (!owners.includes(pkg.id)) {
        owners.push(pkg.id);
      }
      ownersByFile.set(norm, owners);
    }
  }

  const overlaps: EpicFileOverlapNotice[] = [];
  for (const [file, owners] of ownersByFile.entries()) {
    if (owners.length < 2) continue;
    let hasConcurrentPair = false;
    for (let i = 0; i < owners.length && !hasConcurrentPair; i++) {
      for (let j = i + 1; j < owners.length; j++) {
        const a = owners[i];
        const b = owners[j];
        if (!getAncestors(a).has(b) && !getAncestors(b).has(a)) {
          hasConcurrentPair = true;
          break;
        }
      }
    }
    if (hasConcurrentPair) {
      overlaps.push({ file, packageIds: owners });
    }
  }

  overlaps.sort((a, b) => a.file.localeCompare(b.file));
  return overlaps;
}