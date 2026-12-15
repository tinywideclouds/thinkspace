import { startTypeScriptPluginDaemon } from './app/bootstrap';
import { parsePluginCliArgs } from './app/cli-args';

async function main(): Promise<void> {
  const cfg = parsePluginCliArgs(process.argv.slice(2));
  const server = await startTypeScriptPluginDaemon(cfg);

  process.stdout.write(
    `[typescript-plugin] listening on ${server.host}:${server.port} (workspace=${cfg.workspaceRoot})\n`,
  );

  const shutdown = async (signal: string) => {
    process.stdout.write(`[typescript-plugin] received ${signal}, shutting down...\n`);
    await server.close().catch(() => undefined);
    process.exit(0);
  };

  process.on('SIGINT', () => void shutdown('SIGINT'));
  process.on('SIGTERM', () => void shutdown('SIGTERM'));
}

main().catch((err) => {
  process.stderr.write(
    `[typescript-plugin] fatal startup error: ${err instanceof Error ? err.stack || err.message : String(err)}\n`,
  );
  process.exit(1);
});