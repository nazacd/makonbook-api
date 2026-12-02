import { GraduationCap } from 'lucide-react';
import { useState } from 'react';

import { describe } from '../api/client';
import { useRatingGroups, useSaveTermGrades, useTermGrades, type TermGradeSheet } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, OfficeSelect, PageIcon, useOfficeParam } from '../components/ui';
import { dateTime, schoolToday, shortDate } from '../lib/dates';
import { useNow } from '../lib/now';

// Term grades (spec 30): the official mid-term and final results of a group,
// entered by hand. Students and parents read them; nothing is worked out.

type Term = 'midterm' | 'final';

/** The academic years around a date: it starts in September. */
function years(today: string): string[] {
  const y = Number(today.slice(0, 4));
  const start = Number(today.slice(5, 7)) >= 9 ? y : y - 1;
  return [start + 1, start, start - 1].map((s) => `${s}/${s + 1}`);
}

export function TermGradesPage() {
  const today = schoolToday(new Date(useNow()));
  const [officeId, setOfficeId] = useOfficeParam();
  const groups = useRatingGroups(officeId);
  const [groupId, setGroupId] = useState<number | undefined>(undefined);
  const [year, setYear] = useState(() => years(today)[1]!);
  const [term, setTerm] = useState<Term>('midterm');
  const list = groups.data?.groups ?? [];
  const chosen = list.some((g) => g.id === groupId) ? groupId : undefined;
  const sheet = useTermGrades(chosen, year, term);

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={GraduationCap} />
            Term grades
          </h1>
          <p className="muted">The official mid-term and final results. Students see theirs on their Rating page, parents in the app.</p>
        </div>
        <div className="toolbar">
          <OfficeSelect value={officeId} onChange={setOfficeId} />
          <select className="select" value={chosen ?? ''} onChange={(e) => setGroupId(e.target.value === '' ? undefined : Number(e.target.value))} aria-label="Group">
            <option value="">Choose a group</option>
            {list.map((g) => (
              <option key={g.id} value={g.id}>
                {g.name}
              </option>
            ))}
          </select>
          <select className="select" value={year} onChange={(e) => setYear(e.target.value)} aria-label="Academic year">
            {years(today).map((y) => (
              <option key={y} value={y}>
                {y}
              </option>
            ))}
          </select>
          <div className="seg" role="tablist" aria-label="Term">
            {(['midterm', 'final'] as const).map((t) => (
              <button key={t} role="tab" aria-selected={term === t} className={term === t ? 'on' : ''} onClick={() => setTerm(t)}>
                {t === 'midterm' ? 'Mid-term' : 'Final'}
              </button>
            ))}
          </div>
        </div>
      </div>

      {groups.isError ? (
        <ErrorNotice error={groups.error} title="Couldn’t load the groups" />
      ) : chosen === undefined ? (
        <Empty>Choose a group to enter its grades.</Empty>
      ) : sheet.isPending ? (
        <Loading />
      ) : sheet.isError ? (
        <ErrorNotice error={sheet.error} title="Couldn’t load the grades" />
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

  if (sheet.students.length === 0) return <Empty>Nobody is in this group now.</Empty>;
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
          <span className="small muted">Out of</span>
          <input className="input" style={{ width: 90, textAlign: 'right' }} type="number" min={1} max={1600} value={maximum} onChange={(e) => setMaximum(Math.max(1, Math.min(1600, Number(e.target.value) || 1)))} />
        </label>
        <label className="toolbar" style={{ gap: 6 }}>
          <span className="small muted">Awarded on</span>
          <input className="input" type="date" max={today} value={awardedOn} onChange={(e) => e.target.value && setAwardedOn(e.target.value)} />
        </label>
        <span className="small muted" style={{ marginLeft: 'auto' }}>
          {entered} of {sheet.students.length} entered
        </span>
      </div>
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>Student</th>
              <th className="num">Score</th>
              <th className="num">Percent</th>
              <th>Entered</th>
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
                      aria-label={`Score of ${s.first_name} ${s.last_name}`}
                      aria-invalid={now === 'bad'}
                      value={scores[s.client_id] ?? ''}
                      onChange={(e) => setScores({ ...scores, [s.client_id]: e.target.value })}
                    />
                  </td>
                  <td className="num">{typeof now === 'number' ? `${Math.round((now * 100) / maximum)}%` : <span className="faint">–</span>}</td>
                  <td className="small faint">{s.updated_by ? `${s.updated_by} · ${dateTime(s.updated_at!)}${s.awarded_on ? ` · awarded ${shortDate(s.awarded_on)}` : ''}` : 'Not yet'}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      {save.isError && (
        <Notice tone="error" title="Couldn’t save">
          {describe(save.error)}
        </Notice>
      )}
      <div className="toolbar" style={{ justifyContent: 'space-between' }}>
        <span className="small muted">{bad.length > 0 ? `${bad.length} ${bad.length === 1 ? 'score isn’t' : 'scores aren’t'} a number from 0 to ${maximum}.` : save.isSuccess && changed.length === 0 ? 'Saved.' : 'An empty score takes a grade away.'}</span>
        <button className="btn" disabled={changed.length === 0 || bad.length > 0 || save.isPending}>
          {save.isPending ? 'Saving…' : changed.length > 0 ? `Save ${changed.length} ${changed.length === 1 ? 'grade' : 'grades'}` : 'Save'}
        </button>
      </div>
    </form>
  );
}
