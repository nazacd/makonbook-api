// Checks the panel's translations (src/i18n), run by `npm run lint`:
//
// - every phrase given to t(), tn(), tx() or msg() as a literal has its
//   Russian and its Uzbek, with the same {placeholders};
// - a phrase counted with tn() has Russian's one, few and many;
// - no dictionary keeps a phrase the code no longer uses, and no phrase is in
//   two dictionaries;
// - no text is written straight into the page (JSX text, a string in braces,
//   or a title, label or placeholder given as a string) without t();
// - translations keep the house rules: no " · " or em dash between words,
//   and Uzbek writes oʻ and gʻ with ʻ (U+02BB) and the apostrophe as ʼ.
//
// `node scripts/i18n-check.mjs src/results src/i18n/dict/results.ts` reports
// only what is under those paths. A line that must stay as it is carries an
// `i18n-ignore` comment on it or just above it.

import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join, relative, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
import ts from 'typescript';

const root = fileURLToPath(new URL('..', import.meta.url));
const src = join(root, 'src');
const dictDir = join(src, 'i18n', 'dict');
const only = process.argv.slice(2).map((p) => p.replace(/\/+$/, ''));

const rel = (f) => relative(root, f).split(sep).join('/');
const errors = [];
const warnings = [];
const report = (list, file, line, text) => {
  const where = rel(file);
  if (only.length && !only.some((p) => where === p || where.startsWith(p + '/'))) return;
  list.push(`${where}:${line}: ${text}`);
};

function walk(dir) {
  return readdirSync(dir).flatMap((name) => {
    const p = join(dir, name);
    return statSync(p).isDirectory() ? walk(p) : [p];
  });
}

// Not the panel's words: the generated contract, the question pictures'
// page (test content), and the dictionaries themselves.
const skip = (f) => f.endsWith('schema.d.ts') || f.startsWith(join(src, 'card') + sep) || f.startsWith(dictDir + sep);
const files = walk(src).filter((f) => /\.tsx?$/.test(f) && !skip(f));

const parse = (f) => ts.createSourceFile(f, readFileSync(f, 'utf8'), ts.ScriptTarget.Latest, true, f.endsWith('.tsx') ? ts.ScriptKind.TSX : ts.ScriptKind.TS);
const lineOf = (sf, node) => sf.getLineAndCharacterOfPosition(node.getStart(sf)).line + 1;

// Words that read the same in every language.
const KEEP = new Set(['SAT', 'R&W', 'RW', 'SATMAKON', 'HolliHop', 'CEO', 'IT', 'PDF', 'LaTeX', 'TeX', 'Claude', 'Telegram', 'Google', 'ID', 'OK', 'CSV', 'URL', 'AP', 'IELTS', 'UZS', 'Desmos', 'Bluebook', 'EN', 'RU', 'UZ', 'A', 'B', 'C', 'D', 'E', 'F', 'Q', 'x', 'vs']);
const needsWords = (s) => {
  const words = s.match(/[\p{L}][\p{L}&'’]*/gu) ?? [];
  return words.some((w) => !KEEP.has(w));
};

const ignored = (sf, node) => {
  const text = sf.getFullText();
  const line = lineOf(sf, node);
  const lines = text.split('\n');
  return [line - 1, line - 2].some((i) => i >= 0 && (lines[i] ?? '').includes('i18n-ignore'));
};

const ATTRS = new Set(['title', 'aria-label', 'placeholder', 'alt', 'label', 'help', 'hint', 'note', 'caption', 'empty', 'heading', 'subtitle', 'description', 'confirm']);
const FUNCS = new Set(['t', 'tn', 'tx', 'msg']);

/** key -> { file, line, english forms, plural } */
const used = new Map();
const use = (sf, node, key, forms, plural) => {
  if (!used.has(key)) used.set(key, { file: sf.fileName, line: lineOf(sf, node), forms, plural });
  else if (plural) used.get(key).plural = true;
};

const literal = (n) => (n && (ts.isStringLiteral(n) || ts.isNoSubstitutionTemplateLiteral(n)) ? n.text : null);

// The strings an expression puts on the page as they are: itself, either side
// of a conditional, the right of || ?? &&, a template's text. Not a call's
// arguments: those are the call's business.
function shown(node, out) {
  if (!node) return out;
  if (ts.isParenthesizedExpression(node) || ts.isAsExpression(node)) return shown(node.expression, out);
  if (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node)) out.push([node, node.text]);
  else if (ts.isTemplateExpression(node)) {
    out.push([node, [node.head.text, ...node.templateSpans.map((s) => s.literal.text)].join(' ')]);
    for (const s of node.templateSpans) shown(s.expression, out);
  } else if (ts.isConditionalExpression(node)) {
    shown(node.whenTrue, out);
    shown(node.whenFalse, out);
  } else if (ts.isBinaryExpression(node) && [ts.SyntaxKind.BarBarToken, ts.SyntaxKind.QuestionQuestionToken, ts.SyntaxKind.AmpersandAmpersandToken, ts.SyntaxKind.PlusToken].includes(node.operatorToken.kind)) {
    if (node.operatorToken.kind === ts.SyntaxKind.PlusToken) shown(node.left, out);
    shown(node.right, out);
  }
  return out;
}

for (const f of files) {
  const sf = parse(f);
  const visit = (node) => {
    if (ts.isCallExpression(node) && ts.isIdentifier(node.expression) && FUNCS.has(node.expression.text)) {
      const fn = node.expression.text;
      if (fn === 'tn') {
        const one = literal(node.arguments[1]);
        const other = literal(node.arguments[2]);
        if (one === null || other === null) report(errors, f, lineOf(sf, node), 'tn() needs its two English forms as plain strings');
        else use(sf, node, one, [one, other], true);
      } else {
        const a = node.arguments[0];
        const key = literal(a);
        if (key !== null) use(sf, node, key, [key], false);
        else if (a && ts.isTemplateExpression(a)) report(errors, f, lineOf(sf, node), `${fn}() with \${…}: write {placeholders} and pass the values`);
        // Anything else is a phrase marked with msg() where it was written.
      }
    }
    if (ts.isJsxText(node)) {
      const text = node.text.replace(/\s+/g, ' ').trim();
      if (text && needsWords(text) && !ignored(sf, node)) report(errors, f, lineOf(sf, node), `text not translated: "${text.slice(0, 70)}"`);
    }
    if (ts.isJsxExpression(node) && node.expression) {
      const p = node.parent;
      const child = ts.isJsxElement(p) || ts.isJsxFragment(p);
      const attr = ts.isJsxAttribute(p) && ATTRS.has(p.name.getText(sf));
      if ((child || attr) && !ignored(sf, node)) {
        for (const [n, s] of shown(node.expression, [])) {
          if (needsWords(s)) report(errors, f, lineOf(sf, n), `text not translated: "${s.slice(0, 70)}"`);
        }
      }
    }
    if (ts.isJsxAttribute(node) && ATTRS.has(node.name.getText(sf)) && node.initializer && ts.isStringLiteral(node.initializer)) {
      const s = node.initializer.text;
      if (needsWords(s) && !ignored(sf, node)) report(errors, f, lineOf(sf, node), `${node.name.getText(sf)}="${s.slice(0, 60)}" not translated`);
    }
    ts.forEachChild(node, visit);
  };
  visit(sf);
}

// The dictionaries: `export const ru: Dict = { … }` and `uz` in each file.
const dict = { ru: new Map(), uz: new Map() };
for (const f of readdirSync(dictDir).filter((n) => n.endsWith('.ts') && n !== 'index.ts').map((n) => join(dictDir, n))) {
  const sf = parse(f);
  for (const st of sf.statements) {
    if (!ts.isVariableStatement(st)) continue;
    for (const d of st.declarationList.declarations) {
      const l = d.name.getText(sf);
      if (!(l in dict) || !d.initializer || !ts.isObjectLiteralExpression(d.initializer)) continue;
      for (const p of d.initializer.properties) {
        if (!ts.isPropertyAssignment(p)) {
          report(errors, f, lineOf(sf, p), 'a dictionary holds only "English": translation');
          continue;
        }
        const key = literal(p.name) ?? (ts.isIdentifier(p.name) ? p.name.text : null);
        if (key === null) continue;
        let value = literal(p.initializer);
        if (value === null && ts.isObjectLiteralExpression(p.initializer)) {
          value = {};
          for (const q of p.initializer.properties) {
            if (ts.isPropertyAssignment(q)) value[q.name.getText(sf)] = literal(q.initializer) ?? '';
          }
        }
        if (value === null) {
          report(errors, f, lineOf(sf, p), `"${key}": a translation is a plain string`);
          continue;
        }
        const was = dict[l].get(key);
        if (was) report(errors, f, lineOf(sf, p), `"${key}" is also in ${rel(was.file)}: keep one, in common.ts if both areas use it`);
        dict[l].set(key, { value, file: f, line: lineOf(sf, p) });
      }
    }
  }
}

const holes = (s) => [...s.matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort().join(',');
const english = (k) => k.replace(/\|[a-z][a-z -]*$/, '');

for (const [key, u] of used) {
  const want = new Set(u.forms.map((s) => holes(english(s))));
  for (const l of ['ru', 'uz']) {
    const d = dict[l].get(key);
    if (!d) {
      report(errors, u.file, u.line, `no ${l === 'ru' ? 'Russian' : 'Uzbek'} for "${key}"`);
      continue;
    }
    const forms = typeof d.value === 'string' ? [d.value] : Object.values(d.value);
    if (typeof d.value !== 'string' && !u.plural) report(errors, d.file, d.line, `"${key}" is used with t(), so its translation is one string`);
    if (l === 'ru' && u.plural && (typeof d.value === 'string' || !d.value.one || !d.value.few || !d.value.many)) {
      if (holes(english(key)).includes('n')) report(errors, d.file, d.line, `"${key}" is counted: give Russian's one, few and many`);
    }
    for (const s of forms) {
      // A counted phrase may leave the number out of a form ("один раз").
      const h = holes(s);
      const ok = want.has(h) || (u.plural && [...want].some((w) => w.split(',').filter((x) => x !== 'n').join(',') === h));
      if (!ok) report(errors, d.file, d.line, `"${key}": the ${l} translation's {placeholders} (${h || 'none'}) differ from the English (${[...want].join(' / ') || 'none'})`);
      if (/ · |—/.test(s)) report(errors, d.file, d.line, `"${key}": no " · " or em dash between words; use a comma or plain words`);
      if (l === 'uz' && /[oOgG]['‘’`]|[\p{L}]['’`][\p{L}]/u.test(s)) report(errors, d.file, d.line, `"${key}": Uzbek writes oʻ and gʻ with ʻ (U+02BB) and the apostrophe as ʼ (U+02BC)`);
      if (l === 'ru' && !/[А-Яа-яЁё]/.test(s) && needsWords(s)) report(warnings, d.file, d.line, `"${key}": the Russian has no Russian words`);
    }
  }
}

for (const l of ['ru', 'uz']) {
  for (const [key, d] of dict[l]) {
    if (!used.has(key)) report(errors, d.file, d.line, `"${key}" (${l}) is not used: remove it`);
  }
}

for (const w of warnings) console.warn(`warning: ${w}`);
for (const e of errors) console.error(e);
if (errors.length) {
  console.error(`\ni18n: ${errors.length} problem${errors.length === 1 ? '' : 's'}.`);
  process.exit(1);
}
console.log(`i18n: ${used.size} phrases, all in Russian and Uzbek.`);
