import { PluginFileWorkspace } from './types';
import { assertAgentWritablePath } from './path-guards';

interface ParsedBlock {
  filePath: string;
  isNew: boolean;
  search: string;
  replace: string;
}

function normalizeLf(input: string): string {
  return input.includes('\r') ? input.replace(/\r\n/g, '\n') : input;
}

export function parseSearchReplaceBlocks(llmOutput: string): ParsedBlock[] {
  const lines = normalizeLf(llmOutput).split('\n');
  const blocks: ParsedBlock[] = [];
  let currentFile = '';

  for (let i = 0; i < lines.length; i++) {
    const trimmed = lines[i].trim();

    if (trimmed.startsWith('### ')) {
      const candidate = trimmed.slice(4).trim().replace(/^`+|`+$/g, '');
      if (candidate) {
        currentFile = candidate;
      }
      continue;
    }

    if (trimmed === '<<<< NEW FILE') {
      const start = i + 1;
      let end = -1;
      for (let j = start; j < lines.length; j++) {
        if (lines[j].trim() === '>>>> END FILE') {
          end = j;
          break;
        }
      }
      if (end === -1) {
        throw new Error(`Unclosed <<<< NEW FILE block for "${currentFile}" (missing >>>> END FILE)`);
      }
      blocks.push({
        filePath: currentFile,
        isNew: true,
        search: '',
        replace: lines.slice(start, end).join('\n'),
      });
      i = end;
      continue;
    }

    if (trimmed === '<<<< SEARCH') {
      const searchStart = i + 1;
      let divider = -1;
      let replaceEnd = -1;
      for (let j = searchStart; j < lines.length; j++) {
        const t = lines[j].trim();
        if (divider === -1 && t === '====') {
          divider = j;
          continue;
        }
        if (divider !== -1 && t === '>>>> REPLACE') {
          replaceEnd = j;
          break;
        }
      }
      if (divider === -1 || replaceEnd === -1) {
        throw new Error(
          `Malformed <<<< SEARCH block for "${currentFile}" (missing ==== or >>>> REPLACE)`,
        );
      }
      blocks.push({
        filePath: currentFile,
        isNew: false,
        search: lines.slice(searchStart, divider).join('\n'),
        replace: lines.slice(divider + 1, replaceEnd).join('\n'),
      });
      i = replaceEnd;
    }
  }

  return blocks;
}

export async function applySearchReplacePatch(
  ws: PluginFileWorkspace,
  llmOutput: string,
  opts: {
    challengeMode?: boolean;
    challengeSuffix?: string;
    lockedChallengePaths?: readonly string[];
    formatContent?: (cleanPath: string, text: string) => Promise<string>;
  } = {},
): Promise<string[]> {
  const blocks = parseSearchReplaceBlocks(llmOutput);
  if (blocks.length === 0) {
    throw new Error('No valid SEARCH/REPLACE or NEW FILE blocks found in output');
  }

  const staged = new Map<string, string>();
  const order: string[] = [];

  for (const block of blocks) {
    if (!block.filePath.trim()) {
      throw new Error('Patch block is missing target file path header (### path/to/file)');
    }
    const cleanPath = assertAgentWritablePath(block.filePath, opts);

    if (block.isNew) {
      if (!staged.has(cleanPath)) {
        order.push(cleanPath);
      }
      staged.set(cleanPath, block.replace);
      continue;
    }

    if (!block.search.trim()) {
      throw new Error(`Empty SEARCH block is not allowed for "${cleanPath}"`);
    }

    let current = staged.get(cleanPath);
    if (current === undefined) {
      const raw = await ws.readTextFile(cleanPath);
      current = normalizeLf(raw);
      order.push(cleanPath);
    }

    if (!current.includes(block.search)) {
      throw new Error(`Search block not found in "${cleanPath}":\n${block.search}`);
    }
    staged.set(cleanPath, current.replace(block.search, () => block.replace));
  }

  for (const filePath of order) {
    let text = staged.get(filePath) ?? '';
    if (opts.formatContent) {
      text = await opts.formatContent(filePath, text);
    }
    await ws.writeFile(filePath, text);
  }

  return order;
}