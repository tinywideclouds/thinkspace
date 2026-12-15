import {
  DescMessage,
  fromJson,
  JsonValue,
  MessageShape,
} from '@bufbuild/protobuf';
import {
  CandidateDiffResponseSchema,
  FileChangeStatus as ProtoFileChangeStatus,
  FileChangeSummary as ProtoFileChangeSummary,
  FilePreviewSchema,
  ProposalStatus as ProtoProposalStatus,
  WorkbenchStatusSchema,
  WorkbenchTreeSchema,
} from '@org/llm-core-protos';
import {
  CandidateDiffResult,
  FileChangeStatus,
  FileChangeSummary,
  WorkbenchEntry,
  WorkbenchFilePreview,
  WorkbenchProposalStatus,
  WorkbenchStatus,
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
  static parseWorkbenchStatus(raw: unknown): WorkbenchStatus {
    const proto = decodeProto(WorkbenchStatusSchema, raw);
    return {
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
    return (proto.entries || []).map((e) => ({
      path: e.path,
      name: e.name,
      isDir: Boolean(e.isDir),
      sizeBytes: Number(e.sizeBytes ?? 0),
      ...(ref ? { ref } : {}),
    }));
  }

  static parseFilePreview(raw: unknown): WorkbenchFilePreview {
    const proto = decodeProto(FilePreviewSchema, raw);
    return {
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
      candidateId: proto.candidateId || '',
      baseBranch: proto.baseBranch || 'main',
      diff: proto.diff || '',
      files: mapFileChangeSummaries(proto.files),
    };
  }
}