import { describe, it, expect } from 'vitest';
import {
  buildFallbackCommandsFromShortcuts,
  normalizeFallbackSlash,
} from './commands.helpers';

describe('space-commands.helpers', () => {
  it('normalizes shortcut slugs into slash commands, includes /tag subcommands, and filters disallowed epic flows', () => {
    expect(normalizeFallbackSlash('review_tests')).toBe('/review-tests');
    expect(normalizeFallbackSlash('bad/slash')).toBe('');

    const commands = buildFallbackCommandsFromShortcuts({
      shortcuts: [
        { id: 'review_tests', label: 'Review Tests', flow: 'guided_epic', prompt: 'Audit' },
        { id: 'auto_batch', label: 'Batch', flow: 'epic', prompt: 'Batch' },
      ],
      hasChatRole: true,
      allowGuidedEpic: true,
      allowAgenticEpic: false,
    });

    expect(commands.map((c) => c.slash)).toEqual([
      '/tag',
      '/guided',
      '/architect',
      '/chat',
      '/review-tests',
    ]);
    expect(commands[0].subcommands?.map((s) => s.slash)).toEqual([
      '/tag set',
      '/tag fast',
      '/tag update',
      '/tag pin',
      '/tag unpin',
      '/tag warm',
    ]);
  });
});