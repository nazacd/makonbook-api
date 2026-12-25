import { CalendarDays, CalendarOff, Trash2 } from 'lucide-react';
import { useState } from 'react';
import { Link, useSearchParams } from 'react-router';

import { describe } from '../api/client';
import { useMarkWeekOff, useMe, useRatingWeek, useUnmarkWeekOff, type RatingWeek } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, OfficeSelect, PageIcon, Stat, useOfficeParam } from '../components/ui';
import { msg, num, t } from '../i18n';
import { addDays, dateTime, isDate, mondayOf, plainDate, schoolToday, shortDate, weekRange } from '../lib/dates';
import { useNow } from '../lib/now';

// Weekly ratings (spec 29.12): a week by teacher and by group, with the
// students whose rating is missing, and their fines once it is settled.

type Group = RatingWeek['groups'][number];
type Show = 'missing' | 'must' | 'all';
const SHOW: Record<Show, string> = { missing: msg('Missing'), must: msg('Due'), all: msg('All') };

// Why a week isn't counted (for the school, or for one group).
const SKIP: Record<string, string> = {
  week_off: msg('The office marked this week as off. Nothing is due in it, and nobody is fined.'),
  days_unknown: msg('HolliHop’s lesson days of this week weren’t read, so it isn’t known which lessons were held. Nothing is due in it, and nobody is fined.'),
  worker_down: msg('The platform was down in the last hours of this week, so it isn’t counted and nobody is fined.'),
};
const SKIP_GROUP: Record<string, string> = {
  week_off: msg('A week off'),
  days_unknown: msg('Lesson days not known'),
  worker_down: msg('Not counted'),
  teachers_unknown: msg('Not counted: it isn’t known who taught one of the lessons'),
};
/** How many weeks ahead can be opened, to mark a holiday. */
const AHEAD = 8;

const uzs = (n: number) => t('{amount} soʻm', { amount: num(n) });

export function RatingWeeksPage() {
  const [params, setParams] = useSearchParams();
  const [officeId, setOfficeId] = useOfficeParam();
  const current = mondayOf(schoolToday(new Date(useNow())));
  const raw = params.get('week');
  const week = isDate(raw) ? mondayOf(raw) : current;
  const data = useRatingWeek(week, officeId);
  const [show, setShow] = useState<Show>('missing');
  const [teacher, setTeacher] = useState<string | null>(null);

  const go = (w: string) => {
    setTeacher(null);
    setParams(
      (p) => {
        if (w === current) p.delete('week');
        else p.set('week', w);
        return p;
      },
      { replace: true },
    );
  };
  const d = data.data;
  const matches: Record<Show, (g: Group) => boolean> = { missing: (g) => g.missing > 0, must: (g) => g.due > 0, all: () => true };
  const mine = (d?.groups ?? []).filter((g) => !teacher || g.teachers.includes(teacher));
  const shown = mine.filter(matches[show]);

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={CalendarDays} />
            {t('Weekly ratings')}
          </h1>
          <p className="muted">
            {week === current ? t('{week}, this week', { week: weekRange(week) }) : weekRange(week)}
          </p>
        </div>
        <div className="toolbar">
          <OfficeSelect value={officeId} onChange={setOfficeId} />
          <button className="btn secondary" onClick={() => go(addDays(week, -7))} aria-label={t('The week before')}>
            ‹
          </button>
          <button className="btn secondary" onClick={() => go(current)} disabled={week === current}>
            {t('This week')}
          </button>
          <button className="btn secondary" onClick={() => go(addDays(week, 7))} disabled={week >= addDays(current, 7 * AHEAD)} aria-label={t('The week after')}>
            ›
          </button>
        </div>
      </div>

      {data.isPending ? (
        <Loading />
      ) : data.isError || !d ? (
        <ErrorNotice error={data.error} title={t('Couldn’t load the week')} />
      ) : !d.on ? (
        <Notice title={t('This week is rated by lesson')}>
          <p style={{ margin: '0 0 6px' }}>{d.weekly_from ? t('Weekly ratings begin on Monday, {date}.', { date: plainDate(d.weekly_from) }) : t('No Monday is set yet for weekly ratings to begin.')}</p>
          <Link to="/rating/settings">{t('Open the rules')}</Link>
        </Notice>
      ) : (
        <>
          {d.not_counted && (
            <Notice tone="warning" title={d.can_mark_off ? t('This week isn’t counted') : t('This week was not counted')}>
              {t(SKIP[d.not_counted.reason] ?? '')}
              {d.not_counted.note && <div>{t('Reason: {reason}', { reason: d.not_counted.note })}</div>}
            </Notice>
          )}
          <WeekOff week={d} />
          {d.not_counted ? null : (
            <>
              <Notice>
                {d.state === 'closed'
                  ? d.groups.some((g) => g.missing > 0 && !g.settled)
                    ? t('This week has closed. Ratings on their way are taken until {when}; what is missing then becomes a fine.', { when: dateTime(d.settles_at) })
                    : t('This week is closed.')
                  : t('Teachers can rate this week until {date}, 23:59. What is missing becomes a fine on {when}.', { date: plainDate(d.closes_on), when: dateTime(d.settles_at) })}
              </Notice>
              <div className="stats">
                <Stat value={d.due} label={t('Due')} />
                <Stat value={d.due - d.missing} label={t('Given')} />
                <Stat value={d.missing} label={t('Missing')} />
                <Stat value={d.fines} label={t('Fines')} />
                <div className="stat">
                  <b>{num(d.open_uzs)}</b>
                  <span>{t('soʻm to pay')}</span>
                </div>
              </div>

              <section className="stack" style={{ gap: 10 }}>
                <h2 style={{ margin: 0 }}>{t('By teacher')}</h2>
                <div className="table-wrap">
                  <table>
                    <thead>
                      <tr>
                        <th>{t('Teacher')}</th>
                        <th className="num">{t('Groups')}</th>
                        <th className="num">{t('Due')}</th>
                        <th className="num">{t('Given')}</th>
                        <th className="num">{t('Missing')}</th>
                        <th className="num">{t('To pay')}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {d.teachers
                        .filter((x) => x.due > 0)
                        .map((x) => (
                          <tr key={x.id} className="clickable" tabIndex={0} aria-selected={teacher === x.name} style={teacher === x.name ? { background: 'var(--accent-soft)' } : undefined} onClick={() => setTeacher(teacher === x.name ? null : x.name)} onKeyDown={(e) => e.key === 'Enter' && setTeacher(teacher === x.name ? null : x.name)}>
                            <td>{x.name}</td>
                            <td className="num">{x.groups}</td>
                            <td className="num">{x.due}</td>
                            <td className="num">{x.rated}</td>
                            <td className="num">{x.missing > 0 ? <span className="chip warning plain">{x.missing}</span> : <span className="chip success plain">0</span>}</td>
                            <td className="num nowrap">{x.open_uzs > 0 ? <strong>{uzs(x.open_uzs)}</strong> : '0'}</td>
                          </tr>
                        ))}
                      {!d.teachers.some((x) => x.due > 0) && (
                        <tr>
                          <td colSpan={6}>
                            <Empty>{t('Nothing is due this week. Switch groups on under Lesson calendars.')}</Empty>
                          </td>
                        </tr>
                      )}
                    </tbody>
                  </table>
                </div>
                <p className="small faint" style={{ margin: 0 }}>
                  {t('A student of a group with several teachers counts for each of them; the fine is split between them.')}
                </p>
              </section>

              <section className="stack" style={{ gap: 10 }}>
                <div className="toolbar" style={{ justifyContent: 'space-between' }}>
                  <h2 style={{ margin: 0 }}>{teacher ? t('{name}’s groups', { name: teacher }) : t('Groups')}</h2>
                  <div className="toolbar">
                    {teacher && (
                      <button className="btn link" onClick={() => setTeacher(null)}>
                        {t('Show everyone’s')}
                      </button>
                    )}
                    <div className="seg" role="tablist" aria-label={t('Which groups')}>
                      {(['missing', 'must', 'all'] as const).map((s) => (
                        <button key={s} role="tab" aria-selected={show === s} className={show === s ? 'on' : ''} onClick={() => setShow(s)}>
                          {t(SHOW[s])}
                          <span className="count">{mine.filter(matches[s]).length}</span>
                        </button>
                      ))}
                    </div>
                  </div>
                </div>
                <div className="table-wrap">
                  <table>
                    <thead>
                      <tr>
                        <th>{t('Group')}</th>
                        <th className="num">{t('Rated')}</th>
                        <th>{t('Students not rated')}</th>
                        <th>{t('Teachers')}</th>
                        <th>{t('Lessons')}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {shown.map((g) => (
                        <GroupRow key={g.id} group={g} />
                      ))}
                      {shown.length === 0 && (
                        <tr>
                          <td colSpan={5}>
                            <Empty>{show === 'missing' ? t('Nobody is missing.') : t('None here.')}</Empty>
                          </td>
                        </tr>
                      )}
                    </tbody>
                  </table>
                </div>
                {d.fines > 0 && (
                  <p className="small" style={{ margin: 0 }}>
                    <Link to={`/rating/missed?month=${d.until.slice(0, 7)}${officeId !== undefined ? `&office=${officeId}` : ''}`}>{t('Waive a fine under Missed ratings')}</Link>
                  </p>
                )}
              </section>
            </>
          )}
        </>
      )}
    </div>
  );
}

// The office's marks of a week as off (a holiday), for a branch or the whole
// school, until the week is settled.
function WeekOff({ week: d }: { week: RatingWeek }) {
  const me = useMe().data;
  const mark = useMarkWeekOff();
  const unmark = useUnmarkWeekOff();
  const [open, setOpen] = useState(false);
  const [office, setOffice] = useState('');
  const [reason, setReason] = useState('');
  if (!me || (d.off.length === 0 && !d.can_mark_off)) return null;
  const chosen = office !== '' ? Number(office) : me.all_branches ? null : (me.offices[0]?.id ?? null);
  return (
    <section className="card stack" style={{ gap: 10 }}>
      <div className="card-head" style={{ margin: 0 }}>
        <h2>
          <CalendarOff size={17} aria-hidden style={{ verticalAlign: -3, marginRight: 6 }} />
          {t('Week off')}
        </h2>
        {d.can_mark_off && !open && (
          <button className="btn secondary small" onClick={() => setOpen(true)}>
            {t('Mark this week as off')}
          </button>
        )}
      </div>
      {d.off.length === 0 && !open && (
        <p className="small muted" style={{ margin: 0 }}>
          {t('A holiday? Mark the week as off for a branch or the whole school until {when}: then nothing is due and nobody is fined.', { when: dateTime(d.settles_at) })}
        </p>
      )}
      {d.off.map((o) => (
        <div key={o.office_id ?? 0} className="toolbar" style={{ gap: 10 }}>
          <strong>{o.office_id === null ? t('The whole school') : o.office}</strong>
          <span className="small muted">{[o.reason, o.by].filter(Boolean).join(', ')}</span>
          {d.can_mark_off && (o.office_id !== null || me.all_branches) && (
            <button
              className="icon-btn"
              aria-label={t('Take this back')}
              title={t('Take this back')}
              disabled={unmark.isPending}
              onClick={() => (d.state !== 'closed' || window.confirm(t('Take it back? The week has closed, so nothing becomes due in it again.'))) && unmark.mutate({ week: d.week, officeId: o.office_id })}>
              <Trash2 size={15} />
            </button>
          )}
        </div>
      ))}
      {open && (
        <form
          className="toolbar"
          style={{ gap: 8, flexWrap: 'wrap' }}
          onSubmit={(e) => {
            e.preventDefault();
            mark.mutate(
              { week: d.week, officeId: chosen, reason },
              {
                onSuccess: () => {
                  setOpen(false);
                  setReason('');
                },
              },
            );
          }}>
          <select className="select" aria-label={t('For whom')} value={office} onChange={(e) => setOffice(e.target.value)}>
            {me.all_branches && <option value="">{t('The whole school')}</option>}
            {me.offices.map((o) => (
              <option key={o.id} value={o.id}>
                {o.name}
              </option>
            ))}
          </select>
          <input className="input" style={{ flex: 1, minWidth: 180 }} placeholder={t('Why (New Year, a holiday…)')} aria-label={t('Reason')} maxLength={220} value={reason} onChange={(e) => setReason(e.target.value)} />
          <button className="btn" disabled={mark.isPending}>
            {mark.isPending ? t('Saving…') : t('Mark as off')}
          </button>
          <button type="button" className="btn link" onClick={() => setOpen(false)}>
            {t('Cancel')}
          </button>
        </form>
      )}
      {(mark.isError || unmark.isError) && (
        <Notice tone="error" title={t('Couldn’t save')}>
          {describe(mark.error ?? unmark.error)}
        </Notice>
      )}
    </section>
  );
}

function GroupRow({ group: g }: { group: Group }) {
  return (
    <tr>
      <td style={{ minWidth: 180 }}>
        <strong>{g.name}</strong>
        <div className="small faint">{g.office || t('No branch')}</div>
      </td>
      <td className="num nowrap">
        {t('{rated} of {students}', { rated: g.rated, students: g.students })}
        {!g.required && !g.settled && <div className="small faint">{t('Not required')}</div>}
      </td>
      <td>
        {g.not_counted ? (
          <span className="faint">{t(SKIP_GROUP[g.not_counted] ?? '')}</span>
        ) : g.missing_students.length === 0 ? (
          <span className="faint">{g.due > 0 ? t('All rated') : t('Nothing due')}</span>
        ) : (
          <span style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
            {g.missing_students.map((s) => (
              <span key={s.client_id} className={`chip plain ${s.fine?.status === 'waived' ? 'success' : s.fine ? 'danger' : 'warning'}`} title={!s.fine ? undefined : s.fine.status === 'waived' ? t('Waived') : uzs(s.fine.amount_uzs)}>
                {s.name}
              </span>
            ))}
          </span>
        )}
      </td>
      <td className="small">{g.teachers.join(', ') || <span className="faint">{t('Nobody on the schedule')}</span>}</td>
      <td className="small">{g.lessons.map((d) => shortDate(d)).join(', ')}</td>
    </tr>
  );
}
