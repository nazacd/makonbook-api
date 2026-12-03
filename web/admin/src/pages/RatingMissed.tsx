import { Download, ReceiptText } from 'lucide-react';
import { useState } from 'react';
import { useSearchParams } from 'react-router';

import { describe } from '../api/client';
import { useRatingReport, useReviewPenalty, useSettleRatings, type RatingPenalty } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, OfficeSelect, PageIcon, Stat, useOfficeParam } from '../components/ui';
import { dateTime, schoolToday, shortDate } from '../lib/dates';
import { useNow } from '../lib/now';

// Missed ratings (spec 29.8): a month of what was due, given and missed, the
// fines by teacher, and each fine to waive or open again.

const uzs = (n: number) => `${n.toLocaleString('en-US')} UZS`;
type Show = 'open' | 'waived' | 'all';

export function RatingMissedPage() {
  const [params, setParams] = useSearchParams();
  const [officeId, setOfficeId] = useOfficeParam();
  const current = schoolToday(new Date(useNow())).slice(0, 7);
  const raw = params.get('month');
  const month = raw && /^\d{4}-\d{2}$/.test(raw) ? raw : current;
  const report = useRatingReport(month, officeId);
  const settle = useSettleRatings();
  const [show, setShow] = useState<Show>('open');
  const [teacher, setTeacher] = useState<string | null>(null);

  const setMonth = (m: string) =>
    setParams(
      (p) => {
        if (m === current) p.delete('month');
        else p.set('month', m);
        return p;
      },
      { replace: true },
    );
  const d = report.data;
  const fines = (d?.penalties ?? []).filter((p) => (show === 'all' || p.status === show) && (!teacher || p.teachers.includes(teacher)));
  const csv = `/v1/admin/rating/penalties.csv?month=${month}${officeId !== undefined ? `&office_id=${officeId}` : ''}`;

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={ReceiptText} />
            Missed ratings
          </h1>
          <p className="muted">Ratings that were due and weren’t given by the time their lesson closed, and the fines for them.</p>
        </div>
        <div className="toolbar">
          <OfficeSelect value={officeId} onChange={setOfficeId} />
          <input className="input" type="month" value={month} max={current} aria-label="Month" onChange={(e) => /^\d{4}-\d{2}$/.test(e.target.value) && setMonth(e.target.value)} />
          <a className="btn secondary" href={csv} download>
            <Download size={15} aria-hidden /> Export
          </a>
        </div>
      </div>

      {report.isPending ? (
        <Loading />
      ) : report.isError || !d ? (
        <ErrorNotice error={report.error} title="Couldn’t load the report" />
      ) : (
        <>
          <div className="stats">
            <Stat value={d.totals.expected} label="Due" />
            <Stat value={d.totals.completed} label="Given" />
            <Stat value={d.totals.missed} label="Missed" />
            <div className="stat">
              <b>{d.totals.open_uzs.toLocaleString('en-US')}</b>
              <span>UZS to pay</span>
            </div>
            <div className="stat">
              <b>{d.totals.waived_uzs.toLocaleString('en-US')}</b>
              <span>UZS waived</span>
            </div>
          </div>

          <div className="toolbar" style={{ justifyContent: 'space-between' }}>
            <p className="small muted" style={{ margin: 0 }}>
              A fine is {uzs(d.fine_uzs)} now. Lessons are settled by themselves every ten minutes once they close.
            </p>
            <button className="btn secondary small" disabled={settle.isPending} onClick={() => settle.mutate()}>
              {settle.isPending ? 'Settling…' : 'Settle now'}
            </button>
          </div>
          {settle.isSuccess && <Notice tone="success">{settle.data.fines === 0 ? 'Nothing new to fine.' : `${settle.data.fines} new ${settle.data.fines === 1 ? 'fine' : 'fines'}.`}</Notice>}
          {settle.isError && (
            <Notice tone="error" title="Couldn’t settle">
              {describe(settle.error)}
            </Notice>
          )}

          <div className="grid-2">
            <section className="stack" style={{ gap: 10 }}>
              <h2 style={{ margin: 0 }}>By teacher</h2>
              <div className="table-wrap">
                <table>
                  <thead>
                    <tr>
                      <th>Teacher</th>
                      <th className="num">Fines</th>
                      <th className="num">Not waived</th>
                      <th className="num">To pay</th>
                    </tr>
                  </thead>
                  <tbody>
                    {d.teachers.map((t) => (
                      <tr key={t.teacher_id} className="clickable" tabIndex={0} aria-selected={teacher === t.name} style={teacher === t.name ? { background: 'var(--accent-soft)' } : undefined} onClick={() => setTeacher(teacher === t.name ? null : t.name)} onKeyDown={(e) => e.key === 'Enter' && setTeacher(teacher === t.name ? null : t.name)}>
                        <td>{t.name}</td>
                        <td className="num">{t.fines}</td>
                        <td className="num">{t.open}</td>
                        <td className="num nowrap">{t.open_uzs > 0 ? <strong>{uzs(t.open_uzs)}</strong> : '0'}</td>
                      </tr>
                    ))}
                    {d.teachers.length === 0 && (
                      <tr>
                        <td colSpan={4}>
                          <Empty>No fines this month.</Empty>
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>
              <p className="small faint" style={{ margin: 0 }}>
                A lesson with several teachers on the schedule is their shared duty: its fine is split between them.
              </p>
            </section>
            <section className="stack" style={{ gap: 10 }}>
              <h2 style={{ margin: 0 }}>By day</h2>
              <div className="table-wrap">
                <table>
                  <thead>
                    <tr>
                      <th>Lesson day</th>
                      <th className="num">Due</th>
                      <th className="num">Given</th>
                      <th className="num">Missed</th>
                    </tr>
                  </thead>
                  <tbody>
                    {d.days.map((day) => (
                      <tr key={day.date}>
                        <td className="nowrap">{shortDate(day.date)}</td>
                        <td className="num">{day.expected}</td>
                        <td className="num">{day.completed}</td>
                        <td className="num">{day.missed > 0 ? <span className="chip warning plain">{day.missed}</span> : day.expected - day.completed > 0 ? <span className="faint">open</span> : 0}</td>
                      </tr>
                    ))}
                    {d.days.length === 0 && (
                      <tr>
                        <td colSpan={4}>
                          <Empty>Nothing was due this month. Switch groups on under Lesson calendars.</Empty>
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>
            </section>
          </div>

          <section className="stack" style={{ gap: 10 }}>
            <div className="toolbar" style={{ justifyContent: 'space-between' }}>
              <h2 style={{ margin: 0 }}>{teacher ? `${teacher}’s fines` : 'Fines'}</h2>
              <div className="toolbar">
                {teacher && (
                  <button className="btn link" onClick={() => setTeacher(null)}>
                    Show everyone’s
                  </button>
                )}
                <div className="seg" role="tablist" aria-label="Which fines">
                  {(['open', 'waived', 'all'] as const).map((s) => (
                    <button key={s} role="tab" aria-selected={show === s} className={show === s ? 'on' : ''} onClick={() => setShow(s)}>
                      {{ open: 'To pay', waived: 'Waived', all: 'All' }[s]}
                      <span className="count">{d.penalties.filter((p) => s === 'all' || p.status === s).length}</span>
                    </button>
                  ))}
                </div>
              </div>
            </div>
            <div className="table-wrap">
              <table>
                <thead>
                  <tr>
                    <th>Lesson</th>
                    <th>Group</th>
                    <th>Student not rated</th>
                    <th>Teachers</th>
                    <th className="num">Fine</th>
                    <th>Decision</th>
                  </tr>
                </thead>
                <tbody>
                  {fines.map((p) => (
                    <Fine key={p.id} fine={p} />
                  ))}
                  {fines.length === 0 && (
                    <tr>
                      <td colSpan={6}>
                        <Empty>{d.penalties.length === 0 ? 'No fines this month.' : 'None here.'}</Empty>
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
          </section>
        </>
      )}
    </div>
  );
}

function Fine({ fine: p }: { fine: RatingPenalty }) {
  const review = useReviewPenalty();
  const [waiving, setWaiving] = useState(false);
  const [note, setNote] = useState('');
  return (
    <tr>
      <td className="nowrap">{shortDate(p.date)}</td>
      <td>
        {p.group_name}
        <div className="small faint">{p.office}</div>
      </td>
      <td>{p.student_name}</td>
      <td className="small">{p.teachers.join(', ')}</td>
      <td className="num nowrap">{uzs(p.amount_uzs)}</td>
      <td>
        {p.status === 'waived' ? (
          <div className="stack" style={{ gap: 4 }}>
            <span className="toolbar" style={{ gap: 8 }}>
              <span className="chip success">Waived</span>
              <button className="btn link" disabled={review.isPending} onClick={() => review.mutate({ id: p.id, status: 'open', note: p.note })}>
                Open again
              </button>
            </span>
            <span className="small faint">
              {p.reviewed_by}
              {p.reviewed_at && ` · ${dateTime(p.reviewed_at)}`}
              {p.note && ` · ${p.note}`}
            </span>
          </div>
        ) : waiving ? (
          <form
            className="toolbar"
            style={{ gap: 6 }}
            onSubmit={(e) => {
              e.preventDefault();
              review.mutate({ id: p.id, status: 'waived', note }, { onSuccess: () => setWaiving(false) });
            }}>
            <input className="input" autoFocus placeholder="Why (optional)" maxLength={500} value={note} onChange={(e) => setNote(e.target.value)} aria-label="Why it is waived" />
            <button className="btn small" disabled={review.isPending}>
              Waive
            </button>
            <button type="button" className="btn link" onClick={() => setWaiving(false)}>
              Cancel
            </button>
          </form>
        ) : (
          <span className="toolbar" style={{ gap: 8 }}>
            <span className="chip warning">To pay</span>
            <button className="btn link" onClick={() => setWaiving(true)}>
              Waive
            </button>
            {p.reviewed_by && <span className="small faint">opened again by {p.reviewed_by}</span>}
          </span>
        )}
        {review.isError && <div className="small" style={{ color: 'var(--danger)' }}>{describe(review.error)}</div>}
      </td>
    </tr>
  );
}
