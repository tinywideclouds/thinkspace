import {
  create,
  DescMessage,
  fromJson,
  JsonValue,
  MessageShape,
  toJson,
} from '@bufbuild/protobuf';
import {
  CandidateDiffResponseSchema,
  FileChangeStatus as ProtoFileChangeStatus,
  FileChangeSummary as ProtoFileChangeSummary,
  FilePreviewSchema,
  PipeWorkbenchRequestSchema,
  PipeWorkbenchResponseSchema,
  ProposalStatus as ProtoProposalStatus,
  RuntimeKind as ProtoRuntimeKind,
  SourceRoot as ProtoSourceRoot,
  SourceRootListSchema,
  SourceRootSchema,
  UpdateSourceRootRequestSchema,
  WorkbenchStatusSchema,
  WorkbenchTreeSchema,
} from '@org/llm-core-protos';
import {
  CandidateDiffResult,
  CreateSourceRootInput,
  DEFAULT_SOURCE_ROOT_ID,
  FileChangeStatus,
  FileChangeSummary,
  PipeWorkbenchRequest,
  PipeWorkbenchResult,
  RelatedWorkbenchFile,
  SourceRoot,
  UpdateSourceRootInput,
  WorkbenchEntry,
  WorkbenchFilePreview,
  WorkbenchProposalStatus,
  WorkbenchRuntimeKind,
  WorkbenchStatus,
  normalizeSourceRootId,
} from '@org/llm-domain-workbench';

const PROTO_PARSE_OPTS = { ignoreUnknownFields: true } as const;

function decodeProto<Desc extends DescMessage>(
  schema: Desc,
  raw: unknown
): MessageShape<Desc> {
  const jsonVal: JsonValue =
    typeof raw === 'string'
      ? (JSON.parse(raw) as JsonValue)
      : ((raw ?? {}) as JsonValue);
  return fromJson(schema, jsonVal, PROTO_PARSE_OPTS);
}

function mapWorkbenchRuntimeFromProto(
  runtime: ProtoRuntimeKind
): WorkbenchRuntimeKind | undefined {
  switch (runtime) {
    case ProtoRuntimeKind.LOCAL:
      return 'local';
    case ProtoRuntimeKind.CONTAINER:
      return 'container';
    case ProtoRuntimeKind.UNSPECIFIED:
    default:
      return undefined;
  }
}

function mapWorkbenchRuntimeToProto(
  runtime: WorkbenchRuntimeKind | undefined
): ProtoRuntimeKind {
  switch (runtime) {
    case 'local':
      return ProtoRuntimeKind.LOCAL;
    case 'container':
      return ProtoRuntimeKind.CONTAINER;
    default:
      return ProtoRuntimeKind.UNSPECIFIED;
  }
}

function mapProtoSourceRoot(proto: ProtoSourceRoot): SourceRoot {
  const id = normalizeSourceRootId(proto.id);
  const runtime = mapWorkbenchRuntimeFromProto(proto.runtime);
  return {
    id,
    name: (proto.name || '').trim() || id,
    ...(runtime ? { runtime } : {}),
    ...(proto.repoUrl ? { repoUrl: proto.repoUrl } : {}),
    ...(proto.defaultBranch ? { defaultBranch: proto.defaultBranch } : {}),
    thinkStates: proto.thinkStates ? [...proto.thinkStates] : [],
  };
}

export function mapFileChangeStatusFromProto(
  status: ProtoFileChangeStatus
): FileChangeStatus {
  switch (status) {
    case ProtoFileChangeStatus.ADDED:
      return 'added';
    case ProtoFileChangeStatus.DELETED:
      return 'deleted';
    case ProtoFileChangeStatus.RENAMED:
      return 'renamed';
    case ProtoFileChangeStatus.MODIFIED:
    case ProtoFileChangeStatus.UNSPECIFIED:
    default:
      return 'modified';
  }
}

export function mapProposalStatusFromProto(
  status: ProtoProposalStatus
): WorkbenchProposalStatus {
  switch (status) {
    case ProtoProposalStatus.ACCEPTED:
      return 'accepted';
    case ProtoProposalStatus.REJECTED:
      return 'rejected';
    case ProtoProposalStatus.IN_FLIGHT:
      return 'in_flight';
    case ProtoProposalStatus.ARCHIVED:
    case ProtoProposalStatus.UNSPECIFIED:
    default:
      return 'archived';
  }
}

export function mapFileChangeSummaries(
  files: ProtoFileChangeSummary[] | undefined
): FileChangeSummary[] {
  if (!files || files.length === 0) {
    return [];
  }
  return files.map((f) => ({
    path: f.path,
    oldPath: f.oldPath || undefined,
    status: mapFileChangeStatusFromProto(f.status),
    additions: f.additions ?? 0,
    deletions: f.deletions ?? 0,
  }));
}

export class WorkbenchRestFacade {
  static parseSourceRootList(raw: unknown): SourceRoot[] {
    const proto = decodeProto(SourceRootListSchema, raw);
    const mapped = (proto.roots || []).map(mapProtoSourceRoot);
    return mapped.length > 0
      ? mapped
      : [{ id: DEFAULT_SOURCE_ROOT_ID, name: DEFAULT_SOURCE_ROOT_ID, thinkStates: [] }];
  }

  static parseSourceRoot(raw: unknown): SourceRoot {
    return mapProtoSourceRoot(decodeProto(SourceRootSchema, raw));
  }

  static buildCreateSourceRootBody(input: CreateSourceRootInput): JsonValue {
    const id = normalizeSourceRootId(input.id);
    const msg = create(SourceRootSchema, {
      id,
      name: (input.name || '').trim() || id,
      runtime: mapWorkbenchRuntimeToProto(input.runtime),
      ...(input.repoUrl?.trim() ? { repoUrl: input.repoUrl.trim() } : {}),
      ...(input.defaultBranch?.trim()
        ? { defaultBranch: input.defaultBranch.trim() }
        : {}),
      ...(input.thinkStates && input.thinkStates.length > 0
        ? { thinkStates: input.thinkStates.map((s) => s.trim()).filter(Boolean) }
        : {}),
    });
    return toJson(SourceRootSchema, msg);
  }

  static buildUpdateSourceRootBody(input: UpdateSourceRootInput): JsonValue {
    const msg = create(UpdateSourceRootRequestSchema, {
      ...(input.name !== undefined ? { name: input.name.trim() } : {}),
      runtime: mapWorkbenchRuntimeToProto(input.runtime),
      ...(input.defaultBranch !== undefined
        ? { defaultBranch: input.defaultBranch.trim() }
        : {}),
      ...(input.thinkStates
        ? { thinkStates: input.thinkStates.map((s) => s.trim()).filter(Boolean) }
        : {}),
      replaceThinkStates: Boolean(input.replaceThinkStates),
    });
    return toJson(UpdateSourceRootRequestSchema, msg);
  }

  static parseWorkbenchStatus(raw: unknown): WorkbenchStatus {
    const proto = decodeProto(WorkbenchStatusSchema, raw);
    return {
      ...(proto.sourceRoot ? { sourceRoot: proto.sourceRoot } : {}),
      baseBranch: proto.baseBranch || 'main',
      currentRef: proto.currentRef || proto.baseBranch || 'main',
      isPreview: Boolean(proto.isPreview),
      previewCandidateId: proto.previewCandidateId || '',
      branches: proto.branches ? [...proto.branches] : [],
      activeCandidates: proto.activeCandidates ? [...proto.activeCandidates] : [],
      proposals: (proto.proposals || []).map((p) => ({
        candidateId: p.candidateId,
        status: mapProposalStatusFromProto(p.status),
        commitSha: p.commitSha,
        message: p.message,
      })),
      heads: proto.heads ? { ...proto.heads } : {},
    };
  }

  static parseWorkbenchTree(raw: unknown): WorkbenchEntry[] {
    const proto = decodeProto(WorkbenchTreeSchema, raw);
    const ref = proto.ref || undefined;
    const sourceRoot = proto.sourceRoot || undefined;
    return (proto.entries || []).map((e) => ({
      path: e.path,
      name: e.name,
      isDir: Boolean(e.isDir),
      sizeBytes: Number(e.sizeBytes ?? 0),
      ...(ref ? { ref } : {}),
      ...(sourceRoot ? { sourceRoot } : {}),
    }));
  }

  static parseFilePreview(raw: unknown): WorkbenchFilePreview {
    const proto = decodeProto(FilePreviewSchema, raw);
    return {
      ...(proto.sourceRoot ? { sourceRoot: proto.sourceRoot } : {}),
      path: proto.path || '',
      ref: proto.ref || '',
      content: proto.content || '',
      sizeBytes: Number(proto.sizeBytes ?? 0),
      truncated: Boolean(proto.truncated),
      isBinary: Boolean(proto.isBinary),
      language: proto.language || '',
    };
  }

  static parseCandidateDiff(raw: unknown): CandidateDiffResult {
    const proto = decodeProto(CandidateDiffResponseSchema, raw);
    return {
      ...(proto.sourceRoot ? { sourceRoot: proto.sourceRoot } : {}),
      candidateId: proto.candidateId || '',
      baseBranch: proto.baseBranch || 'main',
      diff: proto.diff || '',
      files: mapFileChangeSummaries(proto.files),
    };
  }

  static buildPipeWorkbenchBody(request: PipeWorkbenchRequest): JsonValue {
    const msg = create(PipeWorkbenchRequestSchema, {
      uri: request.uri.trim(),
      ...(request.command?.trim() ? { command: request.command.trim() } : {}),
      ...(request.sourceRoot?.trim() ? { sourceRoot: request.sourceRoot.trim() } : {}),
      ...(request.path?.trim() ? { path: request.path.trim() } : {}),
      ...(request.chatId?.trim() ? { chatId: request.chatId.trim() } : {}),
      ...(request.recordTurn !== undefined ? { recordTurn: request.recordTurn } : {}),
      ...(request.retryEventId?.trim()
        ? { retryEventId: request.retryEventId.trim() }
        : {}),
    });
    return toJson(PipeWorkbenchRequestSchema, msg);
  }

  static parsePipeWorkbenchResponse(raw: unknown): PipeWorkbenchResult {
    const proto = decodeProto(PipeWorkbenchResponseSchema, raw);
    const sourceRoot = normalizeSourceRootId(proto.sourceRoot || DEFAULT_SOURCE_ROOT_ID);
    const relatedLocal: RelatedWorkbenchFile[] = (proto.relatedLocal || [])
      .filter((r) => Boolean(r && r.path))
      .map((r) => {
        const cleanRelPath = r.path.startsWith(`${sourceRoot}/`)
          ? r.path.slice(sourceRoot.length + 1)
          : r.path;
        return {
          path: r.path,
          uri: `fs://${sourceRoot}/${cleanRelPath}`,
          title: r.title || '',
          relation: r.relation || 'outbound_link',
          ...(r.tokens ? { tokens: r.tokens } : {}),
          ...(r.headings && r.headings.length > 0 ? { headings: [...r.headings] } : {}),
          score: 0,
        };
      });

    return {
      spaceId: proto.spaceId || '',
      sourceRoot,
      path: proto.path || '',
      fsUri: proto.fsUri || '',
      sourceUri: proto.sourceUri || '',
      sourceUrl: proto.sourceUrl || '',
      title: proto.title || '',
      ...(proto.revisionId ? { revisionId: proto.revisionId } : {}),
      accessedAt: proto.accessedAt || '',
      contentSha256: proto.contentSha256 || '',
      ...(proto.commitSha ? { commitSha: proto.commitSha } : {}),
      tokenCount: proto.tokenCount ?? 0,
      ...(proto.truncated ? { truncated: true } : {}),
      outboundLinks: proto.outboundLinks ?? 0,
      relatedLocal,
      ...(proto.promptEventId ? { promptEventId: proto.promptEventId } : {}),
      ...(proto.turnEventId ? { turnEventId: proto.turnEventId } : {}),
    };
  }
}