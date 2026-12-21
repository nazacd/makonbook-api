import { Link } from 'react-router';

import type { SatSubject } from '../api/hooks';
import { t } from '../i18n';
import { plainDate } from '../lib/dates';
import { SUBJECT_SHORT } from './common';

// A student's scores over time (spec 37.8): on a certificate's page, its
// score history; in the list's Improvements, each student's sittings.

export type ScoreRow = {
  id: number;
  test_date: string;
  total: number;
  reading_writing: number;
  math: number;
  /** The subjects whose points the sitting has (spec 37.7's latest score). */
  points: SatSubject[];
  counted?: boolean;
  teachers?: { subject: SatSubject; teacher_id: number; name: string }[];
};

/** "+30", "−10", or nothing when it didn't move or either isn't shown. */
export function scoreChange(now: number, before: number | undefined): string {
  if (before == null || !now || !before || now === before) return '';
  return now > before ? `+${now - before}` : `\u2212${before - now}`;
}

/** A change as a coloured figure, rises green and falls red. */
export function Change({ d, className = 'small' }: { d: string; className?: string }) {
  if (!d) return null;
  return <span className={`${className} sat-change ${d.startsWith('+') ? 'up' : 'down'}`}>{d}</span>;
}

/** Each sitting oldest first, how each section moved from the one before,
 * and whose points it has; `here` is the page's own certificate. */
export function ScoreTable({ rows, here, teachers }: { rows: ScoreRow[]; here?: number; teachers?: boolean }) {
  return (
    <div className="table-wrap">
      <table className="sat-history">
        <thead>
          <tr>
            <th>SAT</th>
            <th className="num">{t('Total|score')}</th>
            <th className="num">{'R&W'}</th>
            <th className="num">{t('Math')}</th>
            <th>{t('Points|teacher')}</th>
            {teachers && <th>{t('Teachers')}</th>}
          </tr>
        </thead>
        <tbody>
          {rows.map((h, i) => {
            const before = i > 0 ? rows[i - 1] : undefined;
            const current = h.id === here;
            const cell = (now: number, was: number | undefined) => (
              <td className="num tabular">
                {now || <span className="faint">{t('none')}</span>} <Change d={scoreChange(now, was)} />
              </td>
            );
            return (
              <tr key={h.id} className={current ? 'sat-history-here' : undefined} aria-current={current ? 'true' : undefined}>
                <td>
                  {current ? <b>{plainDate(h.test_date)}</b> : <Link to={`/results/certificates/${h.id}`}>{plainDate(h.test_date)}</Link>}
                  {h.counted === false && <span className="small faint"> {t('not counted yet')}</span>}
                </td>
                {cell(h.total, before?.total)}
                {cell(h.reading_writing, before?.reading_writing)}
                {cell(h.math, before?.math)}
                <td className="small">
                  {h.points.length > 0 ? <b>{h.points.map((p) => t(SUBJECT_SHORT[p])).join(', ')}</b> : <span className="faint">{t('none')}</span>}
                </td>
                {teachers && (
                  <td className="small">
                    <TeacherNames list={h.teachers ?? []} />
                  </td>
                )}
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

/** "R&W: Laziz Q., Malika S.; Math: Sanjar T.", or one line when one
 * teacher has both subjects. */
export function TeacherNames({ list }: { list: { subject: SatSubject; name: string }[] }) {
  if (list.length === 0) return <span className="faint">{t('No teacher')}</span>;
  const by = new Map<SatSubject, string[]>();
  for (const x of list) by.set(x.subject, [...(by.get(x.subject) ?? []), x.name]);
  const lines = [...by.entries()].sort(([a], [b]) => (a < b ? -1 : 1));
  const [one, two] = lines;
  if (one && two && one[1].join() === two[1].join()) return <>{one[1].join(', ')}</>;
  return (
    <>
      {lines.map(([subject, names]) => (
        <div key={subject}>
          <span className="muted">{t(SUBJECT_SHORT[subject])}:</span> {names.join(', ')}
        </div>
      ))}
    </>
  );
}
