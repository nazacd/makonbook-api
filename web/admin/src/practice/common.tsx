import type { QuestionSummary } from '../api/hooks';
import { msg, t } from '../i18n';

type Place = QuestionSummary['places'][number];

/** A subject's name, marked for translation: show it with t(SUBJECT[s]) (or subjectName). */
export const SUBJECT: Record<string, string> = { english: msg('R&W'), math: msg('Math') };

/** "R&W", "Математика"; an unknown subject as it is. */
export function subjectName(subject: string): string {
  const name = SUBJECT[subject];
  return name ? t(name) : subject;
}

/** "DAY12, R&W M2 #14" */
export function placeLabel(p: Place, withTest = true): string {
  const vars = { test: p.test, subject: subjectName(p.subject), module: p.module, position: p.position };
  return withTest ? t('{test}, {subject} M{module} #{position}', vars) : t('{subject} M{module} #{position}', vars);
}

const RISK: Record<string, { label: string; tone: string; help: string }> = {
  red: { label: msg('Red'), tone: 'danger', help: msg('The AI found a real problem (wrong key, broken or ambiguous question): a teacher decides.') },
  yellow: { label: msg('Yellow'), tone: 'warning', help: msg('A solver disagreed or wasn’t sure, or a smaller problem was found.') },
  green: { label: msg('Green'), tone: 'success', help: msg('Both blind solvers agreed with the key; nothing important found.') },
};

/** "Red", "Красный"; an unknown risk as it is. */
export function riskName(risk: string): string {
  const r = RISK[risk];
  return r ? t(r.label) : risk;
}

export function RiskChip({ risk }: { risk: string | null | undefined }) {
  if (!risk) return null;
  const r = RISK[risk];
  return (
    <span className={`chip ${r?.tone ?? ''}`} title={r ? t(r.help) : ''}>
      {riskName(risk)}
    </span>
  );
}

const STATUS: Record<string, { label: string; tone: string }> = {
  draft: { label: msg('Draft'), tone: 'plain' },
  review: { label: msg('In review'), tone: 'plain' },
  approved: { label: msg('Approved'), tone: 'success' },
};

export function StatusChip({ status, auto }: { status: string; auto?: boolean }) {
  const s = STATUS[status];
  return (
    <span className={`chip ${s?.tone ?? 'plain'}`} title={auto ? t('Approved automatically: its AI review was green') : undefined}>
      {auto && status === 'approved' ? t('Approved by AI review') : s ? t(s.label) : status}
    </span>
  );
}

/** Other tests that use the question too. */
export function AlsoIn({ places, test }: { places: Place[]; test?: string }) {
  const others = places.filter((p) => p.test !== test);
  if (others.length === 0) return null;
  return <div className="small faint">{t('Also in {list}', { list: others.map((p) => placeLabel(p)).join(', ') })}</div>;
}
