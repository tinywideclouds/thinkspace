import { healLlmJsonPayload } from '@org/llm-plugin-core-workbench';
import { TsAstPatchOperation } from './ast-patcher';
import { inspectTypeScriptSymbols, isTypeScriptSourcePath } from './ast-utils';

function fenceLangForPath(filePath: string): string {
  const lower = filePath.toLowerCase();
  if (lower.endsWith('.tsx')) return 'tsx';
  if (lower.endsWith('.ts') || lower.endsWith('.mts') || lower.endsWith('.cts')) return 'ts';
  if (lower.endsWith('.json')) return 'json';
  if (lower.endsWith('.html')) return 'html';
  if (lower.endsWith('.scss')) return 'scss';
  if (lower.endsWith('.css')) return 'css';
  if (lower.endsWith('.md')) return 'md';
  return 'text';
}

export function projectTypeScriptCandidate(input: {
  files: Record<string, string>;
  rawPayload: string;
  diff: string;
}): string {
  const fileKeys = Object.keys(input.files || {}).sort((a, b) => a.localeCompare(b));
  if (fileKeys.length > 0) {
    const blocks: string[] = [];
    for (const p of fileKeys) {
      const content = (input.files[p] ?? '').replace(/\n+$/, '');
      const lang = fenceLangForPath(p);
      if (!isTypeScriptSourcePath(p)) {
        blocks.push(`#### File \`${p}\`\n\`\`\`${lang}\n${content}\n\`\`\``);
        continue;
      }
      const symbols = inspectTypeScriptSymbols(p, content);
      const headerLines = [`#### File \`${p}\``];
      if (symbols.length > 0) {
        headerLines.push(
          `Declared symbols: ${symbols.map((s) => `\`${s.signature}\``).join(', ')}`,
        );
      }
      headerLines.push(`\`\`\`${lang}\n${content}\n\`\`\``);
      blocks.push(headerLines.join('\n'));
    }
    return blocks.join('\n\n').trim();
  }

  const raw = (input.rawPayload || '').trim();
  if (raw) {
    try {
      const healed = healLlmJsonPayload(raw);
      const parsed = JSON.parse(healed) as {
        thought?: string;
        patches?: TsAstPatchOperation[];
      };
      if (Array.isArray(parsed.patches)) {
        const lines: string[] = [];
        if (parsed.thought?.trim()) {
          lines.push(`Design Rationale: ${parsed.thought.trim()}\n`);
        }
        for (const patch of parsed.patches) {
          lines.push(`### ${patch.file} (${patch.action})`);
          const code = patch.code ?? '';
          if (isTypeScriptSourcePath(patch.file) && code) {
            const syms = inspectTypeScriptSymbols(patch.file, code);
            lines.push(
              syms.length > 0 ? syms.map((s) => s.signature).join('\n') : code,
            );
          } else if (code) {
            lines.push(code);
          }
          lines.push('');
        }
        return lines.join('\n').trim();
      }
    } catch {
      return raw;
    }
    return raw;
  }

  if (input.diff?.trim()) {
    return `\`\`\`diff\n${input.diff.trim()}\n\`\`\``;
  }

  return '';
}