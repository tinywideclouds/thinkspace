export interface PluginDaemonConfig {
  port: number;
  host: string;
  workspaceRoot: string;
  serverUrl: string;
  serverToken: string;
  leaseFile: string;
  autoRegister: boolean;
}

export function parsePluginCliArgs(
  argv: readonly string[],
  env: Record<string, string | undefined> = process.env,
): PluginDaemonConfig {
  const hasExplicitPort = argv.some((a) => a === '-port' || a === '--port') || Boolean(env['PORT']);
  const hasExplicitWorkspace =
    argv.some((a) => a === '-workspace' || a === '--workspace') ||
    Boolean(env['THINKSPACE_WORKSPACE']);

  let port = Number.parseInt(env['PORT'] || '50052', 10);
  if (!Number.isFinite(port) || port < 0) {
    port = 50052;
  }
  let host = env['HOST'] || '0.0.0.0';
  let workspaceRoot = env['THINKSPACE_WORKSPACE'] || '/workspace';
  let serverUrl = env['THINKSPACE_REGISTER_URL'] || '';
  let serverToken = env['THINKSPACE_TOKEN'] || '';
  let leaseFile = env['THINKSPACE_RUNTIME_FILE'] || '';
  let autoRegister =
    env['THINKSPACE_AUTO_REGISTER'] !== undefined
      ? env['THINKSPACE_AUTO_REGISTER'] !== 'false' && env['THINKSPACE_AUTO_REGISTER'] !== '0'
      : false;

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
    } else if ((arg === '-server-url' || arg === '--server-url') && argv[i + 1]) {
      serverUrl = argv[++i];
      autoRegister = true;
    } else if ((arg === '-token' || arg === '--token') && argv[i + 1]) {
      serverToken = argv[++i];
    } else if ((arg === '-lease-file' || arg === '--lease-file') && argv[i + 1]) {
      leaseFile = argv[++i];
      autoRegister = true;
    } else if (arg === '-register' || arg === '--register' || arg === '--host-plugin') {
      autoRegister = true;
      if (!hasExplicitPort) {
        port = 0;
      }
      if (!hasExplicitWorkspace) {
        workspaceRoot = '';
      }
      if (!env['HOST'] && !argv.some((a) => a === '-host' || a === '--host')) {
        host = '127.0.0.1';
      }
    } else if (arg === '--no-register') {
      autoRegister = false;
    }
  }

  return {
    port,
    host,
    workspaceRoot,
    serverUrl,
    serverToken,
    leaseFile,
    autoRegister,
  };
}