import { Download, ReceiptText } from 'lucide-react';
import { useState } from 'react';
import { Link, useSearchParams } from 'react-router';

import { describe } from '../api/client';
import { useRatingReport, useReviewPenalty, useSettleRatings, type RatingPenalty } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, OfficeSelect, PageIcon, Stat, useOfficeParam } from '../components/ui';
import { msg, num, t, tn } from '../i18n';
import { dateTime, schoolToday, shortDate, weekRange } from '../lib/dates';
import { useNow } from '../lib/now';

// Missed ratings (spec 29.8): a month of what was due, given and missed, the
// fines by teacher, and each fine to waive or open again.

const uzs = (n: number) => t('{amount} soʻm', { amount: num(n) });
type Show = 'open' | 'waived' | 'all';
const SHOW: Record<Show, string> = { open: msg('To pay'), waived: msg('Waived'), all: msg('All') };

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
            {t('Missed ratings')}
          </h1>
          <p className="muted">{t('Ratings that were due and weren’t given by the time their lesson or week closed, and the fines for them.')}</p>
        </div>
        <div className="toolbar">
          <OfficeSelect value={officeId} onChange={setOfficeId} />
          <input className="input" type="month" value={month} max={current} aria-label={t('Month')} onChange={(e) => /^\d{4}-\d{2}$/.test(e.target.value) && setMonth(e.target.value)} />
          <a className="btn secondary" href={csv} download>
            <Download size={15} aria-hidden /> {t('Export')}
          </a>
        </div>
      </div>

      {report.isPending ? (
        <Loading />
      ) : report.isError || !d ? (
        <ErrorNotice error={report.error} title={t('Couldn’t load the report')} />
      ) : (
        <>
          <div className="stats">
            <Stat value={d.totals.expected} label={t('Due')} />
            <Stat value={d.totals.completed} label={t('Given')} />
            <Stat value={d.totals.missed} label={t('Missed')} />
            <div className="stat">
              <b>{num(d.totals.open_uzs)}</b>
              <span>{t('soʻm to pay')}</span>
            </div>
            <div className="stat">
              <b>{num(d.totals.waived_uzs)}</b>
              <span>{t('soʻm waived')}</span>
            </div>
          </div>

          <div className="toolbar" style={{ justifyContent: 'space-between' }}>
            <p className="small muted" style={{ margin: 0 }}>
              {t('A fine is {amount} now. Lessons are settled by themselves once they close, and weeks on Monday at 12:00.', { amount: uzs(d.fine_uzs) })}
            </p>
            <button className="btn secondary small" disabled={settle.isPending} onClick={() => settle.mutate()}>
              {settle.isPending ? t('Settling…') : t('Settle now')}
            </button>
          </div>
          {settle.isSuccess && <Notice tone="success">{settle.data.fines === 0 ? t('Nothing new to fine.') : tn(settle.data.fines, '{n} new fine.', '{n} new fines.')}</Notice>}
          {settle.isError && (
            <Notice tone="error" title={t('Couldn’t settle')}>
              {describe(settle.error)}
            </Notice>
          )}

          <div className="grid-2">
            <section className="stack" style={{ gap: 10 }}>
              <h2 style={{ margin: 0 }}>{t('By teacher')}</h2>
              <div className="table-wrap">
                <table>
                  <thead>
                    <tr>
                      <th>{t('Teacher')}</th>
                      <th className="num">{t('Fines')}</th>
                      <th className="num">{t('Not waived')}</th>
                      <th className="num">{t('To pay')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {d.teachers.map((x) => (
                      <tr key={x.teacher_id} className="clickable" tabIndex={0} aria-selected={teacher === x.name} style={teacher === x.name ? { background: 'var(--accent-soft)' } : undefined} onClick={() => setTeacher(teacher === x.name ? null : x.name)} onKeyDown={(e) => e.key === 'Enter' && setTeacher(teacher === x.name ? null : x.name)}>
                        <td>{x.name}</td>
                        <td className="num">{x.fines}</td>
                        <td className="num">{x.open}</td>
                        <td className="num nowrap">{x.open_uzs > 0 ? <strong>{uzs(x.open_uzs)}</strong> : '0'}</td>
                      </tr>
                    ))}
                    {d.teachers.length === 0 && (
                      <tr>
                        <td colSpan={4}>
                          <Empty>{t('No fines this month.')}</Empty>
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>
              <p className="small faint" style={{ margin: 0 }}>
                {t('Only the main teacher pays a week’s fines: the one with the most of the group’s lessons that week. A substitute owes nothing; teachers with equally many lessons share them.')} {t('A fine of a single lesson is split between its teachers.')}
              </p>
            </section>
            <section className="stack" style={{ gap: 10 }}>
              <h2 style={{ margin: 0 }}>{d.weeks.length > 0 ? t('By week and day') : t('By day')}</h2>
              <div className="table-wrap">
                <table>
                  <thead>
                    <tr>
                      <th>{d.weeks.length > 0 ? t('Week or day') : t('Lesson day')}</th>
                      <th className="num">{t('Due')}</th>
                      <th className="num">{t('Given')}</th>
                      <th className="num">{t('Missed')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {d.weeks.map((w) => (
                      <tr key={w.week}>
                        <td className="nowrap">
                          <Link to={`/rating/weeks?week=${w.week}${officeId !== undefined ? `&office=${officeId}` : ''}`}>{weekRange(w.week)}</Link>
                        </td>
                        {w.not_counted ? (
                          <td colSpan={3} className="small faint">
                            {t('This week was not counted.')}
                          </td>
                        ) : (
                          <>
                            <td className="num">{w.expected}</td>
                            <td className="num">{w.completed}</td>
                            <td className="num">{w.missed > 0 ? <span className="chip warning plain">{w.missed}</span> : 0}</td>
                          </>
                        )}
                      </tr>
                    ))}
                    {d.days.map((day) => (
                      <tr key={day.date}>
                        <td className="nowrap">{shortDate(day.date)}</td>
                        <td className="num">{day.expected}</td>
                        <td className="num">{day.completed}</td>
                        <td className="num">{day.missed > 0 ? <span className="chip warning plain">{day.missed}</span> : day.expected - day.completed > 0 ? <span className="faint">{t('open|not settled')}</span> : 0}</td>
                      </tr>
                    ))}
                    {d.days.length === 0 && d.weeks.length === 0 && (
                      <tr>
                        <td colSpan={4}>
                          <Empty>{t('Nothing was due this month. Switch groups on under Lesson calendars.')}</Empty>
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
              <h2 style={{ margin: 0 }}>{teacher ? t('{name}’s fines', { name: teacher }) : t('Fines')}</h2>
              <div className="toolbar">
                {teacher && (
                  <button className="btn link" onClick={() => setTeacher(null)}>
                    {t('Show everyone’s')}
                  </button>
                )}
                <div className="seg" role="tablist" aria-label={t('Which fines')}>
                  {(['open', 'waived', 'all'] as const).map((s) => (
                    <button key={s} role="tab" aria-selected={show === s} className={show === s ? 'on' : ''} onClick={() => setShow(s)}>
                      {t(SHOW[s])}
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
                    <th>{t('Lesson or week')}</th>
                    <th>{t('Group')}</th>
                    <th>{t('Student not rated')}</th>
                    <th>{t('Teachers')}</th>
                    <th className="num">{t('Fine')}</th>
                    <th>{t('Decision')}</th>
                  </tr>
                </thead>
                <tbody>
                  {fines.map((p) => (
                    <Fine key={p.id} fine={p} />
                  ))}
                  {fines.length === 0 && (
                    <tr>
                      <td colSpan={6}>
                        <Empty>{d.penalties.length === 0 ? t('No fines this month.') : t('None here.')}</Empty>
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
      <td className="nowrap">{p.week ? weekRange(p.week) : shortDate(p.date)}</td>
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
              <span className="chip success">{t('Waived')}</span>
              <button className="btn link" disabled={review.isPending} onClick={() => review.mutate({ id: p.id, status: 'open', note: p.note })}>
                {t('Open again')}
              </button>
            </span>
            <span className="small faint">{[p.reviewed_by, p.reviewed_at && dateTime(p.reviewed_at), p.note].filter(Boolean).join(', ')}</span>
          </div>
        ) : waiving ? (
          <form
            className="toolbar"
            style={{ gap: 6 }}
            onSubmit={(e) => {
              e.preventDefault();
              review.mutate({ id: p.id, status: 'waived', note }, { onSuccess: () => setWaiving(false) });
            }}>
            <input className="input" autoFocus placeholder={t('Why (optional)')} maxLength={500} value={note} onChange={(e) => setNote(e.target.value)} aria-label={t('Why it is waived')} />
            <button className="btn small" disabled={review.isPending}>
              {t('Waive')}
            </button>
            <button type="button" className="btn link" onClick={() => setWaiving(false)}>
              {t('Cancel')}
            </button>
          </form>
        ) : (
          <span className="toolbar" style={{ gap: 8 }}>
            <span className="chip warning">{t('To pay')}</span>
            <button className="btn link" onClick={() => setWaiving(true)}>
              {t('Waive')}
            </button>
            {p.reviewed_by && <span className="small faint">{t('opened again by {name}', { name: p.reviewed_by })}</span>}
          </span>
        )}
        {review.isError && <div className="small" style={{ color: 'var(--danger)' }}>{describe(review.error)}</div>}
      </td>
    </tr>
  );
}
