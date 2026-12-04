// API contracts: what the web interface expects from every GET answer.
//
//   node scripts/api-contracts.mjs [out.json]      (from frontend/, after npm ci)
//
// Walks every `api.get(...)` call of src/ with the TypeScript checker (the
// compiler the build already uses, no other dependency), takes the type the
// call resolves to (its <T>, or the type its caller declares), and writes one
// JSON schema-like description per route: required fields, optional fields,
// arrays, nullable values and primitive types. vm/api-contracts.py checks
// live answers of a NAS against it (vm/e2e.d/12-api-contracts.sh).
//
// Nothing to maintain by hand: a new page, a new field or a new route is
// covered as soon as its type is written, which is what the page relies on.
import ts from "typescript";
import { writeFileSync } from "node:fs";
import { dirname, join, relative } from "node:path";
import { fileURLToPath } from "node:url";

const root = join(dirname(fileURLToPath(import.meta.url)), "..");
const cfgPath = join(root, "tsconfig.json");
const cfg = ts.readConfigFile(cfgPath, ts.sys.readFile);
const parsed = ts.parseJsonConfigFileContent(cfg.config, ts.sys, root);
const program = ts.createProgram(parsed.fileNames, parsed.options);
const checker = program.getTypeChecker();

// Named types are described once in `defs` and referenced by name, so that
// recursive types (a folder tree) terminate and the output stays small.
const defs = {};
const defIds = new Map(); // ts.Type -> def name
const warnings = [];

function typeName(t) {
  const s = t.aliasSymbol || t.getSymbol();
  const n = s ? s.getName() : "";
  return n && !n.startsWith("__") ? n : "";
}

function isNamedObject(t) {
  if (!(t.flags & ts.TypeFlags.Object)) return false;
  if (checker.isArrayType(t) || checker.isTupleType(t)) return false;
  const n = typeName(t);
  if (!n) return false;
  // Generic instantiations (Record<…>, Partial<…>) are expanded in place.
  if (t.aliasTypeArguments?.length || t.typeArguments?.length) return false;
  return true;
}

function schema(t, depth = 0) {
  if (depth > 40) return { k: "any" };
  const f = t.flags;
  if (f & (ts.TypeFlags.Any | ts.TypeFlags.Unknown | ts.TypeFlags.Never | ts.TypeFlags.TypeParameter)) return { k: "any" };
  if (f & ts.TypeFlags.Null) return { k: "null" };
  if (f & (ts.TypeFlags.Undefined | ts.TypeFlags.Void)) return { k: "undefined" };
  if (f & ts.TypeFlags.StringLike) return { k: "string" };
  if (f & ts.TypeFlags.NumberLike) return { k: "number" };
  if (f & ts.TypeFlags.BooleanLike) return { k: "boolean" };
  if (f & ts.TypeFlags.BigIntLike) return { k: "number" };
  if (t.isUnion()) {
    const of = [];
    const seen = new Set();
    for (const m of t.types) {
      const s = schema(m, depth + 1);
      const key = JSON.stringify(s);
      if (!seen.has(key)) { seen.add(key); of.push(s); }
    }
    if (of.some((s) => s.k === "any")) return { k: "any" };
    return of.length === 1 ? of[0] : { k: "union", of };
  }
  if (t.isIntersection()) return objectSchema(t, depth);
  if (checker.isArrayType(t)) return { k: "array", items: schema(checker.getTypeArguments(t)[0], depth + 1) };
  if (checker.isTupleType(t)) return { k: "array", items: { k: "any" } };
  if (f & ts.TypeFlags.Object) {
    if (t.getCallSignatures().length) return { k: "any" };
    const n = typeName(t);
    if (["Date", "Blob", "File", "ArrayBuffer", "Promise", "Map", "Set", "Uint8Array"].includes(n)) return { k: "any" };
    if (isNamedObject(t)) {
      let name = defIds.get(t);
      if (!name) {
        name = n;
        for (let i = 2; defs[name]; i++) name = `${n}${i}`;
        defIds.set(t, name);
        defs[name] = { k: "any" }; // placeholder while recursing
        defs[name] = objectSchema(t, depth + 1);
      }
      return { k: "ref", name };
    }
    return objectSchema(t, depth);
  }
  return { k: "any" };
}

function objectSchema(t, depth) {
  const props = {};
  for (const p of checker.getPropertiesOfType(t)) {
    const decl = p.valueDeclaration || p.declarations?.[0];
    const pt = decl ? checker.getTypeOfSymbolAtLocation(p, decl) : checker.getTypeOfSymbol(p);
    const optional = (p.flags & ts.SymbolFlags.Optional) !== 0;
    let s = withoutUndefined(schema(pt, depth + 1));
    if (!s) continue;
    props[p.getName()] = optional ? { ...s, opt: true } : s;
  }
  const out = { k: "object", props };
  const idx = checker.getIndexInfosOfType(t).find((i) => i.keyType.flags & (ts.TypeFlags.String | ts.TypeFlags.Number));
  if (idx) out.index = schema(idx.type, depth + 1);
  return out;
}

// `x?: T` is T | undefined for the checker: absence is what `opt` says.
function withoutUndefined(s) {
  if (s.k === "undefined") return null;
  if (s.k !== "union") return s;
  const of = s.of.filter((m) => m.k !== "undefined");
  return of.length === 1 ? of[0] : { k: "union", of };
}

// "/api/x/" + id + q({…}) and `/api/x/${id}?y=${z}` as route patterns:
// expressions become {name}, a condition gives both routes, a local constant
// or a one-line helper (const M = (p) => `/api/…/${p}`) is followed.
function pathsOf(node, env = new Map(), depth = 0) {
  if (depth > 8) return [placeholder(node)];
  const rec = (n) => pathsOf(n, env, depth + 1);
  const cat = (as, bs) => as.flatMap((a) => bs.map((b) => a + b));
  if (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node)) return [node.text];
  if (ts.isTemplateExpression(node)) {
    let acc = [node.head.text];
    for (const span of node.templateSpans) acc = cat(cat(acc, part(span.expression, env, depth)), [span.literal.text]);
    return acc;
  }
  if (ts.isBinaryExpression(node) && node.operatorToken.kind === ts.SyntaxKind.PlusToken) return cat(rec(node.left), rec(node.right));
  if (ts.isParenthesizedExpression(node)) return rec(node.expression);
  if (ts.isConditionalExpression(node)) return [...rec(node.whenTrue), ...rec(node.whenFalse)];
  if (ts.isIdentifier(node)) {
    if (env.has(node.text)) return env.get(node.text);
    const init = constInit(node);
    if (init) return rec(init);
  }
  if (ts.isCallExpression(node) && ts.isIdentifier(node.expression)) {
    const fn = constInit(node.expression);
    if (fn && ts.isArrowFunction(fn) && !ts.isBlock(fn.body) && fn.parameters.length === node.arguments.length) {
      const inner = new Map(env);
      fn.parameters.forEach((p, k) => ts.isIdentifier(p.name) && inner.set(p.name.text, rec(node.arguments[k])));
      return pathsOf(fn.body, inner, depth + 1);
    }
  }
  return [placeholder(node)];
}

// A ${…} inside a template: a path segment as a placeholder, unless it is a
// path piece itself (a constant, a condition between two paths).
function part(e, env, depth) {
  const ps = pathsOf(e, env, depth + 1);
  return ps.map((p) => (p.startsWith("{") || p.startsWith("/") || /^[\w./?=&-]*$/.test(p) ? p : placeholder(e)));
}

function constInit(id) {
  const sym = checker.getSymbolAtLocation(id);
  const d = sym?.valueDeclaration;
  if (d && ts.isVariableDeclaration(d) && d.initializer && (ts.getCombinedNodeFlags(d) & ts.NodeFlags.Const)) return d.initializer;
  return null;
}

function placeholder(e) {
  // q({ a: 1 }) builds a query string.
  if (ts.isCallExpression(e) && ts.isIdentifier(e.expression) && e.expression.text === "q") return "{?query}";
  const txt = e.getText().replace(/\s+/g, " ");
  const m = txt.match(/^(?:encodeURIComponent|enc)\((.*)\)$/);
  return `{${(m ? m[1] : txt).slice(0, 60)}}`;
}

function unwrapPromise(t) {
  const s = t.getSymbol();
  if (s && s.getName() === "Promise") {
    const args = checker.getTypeArguments(t);
    if (args.length) return args[0];
  }
  return t;
}

const routes = {};
let calls = 0;
for (const sf of program.getSourceFiles()) {
  if (sf.isDeclarationFile || !sf.fileName.startsWith(join(root, "src"))) continue;
  const file = relative(root, sf.fileName);
  const visit = (node) => {
    if (ts.isCallExpression(node) && ts.isPropertyAccessExpression(node.expression) &&
        node.expression.name.text === "get" && ts.isIdentifier(node.expression.expression) &&
        node.expression.expression.text === "api" && node.arguments.length >= 1) {
      calls++;
      const line = sf.getLineAndCharacterOfPosition(node.getStart()).line + 1;
      const where = `${file}:${line}`;
      const sig = checker.getResolvedSignature(node);
      const t = sig ? unwrapPromise(checker.getReturnTypeOfSignature(sig)) : null;
      const s = t ? schema(t) : { k: "any" };
      for (const raw of new Set(pathsOf(node.arguments[0]))) {
        if (!raw.startsWith("/api/")) { warnings.push(`${where}: path not understood: ${raw}`); continue; }
        const qi = raw.search(/\?|\{\?query\}/);
        const [path, query] = qi < 0 ? [raw, ""] : [raw.slice(0, qi), raw.slice(qi)];
        const r = (routes[path] ||= { uses: [] });
        r.uses.push({ where, query, schema: s });
      }
    }
    ts.forEachChild(node, visit);
  };
  visit(sf);
}

const out = { generated: "frontend/scripts/api-contracts.mjs", calls, routes: {}, defs };
for (const p of Object.keys(routes).sort()) out.routes[p] = routes[p];
const typed = Object.values(routes).flatMap((r) => r.uses).filter((u) => u.schema.k !== "any").length;
const dest = process.argv[2];
if (dest) writeFileSync(dest, JSON.stringify(out, null, 1) + "\n");
else process.stdout.write(JSON.stringify(out, null, 1) + "\n");
console.error(`api-contracts: ${calls} api.get calls, ${Object.keys(routes).length} routes, ${typed} typed, ${Object.keys(defs).length} named types`);
for (const w of warnings) console.error(`  warning: ${w}`);
