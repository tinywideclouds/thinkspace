import { EpicGraphPlan, WorkPackage } from '@org/llm-core-facade';
import {
  DagEdge,
  RectBounds,
  WaveLaneColumn,
  buildConnectorPath,
  computeBounds,
  normalizeGraphFilePath,
  scheduleKahnWaves,
} from '@org/llm-ui-graph';

export const EPIC_NODE_WIDTH = 292;
export const EPIC_NODE_HEIGHT = 140;
export const EPIC_LANE_PADDING_X = 28;
export const EPIC_LANE_WIDTH = EPIC_NODE_WIDTH + EPIC_LANE_PADDING_X * 2;
export const EPIC_HEADER_OFFSET_Y = 68;
export const EPIC_NODE_GAP_Y = 28;

export interface PositionedWorkPackageNode {
  id: string;
  waveIndex: number;
  x: number;
  y: number;
  width: number;
  height: number;
  data: WorkPackage;
}

export interface EpicFileOverlapNotice {
  file: string;
  packageIds: string[];
}

export interface EpicWaveLayoutResult {
  nodes: PositionedWorkPackageNode[];
  edges: DagEdge[];
  lanes: WaveLaneColumn[];
  bounds: RectBounds | null;
  hasCycle: boolean;
  unscheduledPackageIds: string[];
  fileOverlaps: EpicFileOverlapNotice[];
}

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
  };
}

export function updateWorkPackageInPlan(
  plan: EpicGraphPlan,
  updated: WorkPackage
): EpicGraphPlan {
  return {
    ...plan,
    packages: plan.packages.map((pkg) =>
      pkg.id === updated.id ? cloneWorkPackage(updated) : cloneWorkPackage(pkg)
    ),
  };
}

/**
 * Detects independent packages (neither depends transitively on the other) that touch
 * the same target file—explaining why Kahn wave scheduling serialized them across waves.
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
      const norm = normalizeGraphFilePath(rawFile);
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

/**
 * Projects an EpicGraphPlan onto Left-to-Right Kahn Wave swimlanes matching Go's
 * EpicGraphPlan.NextReadyBatch scheduling rules.
 */
export function buildEpicWaveLayout(plan: EpicGraphPlan | null | undefined): EpicWaveLayoutResult {
  const packages = plan?.packages ?? [];
  if (packages.length === 0) {
    return {
      nodes: [],
      edges: [],
      lanes: [],
      bounds: null,
      hasCycle: false,
      unscheduledPackageIds: [],
      fileOverlaps: [],
    };
  }

  const schedule = scheduleKahnWaves(
    packages.map((pkg) => ({
      id: pkg.id,
      dependsOn: pkg.dependsOn,
      targetFiles: pkg.targetFiles,
      agentCount: pkg.agentCount,
      pkg,
    }))
  );

  const scheduledIds = new Set<string>();
  for (const wave of schedule.waves) {
    for (const n of wave.nodes) {
      scheduledIds.add(n.id);
    }
  }

  const unscheduled = packages.filter((p) => !scheduledIds.has(p.id));
  const allWaveGroups = schedule.waves.map((w) => ({
    waveIndex: w.waveIndex,
    isCompetitive: w.isCompetitive,
    packages: w.nodes.map((n) => n.pkg),
  }));

  if (unscheduled.length > 0) {
    allWaveGroups.push({
      waveIndex: allWaveGroups.length,
      isCompetitive: false,
      packages: unscheduled,
    });
  }

  const maxColumnCount = Math.max(1, ...allWaveGroups.map((g) => g.packages.length));
  const maxColumnHeight =
    maxColumnCount * EPIC_NODE_HEIGHT + Math.max(0, maxColumnCount - 1) * EPIC_NODE_GAP_Y;

  const nodes: PositionedWorkPackageNode[] = [];
  const lanes: WaveLaneColumn[] = [];

  for (const group of allWaveGroups) {
    const colX = group.waveIndex * EPIC_LANE_WIDTH;
    const isCyclicFallback =
      unscheduled.length > 0 && group.waveIndex === allWaveGroups.length - 1;

    const allCompleted =
      group.packages.length > 0 &&
      group.packages.every((p) => p.status === 'completed' || p.status === 'skipped');
    const anyRunning = group.packages.some((p) => p.status === 'running');
    const anyGate = group.packages.some((p) => p.requireGate);

    let badge: string | undefined;
    let accent: WaveLaneColumn['accent'] = 'default';

    if (isCyclicFallback) {
      badge = 'CYCLE';
      accent = 'amber';
    } else if (allCompleted) {
      badge = 'MERGED';
      accent = 'emerald';
    } else if (anyRunning) {
      badge = 'ACTIVE';
      accent = 'indigo';
    } else if (group.isCompetitive && group.packages[0]) {
      badge = `${group.packages[0].agentCount} AGENTS`;
      accent = 'indigo';
    } else if (anyGate) {
      badge = 'GATE';
      accent = 'amber';
    } else if (group.packages.length > 1) {
      badge = `${group.packages.length} PARALLEL`;
      accent = 'indigo';
    }

    lanes.push({
      key: `wave-${group.waveIndex}`,
      title: isCyclicFallback ? 'Unscheduled (Cycle)' : `Phase ${group.waveIndex + 1}`,
      subtitle:
        group.packages.length === 1
          ? '1 work package'
          : `${group.packages.length} parallel packages`,
      x: colX,
      width: EPIC_LANE_WIDTH,
      badge,
      accent,
    });

    const colContentHeight =
      group.packages.length * EPIC_NODE_HEIGHT +
      Math.max(0, group.packages.length - 1) * EPIC_NODE_GAP_Y;
    const verticalOffset =
      EPIC_HEADER_OFFSET_Y + Math.max(0, (maxColumnHeight - colContentHeight) / 2);

    group.packages.forEach((pkg, rowIdx) => {
      nodes.push({
        id: pkg.id,
        waveIndex: group.waveIndex,
        x: colX + EPIC_LANE_PADDING_X,
        y: verticalOffset + rowIdx * (EPIC_NODE_HEIGHT + EPIC_NODE_GAP_Y),
        width: EPIC_NODE_WIDTH,
        height: EPIC_NODE_HEIGHT,
        data: pkg,
      });
    });
  }

  const nodeById = new Map(nodes.map((n) => [n.id, n]));
  const edges: DagEdge[] = [];

  for (const node of nodes) {
    for (const rawDep of node.data.dependsOn ?? []) {
      const parent = nodeById.get(rawDep.trim());
      if (parent) {
        edges.push({
          id: `${parent.id}->${node.id}`,
          sourceId: parent.id,
          targetId: node.id,
          pathData: buildConnectorPath(parent, node, 'LR'),
        });
      }
    }
  }

  const rectList: RectBounds[] = [
    ...nodes.map((n) => ({ x: n.x, y: n.y, width: n.width, height: n.height })),
    ...lanes.map((l) => ({
      x: l.x,
      y: 0,
      width: l.width,
      height: EPIC_HEADER_OFFSET_Y + maxColumnHeight + 32,
    })),
  ];

  return {
    nodes,
    edges,
    lanes,
    bounds: computeBounds(rectList),
    hasCycle: schedule.hasCycle,
    unscheduledPackageIds: unscheduled.map((p) => p.id),
    fileOverlaps: detectIndependentFileOverlaps(packages),
  };
}