import { ChevronRight } from 'lucide-react';
import { Fragment, useState } from 'react';

import { useSatImprovements, type SatImprovement, type SatSubject } from '../api/hooks';
import { Empty, ErrorNotice, Loading } from '../components/ui';
import { t } from '../i18n';
import { plainDate } from '../lib/dates';
import { Change, ScoreTable, TeacherNames } from './ScoreHistory';

// The certificates list's Improvements (spec 37.8, D70): the students with
// more than one certificate, the biggest rise first; a row opens to the
// student's sittings, each leading to its certificate.

const PAGE = 50;

export function Improvements({ teacher, q, page, onPage }: { teacher: number; q: string; page: number; onPage: (page: number) => void }) {
  const list = useSatImprovements(teacher, q, page);
  const [open, setOpen] = useState<Set<number>>(() => new Set());
  if (list.isPending) return <Loading />;
  if (list.isError) return <ErrorNotice error={list.error} />;
  const d = list.data;
  if (d.students.length === 0)
    return (
      <div className="table-wrap">
        <Empty>
          {q ? t('No student with that name.') : teacher ? t('None of this teacher’s students has more than one certificate yet.') : t('Nobody has more than one certificate yet.')}
        </Empty>
      </div>
    );
  const pages = Math.max(1, Math.ceil(d.total / PAGE));
  const toggle = (id: number) =>
    setOpen((was) => {
      const next = new Set(was);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  return (
    <>
      <div className={`table-wrap${list.isPlaceholderData ? ' sat-refetching' : ''}`}>
        <table className="sat-better">
          <thead>
            <tr>
              <th>{t('Student')}</th>
              <th className="num">{t('Sittings')}</th>
              <th className="num">{t('First')}</th>
              <th className="num">{t('Latest')}</th>
              <th>{t('Change|noun')}</th>
              <th>{t('Teachers')}</th>
            </tr>
          </thead>
          <tbody>
            {d.students.map((im) => {
              const shown = open.has(im.student_id);
              const first = im.sittings[0]!;
              const last = im.sittings[im.sittings.length - 1]!;
              const panel = `better-${im.student_id}`;
              return (
                <Fragment key={im.student_id}>
                  <tr className={`clickable${shown ? ' sat-better-open' : ''}`} onClick={() => toggle(im.student_id)}>
                    <td>
                      <button
                        type="button"
                        className="sat-better-name"
                        aria-expanded={shown}
                        aria-controls={panel}
                        onClick={(e) => {
                          e.stopPropagation();
                          toggle(im.student_id);
                        }}
                      >
                        <ChevronRight size={16} aria-hidden className="sat-better-chevron" />
                        <b>{im.name || t('No name')}</b>
                      </button>
                    </td>
                    <td className="num tabular">{im.sittings.length}</td>
                    <td className="num">
                      <Score total={first.total} date={first.test_date} />
                    </td>
                    <td className="num">
                      <Score total={last.total} date={last.test_date} />
                    </td>
                    <td>
                      <Moved im={im} />
                    </td>
                    <td className="small">
                      <TeacherNames list={teachersOf(im)} />
                    </td>
                  </tr>
                  {shown && (
                    <tr className="sat-better-sittings" id={panel}>
                      <td colSpan={6}>
                        <ScoreTable rows={im.sittings} teachers />
                      </td>
                    </tr>
                  )}
                </Fragment>
              );
            })}
          </tbody>
        </table>
      </div>
      {pages > 1 && (
        <div className="toolbar" style={{ justifyContent: 'space-between' }}>
          <button type="button" className="btn secondary small" disabled={page === 0} onClick={() => onPage(page - 1)}>
            {t('Bigger rises')}
          </button>
          <span className="small muted tabular">{t('Page {page} of {pages}', { page: page + 1, pages })}</span>
          <button type="button" className="btn secondary small" disabled={page + 1 >= pages} onClick={() => onPage(page + 1)}>
            {t('Smaller rises')}
          </button>
        </div>
      )}
    </>
  );
}

function Score({ total, date }: { total: number; date: string }) {
  return (
    <>
      <b className="tabular">{total || '?'}</b>
      <div className="small muted nowrap">{plainDate(date)}</div>
    </>
  );
}

/** The total's change, then each section's. */
function Moved({ im }: { im: SatImprovement }) {
  const sign = (n: number) => (n > 0 ? `+${n}` : n < 0 ? `\u2212${-n}` : '');
  const c = im.change;
  const parts = [
    ['R&W', c.reading_writing],
    [t('Math'), c.math],
  ].filter(([, n]) => n !== 0) as [string, number][];
  return (
    <div className="sat-better-change">
      {c.total === 0 ? <span className="sat-change same">{t('No change')}</span> : <Change d={sign(c.total)} className="" />}
      {parts.length > 0 && (
        <span className="small muted nowrap">
          {parts.map(([label, n], i) => (
            <Fragment key={label}>
              {i > 0 && ', '}
              {label} {sign(n)}
            </Fragment>
          ))}
        </span>
      )}
    </div>
  );
}

/** Every teacher credited with any of the sittings, once per subject. */
function teachersOf(im: SatImprovement): { subject: SatSubject; name: string }[] {
  const seen = new Set<string>();
  const out: { subject: SatSubject; name: string }[] = [];
  for (const st of im.sittings)
    for (const t of st.teachers) {
      const key = `${t.subject}:${t.teacher_id}`;
      if (!seen.has(key)) {
        seen.add(key);
        out.push({ subject: t.subject, name: t.name });
      }
    }
  return out;
}
