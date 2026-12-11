import { describe, it, expect } from 'vitest';
import { healLlmJsonPayload } from './json-healer';

describe('json-healer', () => {
  it('returns pure valid unfenced JSON containing inner triple-backticks untouched', () => {
    const pure =
      '{"thought":"Update docs","patches":[{"file":"README.md","action":"full_replace","code":"# Title\\n```ts\\nexport const x = 1;\\n```"}]}';
    const healed = healLlmJsonPayload(pure);
    expect(healed).toBe(pure);
    expect(JSON.parse(healed).patches[0].code).toContain('```ts');
  });

  it('extracts fenced JSON while ignoring trailing prose containing secondary bash code fences', () => {
    const raw =
      'Here is the fix:\n```json\n' +
      '{"thought":"Done","patches":[{"file":"src/a.ts","action":"full_replace","code":"export const a = 1;"}]}\n' +
      '```\nRun tests with:\n```bash\nnpx vitest run\n```';

    const healed = healLlmJsonPayload(raw);
    const parsed = JSON.parse(healed) as { thought: string; patches: Array<{ file: string }> };
    expect(parsed.thought).toBe('Done');
    expect(parsed.patches).toHaveLength(1);
    expect(parsed.patches[0].file).toBe('src/a.ts');
  });

  it('sanitizes invalid backslash escapes (\\users, \\dev, \\)) while preserving valid escapes (\\t, \\u0041) and escaping raw control chars', () => {
    const raw =
      '{"thought":"Path C:\\users\\dev\\)ok\\tim\nsecond line\ttabbed","patches":[],"unicode":"\\u0041"}';
    const healed = healLlmJsonPayload(raw);
    const parsed = JSON.parse(healed) as { thought: string; unicode: string };
    expect(parsed.thought).toBe('Path C:usersdev)ok\tim\nsecond line\ttabbed');
    expect(parsed.unicode).toBe('A');
  });

  it('extracts anchored schema JSON from unfenced prose wrappers', () => {
    const raw =
      'Let me think about {this} edge case first.\n{"thought":"Anchored","patches":[]}\nDone!';
    const healed = healLlmJsonPayload(raw);
    expect(JSON.parse(healed)).toEqual({ thought: 'Anchored', patches: [] });
  });
});