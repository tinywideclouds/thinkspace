import * as ts from 'typescript';
import { PluginFileWorkspace, sanitizeRelativePath } from '@org/llm-plugin-core-workbench';
import {
  hasModifier,
  isNodeExported,
  isTestFilePath,
  isTypeScriptSourcePath,
  parseTsSourceFile,
} from './ast-utils';

function collectReferencedTypeIdentifiers(nodes: readonly (ts.Node | undefined)[]): Set<string> {
  const refs = new Set<string>();
  const visit = (node: ts.Node) => {
    if (ts.isIdentifier(node)) {
      refs.add(node.text);
    }
    ts.forEachChild(node, visit);
  };
  for (const n of nodes) {
    if (n) {
      visit(n);
    }
  }
  return refs;
}

function sanitizeCallableParameters(
  params: readonly ts.ParameterDeclaration[],
  unexportedLocalNames: ReadonlySet<string>,
): ts.ParameterDeclaration[] | null {
  const cleaned: ts.ParameterDeclaration[] = [];

  for (const p of params) {
    if (p.type) {
      const typeRefs = collectReferencedTypeIdentifiers([p.type]);
      if ([...typeRefs].some((r) => unexportedLocalNames.has(r))) {
        return null;
      }
    } else if (!p.dotDotDotToken) {
      // Untyped parameter: avoid leaking inferred internal shapes
    }

    const hadInitializer = p.initializer !== undefined;
    const questionToken =
      p.questionToken ??
      (hadInitializer && !p.dotDotDotToken
        ? ts.factory.createToken(ts.SyntaxKind.QuestionToken)
        : undefined);

    cleaned.push(
      ts.factory.createParameterDeclaration(
        undefined,
        p.dotDotDotToken,
        p.name,
        questionToken,
        p.type,
        undefined,
      ),
    );
  }

  return cleaned;
}

function cloneSafeLiteral(expr: ts.Expression): ts.Expression | null {
  if (ts.isStringLiteral(expr)) {
    return ts.factory.createStringLiteral(expr.text, true);
  }
  if (ts.isNumericLiteral(expr)) {
    return ts.factory.createNumericLiteral(expr.text);
  }
  if (
    ts.isPrefixUnaryExpression(expr) &&
    expr.operator === ts.SyntaxKind.MinusToken &&
    ts.isNumericLiteral(expr.operand)
  ) {
    return ts.factory.createPrefixUnaryExpression(
      ts.SyntaxKind.MinusToken,
      ts.factory.createNumericLiteral(expr.operand.text),
    );
  }
  if (expr.kind === ts.SyntaxKind.TrueKeyword) {
    return ts.factory.createTrue();
  }
  if (expr.kind === ts.SyntaxKind.FalseKeyword) {
    return ts.factory.createFalse();
  }
  return null;
}

function createBodylessClassDeclaration(
  cls: ts.ClassDeclaration,
  unexportedLocalNames: ReadonlySet<string>,
): ts.ClassDeclaration {
  const publicMembers: ts.ClassElement[] = [];
  const existingPropNames = new Set<string>();

  for (const member of cls.members) {
    if (ts.isPropertyDeclaration(member) && ts.isIdentifier(member.name)) {
      existingPropNames.add(member.name.text);
    }
  }

  for (const member of cls.members) {
    if (
      hasModifier(member, ts.SyntaxKind.PrivateKeyword) ||
      hasModifier(member, ts.SyntaxKind.ProtectedKeyword)
    ) {
      continue;
    }
    if (member.name && ts.isPrivateIdentifier(member.name)) {
      continue;
    }

    if (ts.isConstructorDeclaration(member)) {
      // Lift `public` / `readonly` parameter properties to explicit class property declarations
      // because parameter properties are illegal in ambient `declare class` constructors.
      for (const p of member.parameters) {
        const isPublicProp =
          hasModifier(p, ts.SyntaxKind.PublicKeyword) ||
          (hasModifier(p, ts.SyntaxKind.ReadonlyKeyword) &&
            !hasModifier(p, ts.SyntaxKind.PrivateKeyword) &&
            !hasModifier(p, ts.SyntaxKind.ProtectedKeyword));
        if (isPublicProp && ts.isIdentifier(p.name) && p.type && !existingPropNames.has(p.name.text)) {
          const propTypeRefs = collectReferencedTypeIdentifiers([p.type]);
          if (![...propTypeRefs].some((r) => unexportedLocalNames.has(r))) {
            existingPropNames.add(p.name.text);
            publicMembers.push(
              ts.factory.createPropertyDeclaration(
                hasModifier(p, ts.SyntaxKind.ReadonlyKeyword)
                  ? [ts.factory.createModifier(ts.SyntaxKind.ReadonlyKeyword)]
                  : undefined,
                ts.factory.createIdentifier(p.name.text),
                p.questionToken,
                p.type,
                undefined,
              ),
            );
          }
        }
      }

      const cleanParams = sanitizeCallableParameters(member.parameters, unexportedLocalNames);
      if (cleanParams) {
        publicMembers.push(
          ts.factory.createConstructorDeclaration(undefined, cleanParams, undefined),
        );
      }
      continue;
    }

    if (ts.isMethodDeclaration(member)) {
      if (member.type) {
        const retRefs = collectReferencedTypeIdentifiers([member.type]);
        if ([...retRefs].some((r) => unexportedLocalNames.has(r))) {
          continue;
        }
      }
      const cleanParams = sanitizeCallableParameters(member.parameters, unexportedLocalNames);
      if (!cleanParams) {
        continue;
      }
      publicMembers.push(
        ts.factory.createMethodDeclaration(
          member.modifiers?.filter((m) => m.kind === ts.SyntaxKind.StaticKeyword),
          member.asteriskToken,
          member.name,
          member.questionToken,
          member.typeParameters,
          cleanParams,
          member.type ?? ts.factory.createKeywordTypeNode(ts.SyntaxKind.UnknownKeyword),
          undefined,
        ),
      );
      continue;
    }

    if (ts.isPropertyDeclaration(member)) {
      if (!member.type) {
        continue;
      }
      const refs = collectReferencedTypeIdentifiers([member.type]);
      if ([...refs].some((r) => unexportedLocalNames.has(r))) {
        continue;
      }
      publicMembers.push(
        ts.factory.createPropertyDeclaration(
          member.modifiers?.filter(
            (m) =>
              m.kind === ts.SyntaxKind.ReadonlyKeyword ||
              m.kind === ts.SyntaxKind.StaticKeyword,
          ),
          member.name,
          member.questionToken,
          member.type,
          undefined,
        ),
      );
      continue;
    }

    if (ts.isGetAccessorDeclaration(member)) {
      if (!member.type) continue;
      const refs = collectReferencedTypeIdentifiers([member.type]);
      if ([...refs].some((r) => unexportedLocalNames.has(r))) continue;
      publicMembers.push(
        ts.factory.createGetAccessorDeclaration(
          member.modifiers?.filter((m) => m.kind === ts.SyntaxKind.StaticKeyword),
          member.name,
          [],
          member.type,
          undefined,
        ),
      );
    }
  }

  return ts.factory.createClassDeclaration(
    [
      ts.factory.createModifier(ts.SyntaxKind.ExportKeyword),
      ts.factory.createModifier(ts.SyntaxKind.DeclareKeyword),
      ...(hasModifier(cls, ts.SyntaxKind.AbstractKeyword)
        ? [ts.factory.createModifier(ts.SyntaxKind.AbstractKeyword)]
        : []),
    ],
    cls.name,
    cls.typeParameters,
    cls.heritageClauses,
    publicMembers,
  );
}

export function extractExportedTypeScriptSkeleton(filePath: string, sourceText: string): string {
  const sf = parseTsSourceFile(filePath, sourceText);

  const exportedNames = new Set<string>();
  const allLocalNames = new Set<string>();

  for (const stmt of sf.statements) {
    if (
      ts.isExportDeclaration(stmt) &&
      stmt.exportClause &&
      ts.isNamedExports(stmt.exportClause)
    ) {
      for (const el of stmt.exportClause.elements) {
        exportedNames.add((el.propertyName ?? el.name).text);
      }
    }
    if (
      (ts.isFunctionDeclaration(stmt) ||
        ts.isClassDeclaration(stmt) ||
        ts.isInterfaceDeclaration(stmt) ||
        ts.isTypeAliasDeclaration(stmt) ||
        ts.isEnumDeclaration(stmt)) &&
      stmt.name
    ) {
      allLocalNames.add(stmt.name.text);
      if (isNodeExported(stmt)) exportedNames.add(stmt.name.text);
    }
    if (ts.isVariableStatement(stmt)) {
      const exp = isNodeExported(stmt);
      for (const d of stmt.declarationList.declarations) {
        if (ts.isIdentifier(d.name)) {
          allLocalNames.add(d.name.text);
          if (exp) exportedNames.add(d.name.text);
        }
      }
    }
  }

  const unexportedLocals = new Set<string>(
    [...allLocalNames].filter((n) => !exportedNames.has(n)),
  );

  const keptStatements: ts.Statement[] = [];
  const importStmts: ts.ImportDeclaration[] = [];

  for (const stmt of sf.statements) {
    if (ts.isImportDeclaration(stmt)) {
      importStmts.push(stmt);
      continue;
    }

    if (ts.isExportDeclaration(stmt) && stmt.moduleSpecifier) {
      keptStatements.push(stmt);
      continue;
    }

    if (ts.isInterfaceDeclaration(stmt) && exportedNames.has(stmt.name.text)) {
      const refs = collectReferencedTypeIdentifiers([
        ...stmt.typeParameters ?? [],
        ...stmt.heritageClauses ?? [],
        ...stmt.members,
      ]);
      if (![...refs].some((r) => unexportedLocals.has(r))) {
        keptStatements.push(stmt);
      }
      continue;
    }

    if (ts.isTypeAliasDeclaration(stmt) && exportedNames.has(stmt.name.text)) {
      const refs = collectReferencedTypeIdentifiers([stmt.type, ...(stmt.typeParameters ?? [])]);
      if (![...refs].some((r) => unexportedLocals.has(r))) {
        keptStatements.push(stmt);
      }
      continue;
    }

    if (ts.isEnumDeclaration(stmt) && exportedNames.has(stmt.name.text)) {
      const safeMembers = stmt.members.map((m) =>
        ts.factory.createEnumMember(m.name, undefined),
      );
      keptStatements.push(
        ts.factory.createEnumDeclaration(
          [
            ts.factory.createModifier(ts.SyntaxKind.ExportKeyword),
            ts.factory.createModifier(ts.SyntaxKind.DeclareKeyword),
          ],
          stmt.name,
          safeMembers,
        ),
      );
      continue;
    }

    if (ts.isFunctionDeclaration(stmt) && stmt.name && exportedNames.has(stmt.name.text)) {
      if (stmt.type) {
        const retRefs = collectReferencedTypeIdentifiers([stmt.type]);
        if ([...retRefs].some((r) => unexportedLocals.has(r))) {
          continue;
        }
      }
      const cleanParams = sanitizeCallableParameters(stmt.parameters, unexportedLocals);
      if (!cleanParams) {
        continue;
      }
      keptStatements.push(
        ts.factory.createFunctionDeclaration(
          [
            ts.factory.createModifier(ts.SyntaxKind.ExportKeyword),
            ts.factory.createModifier(ts.SyntaxKind.DeclareKeyword),
          ],
          stmt.asteriskToken,
          stmt.name,
          stmt.typeParameters,
          cleanParams,
          stmt.type ?? ts.factory.createKeywordTypeNode(ts.SyntaxKind.UnknownKeyword),
          undefined,
        ),
      );
      continue;
    }

    if (ts.isClassDeclaration(stmt) && stmt.name && exportedNames.has(stmt.name.text)) {
      keptStatements.push(createBodylessClassDeclaration(stmt, unexportedLocals));
      continue;
    }

    if (ts.isVariableStatement(stmt)) {
      const isConst = (stmt.declarationList.flags & ts.NodeFlags.Const) !== 0;
      const keptDecls: ts.VariableDeclaration[] = [];

      for (const decl of stmt.declarationList.declarations) {
        if (!ts.isIdentifier(decl.name) || !exportedNames.has(decl.name.text)) {
          continue;
        }
        if (decl.type) {
          const refs = collectReferencedTypeIdentifiers([decl.type]);
          if ([...refs].some((r) => unexportedLocals.has(r))) continue;
          keptDecls.push(
            ts.factory.createVariableDeclaration(decl.name, undefined, decl.type, undefined),
          );
        } else if (isConst && decl.initializer) {
          const safeLit = cloneSafeLiteral(decl.initializer);
          if (safeLit) {
            keptDecls.push(
              ts.factory.createVariableDeclaration(decl.name, undefined, undefined, safeLit),
            );
          }
        }
      }

      if (keptDecls.length > 0) {
        keptStatements.push(
          ts.factory.createVariableStatement(
            [
              ts.factory.createModifier(ts.SyntaxKind.ExportKeyword),
              ts.factory.createModifier(ts.SyntaxKind.DeclareKeyword),
            ],
            ts.factory.createVariableDeclarationList(
              keptDecls,
              isConst ? ts.NodeFlags.Const : ts.NodeFlags.Let,
            ),
          ),
        );
      }
    }
  }

  if (keptStatements.length === 0) {
    return '';
  }

  const usedIdents = collectReferencedTypeIdentifiers(keptStatements);
  const filteredImports: ts.Statement[] = [];
  for (const imp of importStmts) {
    const clause = imp.importClause;
    if (!clause || !ts.isStringLiteral(imp.moduleSpecifier)) continue;

    const keepDefault = clause.name && usedIdents.has(clause.name.text) ? clause.name : undefined;
    let keepBindings: ts.NamedImportBindings | undefined;

    if (clause.namedBindings) {
      if (ts.isNamespaceImport(clause.namedBindings)) {
        if (usedIdents.has(clause.namedBindings.name.text)) {
          keepBindings = clause.namedBindings;
        }
      } else if (ts.isNamedImports(clause.namedBindings)) {
        const keptEls = clause.namedBindings.elements.filter((el) =>
          usedIdents.has(el.name.text),
        );
        if (keptEls.length > 0) {
          keepBindings = ts.factory.createNamedImports(keptEls);
        }
      }
    }

    if (keepDefault || keepBindings) {
      filteredImports.push(
        ts.factory.createImportDeclaration(
          undefined,
          ts.factory.createImportClause(clause.isTypeOnly, keepDefault, keepBindings),
          ts.factory.createStringLiteral(imp.moduleSpecifier.text, true),
          undefined,
        ),
      );
    }
  }

  // Print each node against the original `sf` so non-synthesized child tokens resolve their text ranges accurately
  const printer = ts.createPrinter({ newLine: ts.NewLineKind.LineFeed, removeComments: true });
  return [...filteredImports, ...keptStatements]
    .map((node) => printer.printNode(ts.EmitHint.Unspecified, node, sf).trim())
    .join('\n');
}

export async function extractTypeScriptPublicSurface(
  ws: PluginFileWorkspace,
  targetPaths: readonly string[],
): Promise<string> {
  const uniquePaths = new Set<string>();
  for (const raw of targetPaths) {
    try {
      const clean = sanitizeRelativePath(raw);
      if (!isTestFilePath(clean)) {
        uniquePaths.add(clean);
      }
    } catch {
      // Skip invalid target paths
    }
  }

  const sorted = [...uniquePaths].sort((a, b) => a.localeCompare(b));
  const sections: string[] = [];

  for (const relPath of sorted) {
    if (!(await ws.exists(relPath))) continue;

    if (
      relPath === 'package.json' ||
      relPath === 'tsconfig.json' ||
      relPath === 'tsconfig.base.json'
    ) {
      const rawCfg = await ws.readTextFile(relPath);
      sections.push(`#### Config \`${relPath}\`\n\`\`\`json\n${rawCfg.trim()}\n\`\`\``);
      continue;
    }

    if (!isTypeScriptSourcePath(relPath)) {
      continue;
    }

    const src = await ws.readTextFile(relPath);
    const skeleton = extractExportedTypeScriptSkeleton(relPath, src);
    if (!skeleton) continue;

    sections.push(`#### Public API Surface \`${relPath}\`\n\`\`\`ts\n${skeleton}\n\`\`\``);
  }

  return sections.join('\n\n').trim();
}