import {
  RunningPluginGrpcServer,
  startPluginGrpcServer,
} from '@org/llm-plugin-core-transport';
import { SharedVolumeResolver } from '@org/llm-plugin-core-workbench';
import { TypeScriptPluginDomain } from '@org/llm-plugin-domain-typescript';
import { ThinkStateRpcDispatcher } from '@org/llm-plugin-facade-plugin';
import { PluginDaemonConfig } from './cli-args';

export async function startTypeScriptPluginDaemon(
  config: PluginDaemonConfig,
): Promise<RunningPluginGrpcServer> {
  const domain = new TypeScriptPluginDomain();
  const volumeResolver = config.workspaceRoot
    ? new SharedVolumeResolver(config.workspaceRoot)
    : null;
  const dispatcher = new ThinkStateRpcDispatcher(domain, volumeResolver);

  return startPluginGrpcServer({
    port: config.port,
    host: config.host,
    handler: dispatcher,
  });
}