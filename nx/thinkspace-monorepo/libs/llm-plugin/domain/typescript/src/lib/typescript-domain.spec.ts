import { describe, it, expect } from 'vitest';
import { OverlayFileWorkspace } from '@org/llm-plugin-core-workbench';
import { TypeScriptPluginDomain } from './typescript-domain';

describe('TypeScriptPluginDomain', () => {
  it('exposes capabilities, honors mapbook_tier options, and supports both shared-volume and stateless tree-first enrichBundle across nested roots', async () => {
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

    await ws.writeFile('src/service.ts', 'export interface User { id: string }\n');
    const compactMb = await domain.generateMapbook({
      thinkState: 'typescript',
      workspace: ws,
      options: { mapbook_tier: 'compact' },
    });
    expect(compactMb['Structural']).toContain('src/service.ts');
    expect(compactMb['Structural']).not.toContain('interface User');

    const fullMb = await domain.generateMapbook({
      thinkState: 'typescript',
      workspace: ws,
      options: { mapbook_tier: 'full' },
    });
    expect(fullMb['Structural']).toContain('interface User { id: string }');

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
    expect(ignoredEnrich.requestedPaths).toHaveLength(0);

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

    // Stateless tree-only mode: returns requestedPaths without requiring inline file snapshots
    const treeOnlyWs = new OverlayFileWorkspace(
      null,
      [],
      [
        { path: 'nx.json', name: 'nx.json', isDir: false, sizeBytes: 40 },
        { path: 'tsconfig.base.json', name: 'tsconfig.base.json', isDir: false, sizeBytes: 120 },
        { path: 'packages/sdk/package.json', name: 'package.json', isDir: false, sizeBytes: 90 },
        { path: 'package-lock.json', name: 'package-lock.json', isDir: false, sizeBytes: 99999 },
      ],
    );

    const treeFirstEnrich = await domain.enrichBundle({
      thinkState: 'typescript',
      primaryFocus: ['tsconfig'],
      relatedContext: [],
      dormantLenses: [],
      existingWorkbench: [],
      workspace: treeOnlyWs,
      options: {},
    });
    expect(treeFirstEnrich.addedWorkbench).toEqual([]);
    expect(treeFirstEnrich.requestedPaths).toEqual([
      'nx.json',
      'tsconfig.base.json',
      'packages/sdk/package.json',
    ]);
  });
});