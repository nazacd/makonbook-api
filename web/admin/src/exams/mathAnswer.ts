// A grid-in answer is typed in a math field (MathLive: / makes a fraction,
// sqrt a root, ^ a power, pi π, as in Desmos) and kept as plain text, which
// is what the API grades (internal/practice/scoring.go: the accepted forms,
// or the same number): \frac{3}{4} is kept as 3/4, -\frac{3}{4} as -3/4,
// \sqrt{3} as √3, \frac{x+1}{2} as (x+1)/2. plainToLatex reads it back into
// the field, so a typed answer survives the round trip.

const SYMBOLS: Record<string, string> = {
  pi: 'π',
  theta: 'θ',
  cdot: '*',
  times: '*',
  div: '/',
  infty: '∞',
  le: '≤',
  leq: '≤',
  ge: '≥',
  geq: '≥',
  ne: '≠',
  neq: '≠',
  pm: '±',
  degree: '°',
  circ: '°',
  lbrace: '{',
  rbrace: '}',
  vert: '|',
  lvert: '|',
  rvert: '|',
  '%': '%',
  '{': '{',
  '}': '}',
};
const SPACES = new Set([',', ';', ':', '!', ' ', 'quad', 'qquad', 'displaystyle', 'textstyle']);
const TEXT = new Set(['text', 'textrm', 'mathrm', 'operatorname', 'mathit', 'mathbf', 'mathsf', 'boldsymbol']);

/** A number, a letter, π or the root of one of them: written bare beside / and ^. */
const SIMPLE = /^-?(\d*[.,]?\d+|\d+[.,]?|[a-zA-Zπθ]|√(\d*[.,]?\d+|[a-zA-Zπθ]))$/;
const wrap = (s: string) => (SIMPLE.test(s) ? s : `(${s})`);

/** The plain text of a math field's LaTeX. */
export function latexToPlain(latex: string): string {
  let i = 0;

  const group = (): string => {
    while (latex[i] === ' ') i++;
    if (latex[i] === '{') {
      i++;
      const s = seq('}');
      i++;
      return s;
    }
    return token();
  };
  const seq = (end?: string): string => {
    let out = '';
    while (i < latex.length && latex[i] !== end) {
      // A whole number before a fraction of numbers stays apart: 1 1/2, not 11/2.
      const frac = /^\\[dt]?frac/.test(latex.slice(i));
      const t = token();
      if (frac && /\d$/.test(out) && /^\(?-?\d/.test(t)) out += ' ';
      out += t;
    }
    return out;
  };
  const token = (): string => {
    const ch = latex[i] ?? '';
    if (ch === '\\') {
      i++;
      const m = /^[a-zA-Z]+/.exec(latex.slice(i));
      const name = m ? m[0] : (latex[i] ?? '');
      i += name.length || 1;
      if (name === 'frac' || name === 'dfrac' || name === 'tfrac') {
        const a = group();
        const b = group();
        return `${wrap(a)}/${wrap(b)}`;
      }
      if (name === 'sqrt') {
        let index = '';
        if (latex[i] === '[') {
          const j = latex.indexOf(']', i);
          index = latexToPlain(latex.slice(i + 1, j < 0 ? latex.length : j));
          i = j < 0 ? latex.length : j + 1;
        }
        const x = group();
        return index ? `${wrap(x)}^(1/${index})` : `√${wrap(x)}`;
      }
      if (name === 'placeholder') {
        if (latex[i] === '[') i = Math.max(i, latex.indexOf(']', i) + 1);
        group();
        return '';
      }
      if (TEXT.has(name)) return group();
      if (name === 'left' || name === 'right') {
        if (latex[i] === '\\') {
          i++;
          const d = /^[a-zA-Z]+/.exec(latex.slice(i))?.[0] ?? latex[i] ?? '';
          i += d.length || 1;
          return SYMBOLS[d] ?? '';
        }
        const d = latex[i] ?? '';
        i++;
        return d === '.' ? '' : d;
      }
      if (SPACES.has(name)) return '';
      return SYMBOLS[name] ?? name;
    }
    if (ch === '{') {
      i++;
      const s = seq('}');
      i++;
      return s;
    }
    if (ch === '^' || ch === '_') {
      i++;
      return `${ch}${wrap(group())}`;
    }
    i++;
    if (ch === '~' || ch === ' ') return '';
    return ch === '−' ? '-' : ch;
  };
  return seq().trim();
}

// ---- Plain text back into LaTeX ----

type Node = { tex: string; paren?: string; neg?: boolean };

const BACK: Record<string, string> = { π: '\\pi ', θ: '\\theta ', '*': '\\cdot ', '≤': '\\le ', '≥': '\\ge ', '≠': '\\ne ', '∞': '\\infty ', '±': '\\pm ', '°': '\\degree ', '%': '\\%', '{': '\\{', '}': '\\}' };
const STOP = new Set(['+', '-', '=', '<', '>', '≤', '≥', '≠', '±', ')', ',']);

/** The LaTeX a math field shows for a plain answer. */
export function plainToLatex(plain: string): string {
  const s = plain.replace(/−/g, '-');
  let i = 0;
  const inner = (n: Node) => n.paren ?? n.tex;

  const atom = (): Node | null => {
    const ch = s[i];
    if (ch === undefined) return null;
    const num = /^(\d*\.?\d+|\d+\.?)/.exec(s.slice(i));
    if (num) {
      i += num[0].length;
      return { tex: num[0] };
    }
    if (ch === '√') {
      i++;
      const x = power();
      return { tex: `\\sqrt{${x ? inner(x) : ''}}` };
    }
    if (ch === '(') {
      i++;
      const e = sum();
      if (s[i] === ')') i++;
      return { tex: `\\left(${e}\\right)`, paren: e };
    }
    if (STOP.has(ch) || ch === '/' || ch === '^' || ch === ' ') return null;
    i++;
    return { tex: BACK[ch] ?? ch };
  };
  const power = (): Node | null => {
    const a = atom();
    if (!a) return null;
    if (s[i] === '^' || s[i] === '_') {
      const op = s[i];
      i++;
      const b = atom();
      return { tex: `${a.tex}${op}{${b ? inner(b) : ''}}` };
    }
    return a;
  };
  const unary = (): Node | null => {
    if (s[i] === '-') {
      i++;
      const x = unary();
      return x ? { tex: `-${x.tex}`, neg: true, paren: x.paren ? `-${x.tex}` : undefined } : { tex: '-' };
    }
    return power();
  };
  const product = (): string => {
    const factors: Node[] = [];
    for (;;) {
      if (s[i] === ' ') {
        i++;
        continue;
      }
      if (s[i] === '/' && factors.length) {
        i++;
        const top = factors.pop()!;
        const den = unary();
        const neg = top.neg && !top.paren;
        const num = neg ? top.tex.slice(1) : inner(top);
        factors.push({ tex: `${neg ? '-' : ''}\\frac{${num}}{${den ? inner(den) : ''}}` });
        continue;
      }
      if (s[i] === '*') {
        i++;
        factors.push({ tex: '\\cdot ' });
        continue;
      }
      // A minus after a factor ends the product: 3-1 is a subtraction.
      if (factors.length && s[i] === '-') break;
      const f = unary();
      if (!f) break;
      factors.push(f);
    }
    return factors.map((f) => f.tex).join('');
  };
  const sum = (): string => {
    let out = product();
    while (i < s.length && s[i] !== ')') {
      const ch = s[i]!;
      if (STOP.has(ch)) {
        i++;
        out += BACK[ch] ?? ch;
        out += product();
      } else {
        // Anything this reader doesn't know goes through as it is.
        i++;
        out += BACK[ch] ?? ch;
      }
    }
    return out;
  };
  let out = '';
  while (i < s.length) {
    out += sum();
    if (s[i] === ')') {
      out += ')';
      i++;
    }
  }
  return out;
}
