import type { ExamKeyItem } from '../api/hooks';

// Right and wrong as the API grades a paper (internal/practice/scoring.go,
// PackageQuestion.Correct): the letter for a multiple-choice question; for
// a grid-in, one of the accepted forms or the same number (0.5, .5 and 1/2
// are one answer). The sheet shows it as a preview; the API grades on save.

export type Mark = 'right' | 'wrong' | 'skipped';

const NUMBER = /^-?(\d+(\.\d*)?|\.\d+)(\/\d+)?$/;

type Ratio = { n: bigint; d: bigint };

/** A grid-in answer as a fraction: an integer, a decimal or a fraction. */
function parseNumber(s: string): Ratio | null {
  s = s.trim().replace(/−/g, '-');
  if (!NUMBER.test(s)) return null;
  const [num = '', den] = s.split('/');
  const negative = num.startsWith('-');
  const [whole = '', frac = ''] = num.replace('-', '').split('.');
  const n = BigInt((whole || '0') + frac);
  let d = 10n ** BigInt(frac.length);
  if (den !== undefined) {
    const by = BigInt(den);
    if (by === 0n) return null;
    d *= by;
  }
  return { n: negative ? -n : n, d };
}

const normalize = (s: string) => s.trim().replace(/\s/g, '').replace(/−/g, '-');

export function isCorrect(k: ExamKeyItem, answer: string): boolean {
  const given = answer.trim();
  if (!given) return false;
  if (k.type === 'mcq') return k.correct != null && given.toUpperCase() === k.correct.toUpperCase();
  const value = parseNumber(given);
  return k.accepted.some((a) => {
    if (normalize(a) === normalize(given)) return true;
    const want = parseNumber(a);
    return want != null && value != null && want.n * value.d === value.n * want.d;
  });
}

/** A question's mark for an answer. */
export function markOf(k: ExamKeyItem, answer: string | undefined): Mark {
  if (!answer?.trim()) return 'skipped';
  return isCorrect(k, answer) ? 'right' : 'wrong';
}

/** What the key says, as the sheet shows it under a wrong answer. */
export function keyText(k: ExamKeyItem): string {
  return k.type === 'mcq' ? (k.correct ?? '') : (k.accepted[0] ?? '');
}
