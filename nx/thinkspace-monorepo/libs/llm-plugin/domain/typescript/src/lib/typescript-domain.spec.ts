import { describe, it, expect } from 'vitest';
import { OverlayFileWorkspace } from '@org/llm-plugin-core-workbench';
import { TypeScriptPluginDomain } from './typescript-domain';

describe('TypeScriptPluginDomain', () => {
  it('exposes capabilities (including supportsCheckRequirements), scaffolds empty workbenches without touching package.json, and enriches config files on #dependencies focus', async () => {
    const domain = new TypeScriptPluginDomain();
    const caps = domain.getCapabilities('typescript', {});
    expect(caps.defaultPatchFormat).toBe('ts_ast_json');
    expect(caps.challengeFileSuffix).toBe('.adversarial.spec.ts');
    expect(caps.supportsChallenge).toBe(true);
    expect(caps.supportsCheckRequirements).toBe(true);

    const reqResults = await domain.checkRequirements({
      thinkState: 'typescript',
      workDir: process.cwd(),
      timeoutSeconds: 4,
      requirements: [
        {
          id: 'node',
          name: 'Node.js',
          checkCmd: `${process.execPath} --version`,
          requiredFor: 'safe',
          installHint: 'Install Node.js',
        },
      ],
    });
    expect(reqResults).toHaveLength(1);
    expect(reqResults[0].satisfied).toBe(true);

    const ws = new OverlayFileWorkspace(null, [
      {
        path: 'package.json',
        content: new Uint8Array(Buffer.from('{"name":"demo","private":true}')),
      },
      {
        path: 'package-lock.json',
        content: new Uint8Array(Buffer.from('{"lockfileVersion":3}')),
      },
    ]);

    await domain.initialize({
      thinkState: 'typescript',
      scaffoldDirectories: ['src', 'docs'],
      workspace: ws,
      options: {},
    });
    expect(await ws.exists('tsconfig.json')).toBe(true);
    expect(await ws.exists('src/index.ts')).toBe(true);

    const ignoredEnrich = await domain.enrichBundle({
      thinkState: 'typescript',
      primaryFocus: ['ui'],
      relatedContext: [],
      dormantLenses: [],
      existingWorkbench: [],
      workspace: ws,
      options: {},
    });
    expect(ignoredEnrich.addedWorkbench).toHaveLength(0);

    const depEnrich = await domain.enrichBundle({
      thinkState: 'typescript',
      primaryFocus: ['#Dependencies'],
      relatedContext: [],
      dormantLenses: [],
      existingWorkbench: [],
      workspace: ws,
      options: {},
    });
    const enrichedPaths = depEnrich.addedWorkbench.map((i) => i.path);
    expect(enrichedPaths).toContain('tsconfig.json');
    expect(enrichedPaths).toContain('package.json');
    expect(enrichedPaths).not.toContain('package-lock.json');
  });
});