const fs = require('fs');
const path = require('path');

const DATA_DIR = path.join(__dirname, 'data');
const OUTPUT_FILE = path.join(
  __dirname,
  '../../../apps/llm/chat-app/src/app/mocks/mock-graph.json'
);

const graph = {
  events: [],
  digests: {},
  focus: { primaryFocus: ['ui'], relatedContext: ['angular'], dormantLenses: [] },
  scenarios: {},
  files: {},
  subgraphs: {},
  epics: {},
};

function parseInlineStringArray(frontmatter, key) {
  const regex = new RegExp(`^${key}:\\s*\\[(.*)\\]\\s*$`, 'm');
  const match = regex.exec(frontmatter);
  if (!match || !match[1].trim()) return [];
  return match[1]
    .split(',')
    .map((s) => s.trim().replace(/^["']|["']$/g, ''))
    .filter(Boolean);
}

function parseScalarField(frontmatter, key) {
  const regex = new RegExp(`^${key}:\\s*(.+?)\\s*$`, 'm');
  const match = regex.exec(frontmatter);
  if (!match) return '';
  return match[1].trim().replace(/^["']|["']$/g, '');
}

function toProtoDigestKind(raw) {
  const norm = String(raw || '').trim().toLowerCase();
  if (norm === 'aside' || norm === 'digest_kind_aside') {
    return 'DIGEST_KIND_ASIDE';
  }
  return 'DIGEST_KIND_MAIN';
}

function toProtoWorkPackageStatus(raw) {
  const norm = String(raw || '').trim().toLowerCase();
  switch (norm) {
    case 'running':
    case 'work_package_status_running':
      return 'WORK_PACKAGE_STATUS_RUNNING';
    case 'completed':
    case 'work_package_status_completed':
      return 'WORK_PACKAGE_STATUS_COMPLETED';
    case 'failed':
    case 'work_package_status_failed':
      return 'WORK_PACKAGE_STATUS_FAILED';
    case 'blocked':
    case 'work_package_status_blocked':
      return 'WORK_PACKAGE_STATUS_BLOCKED';
    case 'skipped':
    case 'work_package_status_skipped':
      return 'WORK_PACKAGE_STATUS_SKIPPED';
    case 'pending':
    case 'work_package_status_pending':
    default:
      return 'WORK_PACKAGE_STATUS_PENDING';
  }
}

function toProtoFanInMode(raw) {
  const norm = String(raw || '').trim().toLowerCase();
  switch (norm) {
    case 'timeline_review':
    case 'fan_in_mode_timeline_review':
      return 'FAN_IN_MODE_TIMELINE_REVIEW';
    case 'brief_receipt':
    case 'fan_in_mode_brief_receipt':
      return 'FAN_IN_MODE_BRIEF_RECEIPT';
    case 'graph_only':
    case 'fan_in_mode_graph_only':
      return 'FAN_IN_MODE_GRAPH_ONLY';
    default:
      return undefined;
  }
}

// 1. Parse JSONL Shards
const logsDir = path.join(DATA_DIR, 'logs');
if (fs.existsSync(logsDir)) {
  const shards = fs
    .readdirSync(logsDir)
    .filter((f) => f.endsWith('.jsonl'))
    .sort();
  for (const shard of shards) {
    const lines = fs.readFileSync(path.join(logsDir, shard), 'utf8').split('\n');
    for (const line of lines) {
      if (line.trim()) {
        const ev = JSON.parse(line);
        if (ev.branchId) delete ev.branchId;
        if (!ev.tombstoned) graph.events.push(ev);
      }
    }
  }
}

// 2. Parse Digests
const digestsDir = path.join(DATA_DIR, 'digests');
if (fs.existsSync(digestsDir)) {
  const mdFiles = fs.readdirSync(digestsDir).filter((f) => f.endsWith('.md'));
  for (const file of mdFiles) {
    const content = fs.readFileSync(path.join(digestsDir, file), 'utf8');
    const lines = content.split('\n');

    let isSticky = false;
    let kind = 'DIGEST_KIND_MAIN';
    let title = '';
    let tags = [];
    let summarizedEvents = [];
    let summary = content;

    if (lines[0].trim() === '---') {
      const endIdx = lines.findIndex((l, idx) => idx > 0 && l.trim() === '---');
      if (endIdx !== -1) {
        const frontmatter = lines.slice(1, endIdx).join('\n');
        isSticky = /sticky:\s*true/.test(frontmatter);
        kind = toProtoDigestKind(parseScalarField(frontmatter, 'kind'));
        title = parseScalarField(frontmatter, 'title');
        tags = parseInlineStringArray(frontmatter, 'tags');
        summarizedEvents = parseInlineStringArray(frontmatter, 'summarizes');
        summary = lines.slice(endIdx + 1).join('\n').trim();
      }
    }

    const id = file.replace('.md', '');
    graph.digests[id] = {
      id,
      kind,
      ...(title ? { title } : {}),
      summary,
      isSticky,
      tags,
      summarizedEvents,
    };
  }
}

// 3. Parse Scenarios
const scenariosDir = path.join(DATA_DIR, 'scenarios');
if (fs.existsSync(scenariosDir)) {
  const scenarioFiles = fs
    .readdirSync(scenariosDir)
    .filter((f) => f.endsWith('.json'))
    .sort();
  for (const file of scenarioFiles) {
    const scenarioName = file.replace('.json', '');
    try {
      const scenarioData = JSON.parse(fs.readFileSync(path.join(scenariosDir, file), 'utf8'));
      for (const step of scenarioData) {
        if (step.payload?.streamedGraphEvent?.event?.branchId) {
          delete step.payload.streamedGraphEvent.event.branchId;
        }
      }
      graph.scenarios[scenarioName] = scenarioData;
    } catch (e) {
      console.error(`Error parsing scenario ${file}:`, e);
    }
  }
}

// 4. Parse Full Mock Files
function collectMockFiles(baseDir, relPrefix = '') {
  const entries = fs
    .readdirSync(baseDir, { withFileTypes: true })
    .sort((a, b) => a.name.localeCompare(b.name));
  for (const entry of entries) {
    const fullPath = path.join(baseDir, entry.name);
    const slashRel = relPrefix ? `${relPrefix}/${entry.name}` : entry.name;
    if (entry.isDirectory()) {
      collectMockFiles(fullPath, slashRel);
    } else {
      try {
        const content = fs.readFileSync(fullPath, 'utf8');
        if (!relPrefix) {
          graph.files[entry.name] = content;
        } else {
          const slashIdx = slashRel.indexOf('/');
          const refName = slashRel.slice(0, slashIdx);
          const filePath = slashRel.slice(slashIdx + 1);
          graph.files[`${refName}:${filePath}`] = content;
        }
      } catch (e) {
        console.error(`Error parsing file ${slashRel}:`, e);
      }
    }
  }
}

const filesDir = path.join(DATA_DIR, 'files');
if (fs.existsSync(filesDir)) {
  collectMockFiles(filesDir);
}

// 5. Parse Subgraphs
const subgraphsDir = path.join(DATA_DIR, 'subgraphs');
if (fs.existsSync(subgraphsDir)) {
  const subgraphFiles = fs
    .readdirSync(subgraphsDir)
    .filter((f) => f.endsWith('.json'))
    .sort();
  for (const file of subgraphFiles) {
    const graphId = file.replace('.json', '');
    try {
      const nodes = JSON.parse(fs.readFileSync(path.join(subgraphsDir, file), 'utf8'));
      for (const node of nodes) {
        if (node.branchId) delete node.branchId;
      }
      graph.subgraphs[graphId] = nodes;
    } catch (e) {
      console.error(`Error parsing subgraph ${file}:`, e);
    }
  }
}

// 6. Parse Epic Blueprints
function normalizeEpicPlanJson(raw) {
  const packages = Array.isArray(raw.packages)
    ? raw.packages.map((pkg) => {
        const fanInMode = toProtoFanInMode(pkg.fanInMode ?? pkg.fan_in_mode);
        return {
          id: pkg.id || '',
          title: pkg.title || '',
          instruction: pkg.instruction || '',
          dependsOn: pkg.dependsOn ?? pkg.depends_on ?? [],
          targetFiles: pkg.targetFiles ?? pkg.target_files ?? [],
          agentCount: pkg.agentCount ?? pkg.agent_count ?? 1,
          requireGate: Boolean(pkg.requireGate ?? pkg.require_gate),
          riskReason: pkg.riskReason ?? pkg.risk_reason ?? '',
          status: toProtoWorkPackageStatus(pkg.status),
          candidateId: pkg.candidateId ?? pkg.candidate_id ?? '',
          leafNodeId: pkg.leafNodeId ?? pkg.leaf_node_id ?? '',
          failureTrace: pkg.failureTrace ?? pkg.failure_trace ?? '',
          recoveryGuidance: pkg.recoveryGuidance ?? pkg.recovery_guidance ?? '',
          attempt: pkg.attempt ?? 0,
          ...(fanInMode ? { fanInMode } : {}),
        };
      })
    : [];

  const defaultFanInMode = toProtoFanInMode(raw.defaultFanInMode ?? raw.default_fan_in_mode);

  return {
    goal: raw.goal || '',
    invariants: raw.invariants || '',
    packages,
    ...(defaultFanInMode ? { defaultFanInMode } : {}),
  };
}

function collectEpicPlans(baseDir, relPrefix = '') {
  const entries = fs
    .readdirSync(baseDir, { withFileTypes: true })
    .sort((a, b) => a.name.localeCompare(b.name));
  for (const entry of entries) {
    const fullPath = path.join(baseDir, entry.name);
    const slashRel = relPrefix ? `${relPrefix}/${entry.name}` : entry.name;
    if (entry.isDirectory()) {
      collectEpicPlans(fullPath, slashRel);
    } else if (entry.name.endsWith('.json')) {
      try {
        const rawPlan = JSON.parse(fs.readFileSync(fullPath, 'utf8'));
        const normalized = normalizeEpicPlanJson(rawPlan);
        const fullKey = slashRel.replace(/\.json$/, '');
        const shortKey = entry.name.replace(/\.json$/, '');
        graph.epics[fullKey] = normalized;
        if (!graph.epics[shortKey]) {
          graph.epics[shortKey] = normalized;
        }
      } catch (e) {
        console.error(`Error parsing epic plan ${slashRel}:`, e);
      }
    }
  }
}

const epicsDir = path.join(DATA_DIR, 'epics');
if (fs.existsSync(epicsDir)) {
  collectEpicPlans(epicsDir);
}

fs.mkdirSync(path.dirname(OUTPUT_FILE), { recursive: true });
fs.writeFileSync(OUTPUT_FILE, JSON.stringify(graph, null, 2));

console.log(
  `✅ Generated mock graph with ${graph.events.length} events, ${Object.keys(graph.digests).length} digests, ${Object.keys(graph.scenarios).length} scenarios, ${Object.keys(graph.files).length} full files, ${Object.keys(graph.subgraphs).length} subgraphs, and ${Object.keys(graph.epics).length} epic blueprints.`
);