import * as fs from 'node:fs/promises';
import * as path from 'node:path';
import {
  DiskFileWorkspace,
  executeScopedCommand,
  linkFrozenNodeModulesIntoSandbox,
} from '@org/llm-plugin-core-workbench';
import {
  CheckRequirementsDomainInput,
  RequirementCheckResultModel,
  VerifyDomainInput,
  VerifyDomainResult,
} from '@org/llm-plugin-domain-contracts';

export function splitVerifyCommandTokens(cmdStr: string): string[] {
  const args: string[] = [];
  let cur = '';
  let inToken = false;
  let quote: '"' | "'" | null = null;
  let escaped = false;

  for (const ch of cmdStr) {
    if (escaped) {
      cur += ch;
      escaped = false;
      inToken = true;
      continue;
    }
    if (ch === '\\' && quote !== "'") {
      escaped = true;
      inToken = true;
      continue;
    }
    if (quote !== null) {
      if (ch === quote) {
        quote = null;
      } else {
        cur += ch;
      }
      inToken = true;
      continue;
    }
    if (ch === '"' || ch === "'") {
      quote = ch;
      inToken = true;
      continue;
    }
    if (/\s/.test(ch)) {
      if (inToken) {
        args.push(cur);
        cur = '';
        inToken = false;
      }
      continue;
    }
    cur += ch;
    inToken = true;
  }
  if (inToken) {
    args.push(cur);
  }
  return args;
}

function summarizeProbeOutput(raw: string): string {
  for (const line of raw.replace(/\r\n/g, '\n').split('\n')) {
    const trimmed = line.trim();
    if (trimmed) {
      return trimmed.length > 160 ? `${trimmed.slice(0, 160)}...` : trimmed;
    }
  }
  return '';
}

export async function checkTypeScriptRequirements(
  input: CheckRequirementsDomainInput,
): Promise<RequirementCheckResultModel[]> {
  if (input.requirements.length === 0) {
    return [];
  }

  const perCheckTimeoutMs =
    (input.timeoutSeconds > 0 ? input.timeoutSeconds : 4) * 1000;
  let cwd = input.workDir?.trim() || process.cwd();
  const cwdStat = await fs.stat(cwd).catch(() => null);
  if (!cwdStat?.isDirectory()) {
    cwd = process.cwd();
  }

  const results: RequirementCheckResultModel[] = [];

  for (const req of input.requirements) {
    const id = req.id.trim();
    const name = req.name.trim() || id || req.checkCmd.trim();
    const installHint = req.installHint?.trim() ?? '';
    const tokens = splitVerifyCommandTokens(req.checkCmd);

    if (tokens.length === 0) {
      results.push({
        id,
        name,
        satisfied: false,
        detail: 'empty check_cmd',
        installHint,
      });
      continue;
    }

    const execRes = await executeScopedCommand(cwd, tokens[0], tokens.slice(1), {
      timeoutMs: perCheckTimeoutMs,
      signal: input.signal,
    });

    if (execRes.timedOut) {
      results.push({
        id,
        name,
        satisfied: false,
        detail: `check timed out after ${Math.round(perCheckTimeoutMs / 1000)}s`,
        installHint,
      });
      continue;
    }

    if (execRes.exitCode !== 0) {
      results.push({
        id,
        name,
        satisfied: false,
        detail: summarizeProbeOutput(execRes.output) || `exit code ${execRes.exitCode}`,
        installHint,
      });
      continue;
    }

    results.push({
      id,
      name,
      satisfied: true,
      detail: summarizeProbeOutput(execRes.output) || 'available',
      installHint,
    });
  }

  return results;
}

async function discoverVerifyRoots(
  sandboxDir: string,
  markers: readonly string[],
): Promise<string[]> {
  // If nx.json exists at the sandbox root, run Nx commands once from the monorepo root
  const nxStat = await fs.stat(path.join(sandboxDir, 'nx.json')).catch(() => null);
  if (nxStat?.isFile()) {
    return ['.'];
  }

  const effectiveMarkers = new Set(
    (markers.length > 0 ? markers : ['tsconfig.json', 'package.json']).map((m) => m.trim()),
  );
  const ws = new DiskFileWorkspace(sandboxDir);
  const entries = await ws.listTree();

  const roots = new Set<string>();
  for (const entry of entries) {
    if (entry.isDir) continue;
    if (effectiveMarkers.has(entry.name)) {
      const idx = entry.path.lastIndexOf('/');
      roots.add(idx === -1 ? '.' : entry.path.slice(0, idx));
    }
  }

  if (roots.size === 0) {
    return ['.'];
  }
  if (roots.has('.')) {
    return ['.'];
  }
  return [...roots].sort((a, b) => a.localeCompare(b));
}

async function resolveDefaultCommandsForDir(cwd: string): Promise<string[]> {
  const hasNx = await fs
    .stat(path.join(cwd, 'nx.json'))
    .then((s) => s.isFile())
    .catch(() => false);
  if (hasNx) {
    return ['npx --no-install nx affected -t typecheck,test'];
  }
  return ['npx --no-install tsc --noEmit --pretty false', 'npx --no-install vitest run'];
}

export async function verifyTypeScriptSandbox(
  input: VerifyDomainInput,
): Promise<VerifyDomainResult> {
  if (input.spaceRootDir && input.spaceRootDir !== input.sandboxDir) {
    await linkFrozenNodeModulesIntoSandbox(input.spaceRootDir, input.sandboxDir);
  }

  const timeoutMs = (input.timeoutSeconds > 0 ? input.timeoutSeconds : 30) * 1000;
  const deadline = Date.now() + timeoutMs;

  const relRoots = await discoverVerifyRoots(input.sandboxDir, input.markerFiles);
  const traceLines: string[] = [];

  for (const relRoot of relRoots) {
    const cwd =
      relRoot === '.' ? input.sandboxDir : path.join(input.sandboxDir, ...relRoot.split('/'));
    const scopeLabel = relRoot === '.' ? '' : `(${relRoot}) `;

    const verifyCmds =
      input.verify.length > 0 ? input.verify : await resolveDefaultCommandsForDir(cwd);

    const runPhase = async (
      phaseName: 'PRE-VERIFY' | 'VERIFY',
      commands: readonly string[],
      strict: boolean,
    ): Promise<boolean> => {
      for (const cmdStr of commands) {
        const tokens = splitVerifyCommandTokens(cmdStr);
        if (tokens.length === 0) continue;

        const remaining = deadline - Date.now();
        if (remaining <= 0) {
          traceLines.push(`[${phaseName}] ${scopeLabel}${cmdStr}: TIMEOUT`);
          if (strict) return false;
          continue;
        }

        const res = await executeScopedCommand(cwd, tokens[0], tokens.slice(1), {
          timeoutMs: remaining,
          signal: input.signal,
        });

        if (res.timedOut) {
          traceLines.push(
            `[${phaseName}] ${scopeLabel}${cmdStr}: TIMEOUT\n${res.output}`.trim(),
          );
          if (strict) return false;
          continue;
        }

        if (res.exitCode !== 0) {
          traceLines.push(
            `[${phaseName}] ${scopeLabel}${cmdStr}: FAILED (exit ${res.exitCode})\n${res.output}`.trim(),
          );
          if (strict) return false;
        } else if (res.output) {
          traceLines.push(`[${phaseName}] ${scopeLabel}${cmdStr}: OK\n${res.output}`);
        }
      }
      return true;
    };

    await runPhase('PRE-VERIFY', input.preVerify, false);
    const passed = await runPhase('VERIFY', verifyCmds, true);
    if (!passed) {
      return {
        passed: false,
        trace: `verification failed:\n${traceLines.join('\n\n')}`.trim(),
      };
    }
  }

  return {
    passed: true,
    trace: traceLines.join('\n\n').trim(),
  };
}