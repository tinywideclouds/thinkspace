import * as fs from 'node:fs/promises';
import {
  RunningPluginGrpcServer,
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

export async function startTypeScriptPluginDaemon(
  cfg: PluginDaemonConfig,
): Promise<RunningPluginGrpcServer> {
  const defaultConfigYaml = await loadTypeScriptConfigAsset();
  const volumeResolver = await createVolumeResolverIfMounted(cfg.workspaceRoot);
  const domain = new TypeScriptPluginDomain({ defaultConfigYaml });
  const dispatcher = new ThinkStateRpcDispatcher(domain, volumeResolver);

  return startPluginGrpcServer({
    port: cfg.port,
    host: cfg.host,
    handler: dispatcher,
  });
}