import * as fs from 'node:fs/promises';
import * as path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  PluginContainerBuildHint,
  RunningPluginGrpcServer,
  registerPluginWithHost,
  startPluginGrpcServer,
} from '@org/llm-plugin-core-transport';
import { SharedVolumeResolver } from '@org/llm-plugin-core-workbench';
import { TypeScriptPluginDomain } from '@org/llm-plugin-domain-typescript';
import { ThinkStateRpcDispatcher } from '@org/llm-plugin-facade-plugin';
import { PluginDaemonConfig } from './cli-args';
import { loadTypeScriptConfigAsset } from './load-config-asset';

export async function createVolumeResolverIfMounted(
  workspaceRoot: string,
): Promise<SharedVolumeResolver | null> {
  const trimmed = workspaceRoot.trim();
  if (!trimmed) {
    return null;
  }
  try {
    const stat = await fs.stat(trimmed);
    if (stat.isDirectory()) {
      return new SharedVolumeResolver(trimmed);
    }
  } catch {
    // Running statelessly on host without a shared container volume
  }
  return null;
}

export async function locateLocalContainerBuildHint(): Promise<PluginContainerBuildHint | null> {
  const moduleDir = path.dirname(fileURLToPath(import.meta.url));
  const relDockerfile = 'apps/llm-plugins/typescript/src/assets/plugin.dockerfile';
  let cur = moduleDir;

  for (let depth = 0; depth < 8; depth++) {
    const nxJson = path.join(cur, 'nx.json');
    const dockerfileAbs = path.join(cur, ...relDockerfile.split('/'));
    const [hasNx, hasDf] = await Promise.all([
      fs
        .stat(nxJson)
        .then((s) => s.isFile())
        .catch(() => false),
      fs
        .stat(dockerfileAbs)
        .then((s) => s.isFile())
        .catch(() => false),
    ]);
    if (hasNx && hasDf) {
      return {
        image: 'thinkspace/typescript-plugin:latest',
        contextDir: cur,
        dockerfile: relDockerfile,
      };
    }
    const parent = path.dirname(cur);
    if (parent === cur) {
      break;
    }
    cur = parent;
  }
  return null;
}

export async function startTypeScriptPluginDaemon(
  cfg: PluginDaemonConfig,
): Promise<RunningPluginGrpcServer> {
  const defaultConfigYaml = await loadTypeScriptConfigAsset();
  const volumeResolver = await createVolumeResolverIfMounted(cfg.workspaceRoot);
  const domain = new TypeScriptPluginDomain({ defaultConfigYaml });
  const dispatcher = new ThinkStateRpcDispatcher(domain, volumeResolver);

  const server = await startPluginGrpcServer({
    port: cfg.port,
    host: cfg.host,
    handler: dispatcher,
  });

  if (cfg.autoRegister) {
    const advertiseHost =
      server.host === '0.0.0.0' || server.host === '::' ? '127.0.0.1' : server.host;
    const endpoint = `${advertiseHost}:${server.port}`;
    const containerBuild = volumeResolver ? null : await locateLocalContainerBuildHint();

    const regRes = await registerPluginWithHost({
      endpoint,
      thinkState: 'typescript',
      serverUrl: cfg.serverUrl,
      serverToken: cfg.serverToken,
      leaseFile: cfg.leaseFile,
      containerBuild,
    });

    if (regRes.registered) {
      process.stdout.write(
        `[typescript-plugin] registered with ThinkSpace host (${regRes.registerUrl}) -> [${(regRes.registeredThinkStates ?? []).join(', ')}]\n`,
      );
    } else {
      process.stderr.write(
        `[typescript-plugin] host registration skipped (${regRes.reason || 'unreachable'})\n`,
      );
    }
  }

  return server;
}