import { describe, it, expect } from 'vitest';
import { OverlayFileWorkspace } from './disk-workbench';
import {
  applySearchReplacePatch,
  parseSearchReplaceBlocks,
} from './search-replace-patcher';

describe('search-replace-patcher', () => {
  it('parses NEW FILE and SEARCH/REPLACE blocks while ignoring prose ### headings', () => {
    const raw = [
      '### Overview of Changes',
      'We create a barrel and update math.ts.',
      '### `src/index.ts`',
      '<<<< NEW FILE',
      "export * from './math';",
      '>>>> END FILE',
      '### src/math.ts',
      '<<<< SEARCH',
      'return a - b;',
      '====',
      'return a + b;',
      '>>>> REPLACE',
    ].join('\r\n');

    const blocks = parseSearchReplaceBlocks(raw);
    expect(blocks).toHaveLength(2);
    expect(blocks[0]).toEqual({
      filePath: 'src/index.ts',
      isNew: true,
      search: '',
      replace: "export * from './math';",
    });
    expect(blocks[1].filePath).toBe('src/math.ts');
    expect(blocks[1].isNew).toBe(false);
  });

  it('throws explicit errors on unclosed NEW FILE or malformed SEARCH blocks', () => {
    expect(() =>
      parseSearchReplaceBlocks('### src/a.ts\n<<<< NEW FILE\nunterminated'),
    ).toThrow(/Unclosed <<<< NEW FILE/);

    expect(() =>
      parseSearchReplaceBlocks('### src/a.ts\n<<<< SEARCH\nold\n>>>> REPLACE'),
    ).toThrow(/Malformed <<<< SEARCH/);
  });

  it('applies sequential patches to the same file, runs formatContent hook, and blocks package.json', async () => {
    const ws = new OverlayFileWorkspace(null, [
      {
        path: 'src/calc.ts',
        content: new Uint8Array(
          Buffer.from('export function add(a: number, b: number) {\r\n  return 0;\r\n}\r\n'),
        ),
      },
    ]);

    const patch = [
      '### src/calc.ts',
      '<<<< SEARCH',
      '  return 0;',
      '====',
      '  return a + b;',
      '>>>> REPLACE',
      '### src/calc.ts',
      '<<<< SEARCH',
      'export function add',
      '====',
      'export function sum',
      '>>>> REPLACE',
    ].join('\n');

    const touched = await applySearchReplacePatch(ws, patch, {
      formatContent: async (_path, text) => `// formatted\n${text}`,
    });

    expect(touched).toEqual(['src/calc.ts']);
    const result = await ws.readTextFile('src/calc.ts');
    expect(result).toContain('// formatted');
    expect(result).toContain('export function sum');
    expect(result).toContain('return a + b;');

    await expect(
      applySearchReplacePatch(
        ws,
        '### package.json\n<<<< NEW FILE\n{"name":"hack"}\n>>>> END FILE',
      ),
    ).rejects.toThrow(/locked against agent edits/);
  });

  it('rejects empty SEARCH blocks and missing search targets', async () => {
    const ws = new OverlayFileWorkspace(null, [
      { path: 'src/a.ts', content: new Uint8Array(Buffer.from('export const a = 1;\n')) },
    ]);

    await expect(
      applySearchReplacePatch(
        ws,
        '### src/a.ts\n<<<< SEARCH\n   \n====\nexport const a = 2;\n>>>> REPLACE',
      ),
    ).rejects.toThrow(/Empty SEARCH block/);

    await expect(
      applySearchReplacePatch(
        ws,
        '### src/a.ts\n<<<< SEARCH\nnonexistent\n====\nreplacement\n>>>> REPLACE',
      ),
    ).rejects.toThrow(/Search block not found/);
  });
});