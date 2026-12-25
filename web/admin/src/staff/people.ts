import type { Employee } from '../api/hooks';

// How the employees' list reads (spec 44). The office's staff list writes
// positions in capitals ("ACADEMIC SUPPORT / AFTERNOON INTERN"); the panel
// shows them in sentence case, the parts after a comma ("Academic support,
// afternoon, intern"). The data itself is never translated, only its casing.

/** Words that stay in capitals inside a position. */
const UPPER = new Set(['SAT', 'IELTS', 'AP', 'IT', 'HR', 'CEO', 'COO', 'CFO', 'CTO', 'CMO', 'SMM', 'PR', 'QA', 'UI', 'UX', 'CRM', 'ID', 'MAKON']);
/** Words that keep their capital letter. */
const PROPER: Record<string, string> = { ENGLISH: 'English', RUSSIAN: 'Russian', UZBEK: 'Uzbek', HOLLIHOP: 'HolliHop', SATMAKON: 'SATMAKON' };

const norm = (s: string) => s.replace(/\s+/g, ' ').trim();

/** A position's parts, split at "/", ",", ";", "|" or a dash, with an intern after the rest a part of its own. */
const partsOf = (s: string) =>
  norm(s)
    .split(/\s*[/,;|\u2013\u2014]\s*|\s+-\s+/)
    .flatMap((p) => {
      const m = /^(.+?)\s+(INTERNS?)$/i.exec(p);
      return m ? [m[1]!, m[2]!] : [p];
    })
    .filter(Boolean);

/**
 * A position for reading: one in capitals in sentence case, its parts after
 * a comma; one typed in ordinary letters stays as it is.
 */
export function positionText(raw: string): string {
  const s = norm(raw);
  if (!s || /\p{Ll}/u.test(s)) return s;
  const word = (w: string) => {
    const letters = w.replace(/[^\p{L}]/gu, '');
    if (UPPER.has(letters)) return w;
    if (PROPER[letters]) return w.replace(letters, PROPER[letters]!);
    return w.toLowerCase();
  };
  const out = partsOf(s)
    .map((p) => p.split(' ').map(word).join(' '))
    .join(', ');
  return out.charAt(0).toUpperCase() + out.slice(1);
}

/** The employee's position as the list has it, else as HolliHop does. */
export function positionOf(e: Employee): string {
  return norm(e.position) || norm(e.hollihop_employee?.position ?? '');
}

export type Group = 'teachers' | 'support' | 'office';

/**
 * Teachers (a teacher or head teacher, an intern or not, or joined to a
 * teacher with no position), support (academic support) or the office
 * (everyone else).
 */
export function groupOf(e: Employee): Group {
  const p = positionOf(e).toUpperCase();
  if (p.startsWith('ACADEMIC SUPPORT')) return 'support';
  const head = partsOf(p)[0] ?? '';
  if (head === 'TEACHER' || head === 'HEAD TEACHER' || (!p && e.teacher)) return 'teachers';
  return 'office';
}

/** An intern, whatever their group. */
export const isIntern = (e: Employee) => /\bINTERN(S|SHIP)?\b/.test(positionOf(e).toUpperCase());

/** "+998 90 123 45 67" for an Uzbek number kept as +998901234567; any other as it is. */
export function phoneText(phone: string): string {
  const m = /^\+998(\d{2})(\d{3})(\d{2})(\d{2})$/.exec(phone);
  return m ? `+998 ${m[1]} ${m[2]} ${m[3]} ${m[4]}` : phone;
}
