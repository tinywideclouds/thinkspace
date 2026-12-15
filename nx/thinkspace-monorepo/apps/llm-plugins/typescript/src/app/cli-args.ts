export interface PluginDaemonConfig {
  port: number;
  host: string;
  workspaceRoot: string;
}

export function parsePluginCliArgs(
  argv: readonly string[],
  env: Record<string, string | undefined> = process.env,
): PluginDaemonConfig {
  let port = Number.parseInt(env['PORT'] || '50052', 10);
  if (!Number.isFinite(port) || port < 0) {
    port = 50052;
  }
  let host = env['HOST'] || '0.0.0.0';
  let workspaceRoot = env['THINKSPACE_WORKSPACE'] || '/workspace';

  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if ((arg === '-port' || arg === '--port') && argv[i + 1]) {
      const parsed = Number.parseInt(argv[++i], 10);
      if (Number.isFinite(parsed) && parsed >= 0) {
        port = parsed;
      }
    } else if ((arg === '-host' || arg === '--host') && argv[i + 1]) {
      host = argv[++i];
    } else if ((arg === '-workspace' || arg === '--workspace') && argv[i + 1]) {
      workspaceRoot = argv[++i];
    }
  }

  return { port, host, workspaceRoot };
}