import * as http2 from 'node:http2';
import { AddressInfo } from 'node:net';
import { Code, ConnectError, ConnectRouter } from '@connectrpc/connect';
import { connectNodeAdapter } from '@connectrpc/connect-node';
import {
  ApplyPatchRequest,
  CheckRequirementsRequest,
  DecodeDocumentRequest,
  EnrichBundleRequest,
  ExtractPublicSurfaceRequest,
  FileMutation,
  FileSnapshot,
  GenerateMapbookRequest,
  GetCapabilitiesRequest,
  InitializeRequest,
  PluginCapabilities,
  ProjectCandidateRequest,
  RequirementCheckResult,
  ThinkStatePluginService,
  VerifyRequest,
} from '@org/llm-plugin-core-protos';

export const MAX_PLUGIN_GRPC_MESSAGE_BYTES = 64 * 1024 * 1024;

export interface ThinkStateServiceHandler {
  getCapabilities(
    thinkState: string,
    options: Record<string, string>,
  ): PluginCapabilities | Promise<PluginCapabilities>;
  initialize(
    req: InitializeRequest,
  ): Promise<{ directoriesToCreate: string[]; filesToWrite: FileMutation[] }>;
  generateMapbook(req: GenerateMapbookRequest): Promise<Record<string, string>>;
  enrichBundle(
    req: EnrichBundleRequest,
  ): Promise<{ requestedPaths: string[]; addedWorkbench: FileSnapshot[] }>;
  decodeDocument(
    req: DecodeDocumentRequest,
  ): Promise<{ virtualText: string; transformed: boolean }>;
  applyPatch(req: ApplyPatchRequest): Promise<{ mutations: FileMutation[] }>;
  projectCandidate(req: ProjectCandidateRequest): Promise<string>;
  extractPublicSurface(req: ExtractPublicSurfaceRequest): Promise<string>;
  verify(
    req: VerifyRequest,
    signal?: AbortSignal,
  ): Promise<{ passed: boolean; trace: string; hasSharedVolume: boolean }>;
  checkRequirements?(
    req: CheckRequirementsRequest,
    signal?: AbortSignal,
  ): Promise<{ results: RequirementCheckResult[]; supported: boolean }>;
}

function toConnectError(err: unknown, fallbackCode = Code.Internal): ConnectError {
  if (err instanceof ConnectError) {
    return err;
  }
  const msg = err instanceof Error ? err.message : String(err);
  if (/not found/i.test(msg)) {
    return new ConnectError(msg, Code.NotFound);
  }
  return new ConnectError(msg, fallbackCode);
}

export function registerThinkStateRoutes(
  router: ConnectRouter,
  handler: ThinkStateServiceHandler,
): void {
  router.service(ThinkStatePluginService, {
    async getCapabilities(req: GetCapabilitiesRequest) {
      const capabilities = await handler.getCapabilities(req.thinkState, req.options);
      return { capabilities };
    },

    async initialize(req: InitializeRequest) {
      try {
        return await handler.initialize(req);
      } catch (err) {
        throw toConnectError(err, Code.Internal);
      }
    },

    async generateMapbook(req: GenerateMapbookRequest) {
      try {
        const layers = await handler.generateMapbook(req);
        return { layers };
      } catch (err) {
        throw toConnectError(err, Code.Internal);
      }
    },

    async enrichBundle(req: EnrichBundleRequest) {
      try {
        return await handler.enrichBundle(req);
      } catch (err) {
        throw toConnectError(err, Code.Internal);
      }
    },

    async decodeDocument(req: DecodeDocumentRequest) {
      try {
        return await handler.decodeDocument(req);
      } catch (err) {
        throw toConnectError(err, Code.InvalidArgument);
      }
    },

    async applyPatch(req: ApplyPatchRequest) {
      try {
        return await handler.applyPatch(req);
      } catch (err) {
        throw toConnectError(err, Code.InvalidArgument);
      }
    },

    async projectCandidate(req: ProjectCandidateRequest) {
      try {
        const projection = await handler.projectCandidate(req);
        return { projection };
      } catch (err) {
        throw toConnectError(err, Code.Internal);
      }
    },

    async extractPublicSurface(req: ExtractPublicSurfaceRequest) {
      try {
        const publicSurface = await handler.extractPublicSurface(req);
        return { publicSurface };
      } catch (err) {
        throw toConnectError(err, Code.Internal);
      }
    },

    async verify(req: VerifyRequest, ctx) {
      let res: { passed: boolean; trace: string; hasSharedVolume: boolean };
      try {
        res = await handler.verify(req, ctx.signal);
      } catch (err) {
        throw toConnectError(err, Code.Internal);
      }
      if (!res.hasSharedVolume) {
        // Signals Go's ThinkStateClient to run CIVerifier over WorkbenchClient!
        throw new ConnectError(
          'ThinkState plugin has no attached shared /workspace volume for Verify',
          Code.FailedPrecondition,
        );
      }
      return { passed: res.passed, trace: res.trace };
    },

    async checkRequirements(req: CheckRequirementsRequest, ctx) {
      if (!handler.checkRequirements) {
        throw new ConnectError(
          'ThinkState plugin does not implement CheckRequirements',
          Code.Unimplemented,
        );
      }
      let res: { results: RequirementCheckResult[]; supported: boolean };
      try {
        res = await handler.checkRequirements(req, ctx.signal);
      } catch (err) {
        throw toConnectError(err, Code.Internal);
      }
      if (!res.supported) {
        throw new ConnectError(
          'ThinkState plugin does not implement CheckRequirements',
          Code.Unimplemented,
        );
      }
      return { results: res.results };
    },
  });
}

export interface RunningPluginGrpcServer {
  readonly port: number;
  readonly host: string;
  close(): Promise<void>;
}

export async function startPluginGrpcServer(opts: {
  port: number;
  host?: string;
  handler: ThinkStateServiceHandler;
}): Promise<RunningPluginGrpcServer> {
  const host = opts.host ?? '0.0.0.0';
  const requestHandler = connectNodeAdapter({
    routes: (router) => registerThinkStateRoutes(router, opts.handler),
    readMaxBytes: MAX_PLUGIN_GRPC_MESSAGE_BYTES,
    writeMaxBytes: MAX_PLUGIN_GRPC_MESSAGE_BYTES,
  });

  const server = http2.createServer(requestHandler);
  const sessions = new Set<http2.ServerHttp2Session>();

  server.on('session', (session) => {
    sessions.add(session);
    session.once('close', () => {
      sessions.delete(session);
    });
  });

  await new Promise<void>((resolve, reject) => {
    server.once('error', reject);
    server.listen(opts.port, host, () => {
      server.off('error', reject);
      resolve();
    });
  });

  const addr = server.address() as AddressInfo;
  return {
    port: addr.port,
    host,
    close: () =>
      new Promise<void>((resolve, reject) => {
        for (const session of sessions) {
          if (!session.closed && !session.destroyed) {
            session.close(() => {
              if (!session.destroyed) {
                session.destroy();
              }
            });
          }
        }
        server.close((err) => (err ? reject(err) : resolve()));
      }),
  };
}