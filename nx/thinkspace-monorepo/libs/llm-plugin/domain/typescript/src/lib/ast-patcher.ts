import * as ts from 'typescript';
import {
  PluginFileWorkspace,
  applySearchReplacePatch,
  assertAgentWritablePath,
  healLlmJsonPayload,
} from '@org/llm-plugin-core-workbench';
import { parseTsSourceFile } from './ast-utils';
import { formatTypeScriptSource } from './formatter';

export const PATCH_FORMAT_TS_AST_JSON = 'ts_ast_json';
export const PATCH_FORMAT_SEARCH_REPLACE = 'search_replace';

export const DEFAULT_TS_AST_PATCHER_INSTRUCTIONS = `Respond ONLY with a single valid JSON object matching this schema:
{
  "thought": "Brief architectural reasoning for the change",
  "patches": [
    {
      "file": "relative/path/to/file.ts",
      "action": "full_replace | replace_symbol | add_code",
      "name": "SymbolName or ClassName.methodName (required for replace_symbol)",
      "code": "Replacement TypeScript source code"
    }
  ]
}
Rules:
- Use "full_replace" when creating new files or rewriting an entire module.
- Use "replace_symbol" with "name": "myFunc", "MyClass", "MyInterface", or "MyClass.myMethod" to replace a single declaration cleanly.
- NEVER modify package.json, lockfiles, nx.json, or eslint configs (dependencies are frozen).`;

export interface TsAstPatchOperation {
  file: string;
  action: 'full_replace' | 'replace_symbol' | 'replace_function' | 'add_code' | 'delete_file';
  name?: string;
  code?: string;
}

function getDeclarationSpanWithLeadingDocs(sf: ts.SourceFile, node: ts.Node): {
  start: number;
  end: number;
} {
  let start = node.getStart(sf);
  const jsDocs = ts.getJSDocCommentsAndTags(node);
  if (jsDocs.length > 0) {
    const firstDocStart = jsDocs[0].getStart(sf);
    if (firstDocStart < start) {
      start = firstDocStart;
    }
  }
  return { start, end: node.getEnd() };
}

function inferSelectorFromSnippet(rawName: string | undefined, newCode: string): string {
  const trimmed = (rawName || '').trim();
  if (trimmed) {
    return trimmed;
  }
  const sf = parseTsSourceFile('snippet.ts', newCode);
  for (const stmt of sf.statements) {
    if (
      (ts.isFunctionDeclaration(stmt) ||
        ts.isClassDeclaration(stmt) ||
        ts.isInterfaceDeclaration(stmt) ||
        ts.isTypeAliasDeclaration(stmt) ||
        ts.isEnumDeclaration(stmt)) &&
      stmt.name
    ) {
      return stmt.name.text;
    }
    if (ts.isVariableStatement(stmt)) {
      const first = stmt.declarationList.declarations[0];
      if (first && ts.isIdentifier(first.name)) {
        return first.name.text;
      }
    }
  }
  return '';
}

export function replaceTypeScriptSymbolAst(
  filePath: string,
  existingSource: string,
  rawSelector: string | undefined,
  newCode: string,
): string {
  const selector = inferSelectorFromSnippet(rawSelector, newCode);
  if (!selector) {
    throw new Error(`replace_symbol in "${filePath}" requires a non-empty "name" selector`);
  }

  const sf = parseTsSourceFile(filePath, existingSource);
  const dotIdx = selector.indexOf('.');

  // 1. Class member replacement: `ClassName.methodName`, `ClassName.propName`, or `ClassName.constructor`
  if (dotIdx !== -1) {
    const className = selector.slice(0, dotIdx).trim();
    const memberName = selector.slice(dotIdx + 1).trim();
    if (!className || !memberName) {
      throw new Error(`Invalid class member selector "${selector}" in "${filePath}"`);
    }

    const targetClass = sf.statements.find(
      (s): s is ts.ClassDeclaration => ts.isClassDeclaration(s) && s.name?.text === className,
    );
    if (!targetClass) {
      throw new Error(`Class "${className}" not found in "${filePath}"`);
    }

    const matches = targetClass.members.filter((member) => {
      if (memberName === 'constructor' && ts.isConstructorDeclaration(member)) {
        return true;
      }
      if (!member.name) {
        return false;
      }
      return member.name.getText(sf) === memberName;
    });

    if (matches.length === 0) {
      throw new Error(`Member "${className}.${memberName}" not found in "${filePath}"`);
    }

    // Replace from first to last overload/implementation span if overloaded
    const firstSpan = getDeclarationSpanWithLeadingDocs(sf, matches[0]);
    const lastSpan = getDeclarationSpanWithLeadingDocs(sf, matches[matches.length - 1]);
    return (
      existingSource.slice(0, firstSpan.start) +
      newCode.trim() +
      existingSource.slice(lastSpan.end)
    );
  }

  // 2. Top-level declaration replacement: function, class, interface, type, enum, const/let
  const matchedStatements: ts.Statement[] = [];
  for (const stmt of sf.statements) {
    if (
      (ts.isFunctionDeclaration(stmt) ||
        ts.isClassDeclaration(stmt) ||
        ts.isInterfaceDeclaration(stmt) ||
        ts.isTypeAliasDeclaration(stmt) ||
        ts.isEnumDeclaration(stmt)) &&
      stmt.name?.text === selector
    ) {
      matchedStatements.push(stmt);
      continue;
    }
    if (ts.isVariableStatement(stmt)) {
      const matchingDecl = stmt.declarationList.declarations.some(
        (d) => ts.isIdentifier(d.name) && d.name.text === selector,
      );
      if (matchingDecl) {
        if (stmt.declarationList.declarations.length > 1) {
          throw new Error(
            `Cannot replace multi-declarator variable statement containing "${selector}" in "${filePath}"; use full_replace instead`,
          );
        }
        matchedStatements.push(stmt);
      }
    }
  }

  if (matchedStatements.length === 0) {
    throw new Error(`Symbol "${selector}" not found in "${filePath}"`);
  }

  const firstSpan = getDeclarationSpanWithLeadingDocs(sf, matchedStatements[0]);
  const lastSpan = getDeclarationSpanWithLeadingDocs(
    sf,
    matchedStatements[matchedStatements.length - 1],
  );
  return (
    existingSource.slice(0, firstSpan.start) +
    newCode.trim() +
    existingSource.slice(lastSpan.end)
  );
}

function validateBlackBoxChallengeTestContent(cleanPath: string, code: string): void {
  const sf = parseTsSourceFile(cleanPath, code);
  const hasTestCall = /\b(describe|it|test)\s*\(/.test(code);
  if (!hasTestCall || sf.statements.length === 0) {
    throw new Error(
      `Adversarial test file "${cleanPath}" must contain executable test blocks (describe/it/test).`,
    );
  }
}

export async function applyTypeScriptPatch(
  ws: PluginFileWorkspace,
  llmOutput: string,
  opts: {
    patchFormat?: string;
    challengeMode?: boolean;
    challengeSuffix?: string;
    lockedChallengePaths?: readonly string[];
    formatOutput?: boolean;
  } = {},
): Promise<string[]> {
  const requestedFormat = (opts.patchFormat || PATCH_FORMAT_TS_AST_JSON).trim().toLowerCase();
  const shouldFormat = opts.formatOutput !== false;
  const challengeSuffix = opts.challengeSuffix || '.adversarial.spec.ts';

  const formatHook = async (cleanPath: string, text: string): Promise<string> => {
    if (opts.challengeMode) {
      validateBlackBoxChallengeTestContent(cleanPath, text);
    }
    return formatTypeScriptSource(cleanPath, text, shouldFormat);
  };

  const trimmed = (llmOutput || '').trim();
  const looksLikeSearchReplace =
    trimmed.includes('<<<< SEARCH') || trimmed.includes('<<<< NEW FILE');

  if (requestedFormat === PATCH_FORMAT_SEARCH_REPLACE || looksLikeSearchReplace) {
    return applySearchReplacePatch(ws, llmOutput, {
      challengeMode: opts.challengeMode,
      challengeSuffix,
      lockedChallengePaths: opts.lockedChallengePaths,
      formatContent: formatHook,
    });
  }

  const healed = healLlmJsonPayload(llmOutput);
  let parsed: { patches?: TsAstPatchOperation[] };
  try {
    parsed = JSON.parse(healed) as { patches?: TsAstPatchOperation[] };
  } catch (err) {
    throw new Error(
      `Invalid TypeScript AST patch JSON: ${err instanceof Error ? err.message : String(err)}`,
    );
  }

  const patches = parsed.patches ?? [];
  const touched: string[] = [];

  for (const patch of patches) {
    const cleanPath = assertAgentWritablePath(patch.file, {
      challengeMode: opts.challengeMode,
      challengeSuffix,
      lockedChallengePaths: opts.lockedChallengePaths,
    });

    if (patch.action === 'delete_file') {
      await ws.removeFile(cleanPath);
      if (!touched.includes(cleanPath)) touched.push(cleanPath);
      continue;
    }

    const code = patch.code ?? '';

    switch (patch.action) {
      case 'full_replace': {
        const formatted = await formatHook(cleanPath, code);
        await ws.writeFile(cleanPath, formatted);
        break;
      }

      case 'add_code': {
        const existing = await ws.readTextFile(cleanPath);
        const combined = `${existing.trimEnd()}\n\n${code.trim()}\n`;
        const formatted = await formatHook(cleanPath, combined);
        await ws.writeFile(cleanPath, formatted);
        break;
      }

      case 'replace_symbol':
      case 'replace_function': {
        const existing = await ws.readTextFile(cleanPath);
        const updated = replaceTypeScriptSymbolAst(cleanPath, existing, patch.name, code);
        const formatted = await formatHook(cleanPath, updated);
        await ws.writeFile(cleanPath, formatted);
        break;
      }

      default:
        throw new Error(
          `Unsupported TypeScript patch action "${String(patch.action)}" for "${cleanPath}"`,
        );
    }

    if (!touched.includes(cleanPath)) {
      touched.push(cleanPath);
    }
  }

  return touched;
}