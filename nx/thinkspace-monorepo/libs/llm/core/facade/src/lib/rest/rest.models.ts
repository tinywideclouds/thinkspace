import { FileChangeSummary } from '../graph/graph.models';

export interface WorkbenchEntry {
  path: string;
  name: string;
  isDir: boolean;
  sizeBytes?: number;
  ref?: string;
}

export interface WorkbenchProposal {
  candidateId: string;
  status: string;
  commitSha: string;
  message: string;
}

export interface WorkbenchStatus {
  baseBranch: string;
  currentRef: string;
  isPreview: boolean;
  previewCandidateId: string;
  branches: string[];
  activeCandidates: string[];
  proposals?: WorkbenchProposal[];
  heads?: Record<string, string>;
}

export interface WorkbenchFilePreview {
  path: string;
  ref: string;
  content: string;
  sizeBytes: number;
  truncated: boolean;
  isBinary: boolean;
  language: string;
}

export interface CandidateDiffResult {
  candidateId: string;
  baseBranch: string;
  diff: string;
  files: FileChangeSummary[];
}

export interface RecipeTrajectoryEvent {
  id?: string;
  role: string;
  content: string;
}

export interface RecipeWorkbenchItem {
  path: string;
  content: string;
  tokenCount: number;
}

export interface RecipeMapbookLayer {
  layer: string;
  content: string;
}

export interface CompiledThinkBundle {
  persona: string;
  formattingConstraints: string;
  mapbookLayers: RecipeMapbookLayer[];
  longTermMemory: string[];
  workingMemory: RecipeTrajectoryEvent[];
  catalyst: RecipeTrajectoryEvent;
  workbench: RecipeWorkbenchItem[];
  activeTags: string[];
}

export interface RecipeTokenSummary {
  rulesTokens: number;
  mapbookTokens: number;
  longTermTokens: number;
  workingMemTokens: number;
  catalystTokens: number;
  workbenchTokens: number;
  totalTokens: number;
}

export interface ContextRecipeMeta {
  id: string;
  targetNodeId: string;
  catalystNodeId?: string;
  subGraphName: string;
  role: string;
  model: string;
  thinkState: string;
  configScope?: string;
  configBlobSha?: string;
  iteration: number;
  createdAt: string;
  workbenchHeads: Record<string, string>;
  primaryFocus: string[];
  relatedContext: string[];
  dormantLenses: string[];
  droppedNodeIds: string[];
  droppedFilePaths: string[];
  tokenSummary: RecipeTokenSummary;
}

export interface FileContextDelta {
  path: string;
  status: 'added' | 'removed' | 'modified' | string;
  oldTokens: number;
  newTokens: number;
}

export interface ContextRecipeDelta {
  identical: boolean;
  configChanged: boolean;
  oldConfigScope?: string;
  newConfigScope?: string;
  personaChanged: boolean;
  formattingChanged: boolean;
  changedMapbookLayers: string[];
  addedLongTermCount: number;
  removedLongTermCount: number;
  workingMemoryOldCount: number;
  workingMemoryNewCount: number;
  workingMemoryChanged: boolean;
  catalystChanged: boolean;
  fileDeltas: FileContextDelta[];
  tokenDelta: number;
}

export interface ContextRecipeComparison {
  mode: 'compare' | 'sent' | string;
  recipe: ContextRecipeMeta;
  asSent: CompiledThinkBundle;
  asNow?: CompiledThinkBundle;
  currentConfigScope?: string;
  currentConfigSha?: string;
  delta?: ContextRecipeDelta;
}