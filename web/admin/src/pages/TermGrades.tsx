import { GraduationCap } from 'lucide-react';
import { useState } from 'react';

import { describe } from '../api/client';
import { useSaveTermGrades, useTermGrades, type TermGradeSheet } from '../api/hooks';
import { Empty, Loading, ErrorNotice, Notice, PageIcon } from '../components/ui';
import { GroupPicker } from '../exams/GroupPicker';
import { t, tn } from '../i18n';
import { dateTime, schoolToday, shortDate } from '../lib/dates';
import { useNow } from '../lib/now';

// Term grades entered by hand (spec 30): the mid-term and final results of an
// exam sat outside the platform. An exam set in the panel gives its own
// results; both count in the course grades (spec 40). Students and parents
// read them.

type Term = 'midterm' | 'final';

/** The academic years around a date: it starts in September. */
function years(today: string): string[] {
  const y = Number(today.slice(0, 4));
  const start = Number(today.slice(5, 7)) >= 9 ? y : y - 1;
  return [start + 1, start, start - 1].map((s) => `${s}/${s + 1}`);
}

export function TermGradesPage() {
  const today = schoolToday(new Date(useNow()));
  const [groupId, setGroupId] = useState<number | undefined>(undefined);
  const [year, setYear] = useState(() => years(today)[1]!);
  const [term, setTerm] = useState<Term>('midterm');
  const chosen = groupId;
  const sheet = useTermGrades(chosen, year, term);

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={GraduationCap} />
            {t('Entered by hand')}
          </h1>
          <p className="muted">
            {t('Mid-term and final results of exams sat outside the platform. An exam set here gives its own results. Both count in the grades; students see them on their Rating page, parents in the app.')}
          </p>
        </div>
        <div className="toolbar">
          <GroupPicker value={chosen} onChange={setGroupId} />
          <select className="select" value={year} onChange={(e) => setYear(e.target.value)} aria-label={t('Academic year')}>
            {years(today).map((y) => (
              <option key={y} value={y}>
                {y}
              </option>
            ))}
          </select>
          <div className="seg" role="tablist" aria-label={t('Term')}>
            {(['midterm', 'final'] as const).map((k) => (
              <button key={k} role="tab" aria-selected={term === k} className={term === k ? 'on' : ''} onClick={() => setTerm(k)}>
                {k === 'midterm' ? t('Mid-term') : t('Final')}
              </button>
            ))}
          </div>
        </div>
      </div>

      {chosen === undefined ? (
        <Empty>{t('Choose a group to enter its grades.')}</Empty>
      ) : sheet.isPending ? (
        <Loading />
      ) : sheet.isError ? (
        <ErrorNotice error={sheet.error} title={t('Couldn’t load the grades')} />
      ) : (
        <Sheet key={`${chosen}:${year}:${term}:${sheet.dataUpdatedAt}`} sheet={sheet.data} today={today} />
      )}
    </div>
  );
}

function Sheet({ sheet, today }: { sheet: TermGradeSheet; today: string }) {
  const save = useSaveTermGrades();
  const first = sheet.students.find((s) => s.score !== null);
  const [maximum, setMaximum] = useState(first?.maximum ?? 100);
  const [awardedOn, setAwardedOn] = useState(first?.awarded_on ?? today);
  const [scores, setScores] = useState<Record<number, string>>(() => Object.fromEntries(sheet.students.map((s) => [s.client_id, s.score === null ? '' : String(s.score)])));

  const parsed = (id: number): number | null | 'bad' => {
    const raw = (scores[id] ?? '').trim().replace(',', '.');
    if (raw === '') return null;
    const n = Number(raw);
    return Number.isNaN(n) || n < 0 || n > maximum ? 'bad' : n;
  };
  const before = (s: TermGradeSheet['students'][number]) => (s.maximum === maximum && s.awarded_on === awardedOn ? s.score : undefined);
  const changed = sheet.students.filter((s) => {
    const now = parsed(s.client_id);
    return now !== 'bad' && now !== before(s) && !(now === null && s.score === null);
  });
  const bad = sheet.students.filter((s) => parsed(s.client_id) === 'bad');
  const entered = sheet.students.filter((s) => parsed(s.client_id) !== null).length;

  if (sheet.students.length === 0) return <Empty>{t('Nobody is in this group now.')}</Empty>;
  return (
    <form
      className="stack"
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate({ group_id: sheet.group.id, academic_year: sheet.academic_year, term: sheet.term, maximum, awarded_on: awardedOn, grades: changed.map((s) => ({ client_id: s.client_id, score: parsed(s.client_id) as number | null })) });
      }}>
      <div className="card toolbar" style={{ gap: 16, flexWrap: 'wrap' }}>
        <strong>{sheet.group.name}</strong>
        <label className="toolbar" style={{ gap: 6 }}>
          <span className="small muted">{t('Out of')}</span>
          <input className="input" style={{ width: 90, textAlign: 'right' }} type="number" min={1} max={1600} value={maximum} onChange={(e) => setMaximum(Math.max(1, Math.min(1600, Number(e.target.value) || 1)))} />
        </label>
        <label className="toolbar" style={{ gap: 6 }}>
          <span className="small muted">{t('Awarded on')}</span>
          <input className="input" type="date" max={today} value={awardedOn} onChange={(e) => e.target.value && setAwardedOn(e.target.value)} />
        </label>
        <span className="small muted" style={{ marginLeft: 'auto' }}>
          {t('{n} of {total} entered', { n: entered, total: sheet.students.length })}
        </span>
      </div>
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>{t('Student')}</th>
              <th className="num">{t('Score')}</th>
              <th className="num">{t('Percent')}</th>
              <th>{t('Entered')}</th>
            </tr>
          </thead>
          <tbody>
            {sheet.students.map((s) => {
              const now = parsed(s.client_id);
              return (
                <tr key={s.client_id}>
                  <td>
                    {s.last_name} {s.first_name}
                  </td>
                  <td className="num">
                    <input
                      className="input"
                      style={{ width: 96, textAlign: 'right', borderColor: now === 'bad' ? 'var(--danger)' : undefined }}
                      inputMode="decimal"
                      placeholder="–"
                      aria-label={t('Score of {name}', { name: `${s.first_name} ${s.last_name}` })}
                      aria-invalid={now === 'bad'}
                      value={scores[s.client_id] ?? ''}
                      onChange={(e) => setScores({ ...scores, [s.client_id]: e.target.value })}
                    />
                  </td>
                  <td className="num">{typeof now === 'number' ? `${Math.round((now * 100) / maximum)}%` : <span className="faint">–</span>}</td>
                  <td className="small faint">
                    {s.updated_by
                      ? [s.updated_by, dateTime(s.updated_at!), s.awarded_on && t('awarded {date}', { date: shortDate(s.awarded_on) })].filter(Boolean).join(', ')
                      : t('Not yet')}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      {save.isError && (
        <Notice tone="error" title={t('Couldn’t save')}>
          {describe(save.error)}
        </Notice>
      )}
      <div className="toolbar" style={{ justifyContent: 'space-between' }}>
        <span className="small muted">
          {bad.length > 0
            ? tn(bad.length, '{n} score isn’t a number from 0 to {max}.', '{n} scores aren’t a number from 0 to {max}.', { max: maximum })
            : save.isSuccess && changed.length === 0
              ? t('Saved')
              : t('An empty score takes a grade away.')}
        </span>
        <button className="btn" disabled={changed.length === 0 || bad.length > 0 || save.isPending}>
          {save.isPending ? t('Saving…') : changed.length > 0 ? tn(changed.length, 'Save {n} grade', 'Save {n} grades') : t('Save')}
        </button>
      </div>
    </form>
  );
}
