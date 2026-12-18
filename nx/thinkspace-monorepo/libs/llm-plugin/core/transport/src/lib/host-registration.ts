import * as fs from 'node:fs/promises';
import * as os from 'node:os';
import * as path from 'node:path';

export interface HostServerLease {
  instance_id: string;
  pid: number;
  port: number;
  http_url: string;
  ping_url: string;
  register_url: string;
  token: string;
  started_at: string;
}

export interface PluginContainerBuildHint {
  image?: string;
  contextDir: string;
  dockerfile: string;
}

export interface HostRegistrationOptions {
  endpoint: string;
  thinkState?: string;
  serverUrl?: string;
  serverToken?: string;
  leaseFile?: string;
  containerBuild?: PluginContainerBuildHint | null;
}

export interface HostRegistrationResult {
  registered: boolean;
  registerUrl?: string;
  registeredThinkStates?: string[];
  reason?: string;
}

export function resolveDefaultRuntimeLeasePath(
  env: Record<string, string | undefined> = process.env,
  platform: NodeJS.Platform = process.platform,
): string {
  const explicitFile = env['THINKSPACE_RUNTIME_FILE']?.trim();
  if (explicitFile) {
    return path.resolve(explicitFile);
  }
  const homeOverride = env['THINKSPACE_HOME']?.trim();
  if (homeOverride) {
    return path.join(path.resolve(homeOverride), 'server.json');
  }

  const home = os.homedir();
  if (platform === 'win32') {
    const appData = env['APPDATA']?.trim() || path.join(home, 'AppData', 'Roaming');
    return path.join(appData, 'thinkspace', 'server.json');
  }
  if (platform === 'darwin') {
    return path.join(home, 'Library', 'Application Support', 'thinkspace', 'server.json');
  }
  const xdgConfig = env['XDG_CONFIG_HOME']?.trim() || path.join(home, '.config');
  return path.join(xdgConfig, 'thinkspace', 'server.json');
}

export async function readHostServerLease(explicitLeasePath?: string): Promise<HostServerLease | null> {
  const targetPath = explicitLeasePath?.trim()
    ? path.resolve(explicitLeasePath.trim())
    : resolveDefaultRuntimeLeasePath();
  try {
    const raw = await fs.readFile(targetPath, 'utf8');
    const parsed = JSON.parse(raw) as Partial<HostServerLease>;
    if (parsed && typeof parsed.register_url === 'string' && typeof parsed.token === 'string') {
      return parsed as HostServerLease;
    }
    return null;
  } catch {
    return null;
  }
}

export async function registerPluginWithHost(
  opts: HostRegistrationOptions,
): Promise<HostRegistrationResult> {
  let registerUrl = opts.serverUrl?.trim() || '';
  let token = opts.serverToken?.trim() || '';

  if (!registerUrl || !token) {
    const lease = await readHostServerLease(opts.leaseFile);
    if (!lease) {
      return {
        registered: false,
        reason: 'No active ThinkSpace server.json lease found',
      };
    }
    if (!registerUrl) {
      registerUrl = lease.register_url;
    }
    if (!token) {
      token = lease.token;
    }
  }

  if (registerUrl && !registerUrl.endsWith('/plugins/register')) {
    registerUrl = `${registerUrl.replace(/\/+$/, '')}/plugins/register`;
  }

  const bodyPayload: Record<string, unknown> = {
    endpoint: opts.endpoint,
    ...(opts.thinkState ? { think_state: opts.thinkState } : {}),
    ...(opts.containerBuild
      ? {
          container_build: {
            ...(opts.containerBuild.image ? { image: opts.containerBuild.image } : {}),
            context_dir: opts.containerBuild.contextDir,
            dockerfile: opts.containerBuild.dockerfile,
          },
        }
      : {}),
  };

  try {
    const resp = await fetch(registerUrl, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${token}`,
      },
      body: JSON.stringify(bodyPayload),
    });

    if (!resp.ok) {
      const errText = await resp.text().catch(() => '');
      return {
        registered: false,
        registerUrl,
        reason: `HTTP ${resp.status}: ${errText.trim() || resp.statusText}`,
      };
    }

    const json = (await resp.json()) as { registered_think_states?: string[] };
    return {
      registered: true,
      registerUrl,
      registeredThinkStates: json.registered_think_states ?? [],
    };
  } catch (err) {
    return {
      registered: false,
      registerUrl,
      reason: err instanceof Error ? err.message : String(err),
    };
  }
}