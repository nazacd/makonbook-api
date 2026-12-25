import { CalendarDays, CalendarOff } from 'lucide-react';
import { useState } from 'react';
import { Link, useSearchParams } from 'react-router';

import { describe } from '../api/client';
import { useMe, useRatingWeek, useWeekOff, type RatingWeek } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, OfficeSelect, PageIcon, Stat, useOfficeParam } from '../components/ui';
import { msg, num, t, tn } from '../i18n';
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
  teachers_unknown: msg('Not counted: it isn’t known who taught the lessons'),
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
          <WeekOff key={`${d.week}/${officeId ?? 0}`} week={d} officeId={officeId} />
          {d.waiting_until && (
            <Notice tone="warning" title={t('This week is waiting to be counted')}>
              {t('HolliHop’s lesson days haven’t been read since the week ended. It is counted as soon as they are; if not by {when}, it isn’t counted and nobody is fined.', { when: dateTime(d.waiting_until) })}
            </Notice>
          )}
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
                  {t('Only the main teacher pays a week’s fines: the one with the most of the group’s lessons that week. A substitute owes nothing; teachers with equally many lessons share them.')}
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

type Off = RatingWeek['off'][number];

/** What marking the week does, now. */
function markWords(d: RatingWeek): string {
  if (d.state === 'closed') return t('The week has closed. When it is marked, its missing ratings are not fined.');
  return t('While it is marked, teachers aren’t asked to rate this week, and nobody is fined for it. They still can rate it. If you take the mark back less than a day before the week closes, or later, nobody is fined for it either.');
}

/** What taking a mark back does, now. */
function takeBackWords(d: RatingWeek, o: Off): string {
  if (d.off.length > 1) {
    const others = d.off.some((x) => x !== o && (x.office_id === null || o.office_id === null));
    if (others && o.missing === 0) return t('The week stays off here: the other mark covers it too.');
  }
  if (o.otherwise) return `${t('The week isn’t counted all the same.')} ${t(SKIP[o.otherwise] ?? '')}`;
  if (d.state === 'not_open') return t('The week hasn’t begun: it is then a week like any other.');
  if (d.state !== 'closed') {
    const until = { date: plainDate(d.closes_on), when: dateTime(d.settles_at) };
    return o.no_fines
      ? t('The week is then counted, and its teachers get a message now that they can rate it until {date}, 23:59. Nobody is fined for it: they were told it was a week off, and less than a day is left.', until)
      : t('Everything is due again from now on. The teachers get a message now that they can rate the week until {date}, 23:59; what is missing becomes a fine on {when}.', until);
  }
  if (o.no_fines) return tn(o.missing, 'The week is then counted for the figures only: {n} rating is missing. Nobody is fined, because the teachers were told it was a week off when they could still rate it.', 'The week is then counted for the figures only: {n} ratings are missing. Nobody is fined, because the teachers were told it was a week off when they could still rate it.');
  if (o.missing === 0) return t('The week is counted as if it had never been marked. No rating is missing, so there will be no fine.');
  const n = { when: dateTime(d.settles_at) };
  return d.can_mark_off && !d.waiting_until
    ? tn(o.fined, 'The week is counted as if it had never been marked. It has closed: nobody can rate it any more, and {n} missing rating becomes a fine on {when}.', 'The week is counted as if it had never been marked. It has closed: nobody can rate it any more, and {n} missing ratings become fines on {when}.', n)
    : tn(o.fined, 'The week is counted as if it had never been marked. It has closed: nobody can rate it any more, and {n} missing rating becomes a fine within minutes.', 'The week is counted as if it had never been marked. It has closed: nobody can rate it any more, and {n} missing ratings become fines within minutes.');
}

const whose = (o: { office_id: number | null; office: string }) => (o.office_id === null ? t('The whole school') : o.office);

// The office's marks of a week as off (a holiday), for a branch or the whole
// school. Taken back, the week is counted as if it had never been marked. What
// a button will do is said before it is pressed, and every change is kept.
function WeekOff({ week: d, officeId }: { week: RatingWeek; officeId: number | undefined }) {
  const me = useMe().data;
  const save = useWeekOff();
  const [open, setOpen] = useState(false);
  const [back, setBack] = useState<number | null>(null); // the mark being taken back: its branch, 0 the school
  // The branch the page shows; the whole school only when somebody chooses it.
  const only = me?.offices.length === 1 ? me.offices[0]?.id : undefined;
  const [office, setOffice] = useState(String(officeId ?? only ?? ''));
  const [reason, setReason] = useState('');
  if (!me || (d.off.length === 0 && d.off_log.length === 0 && !d.can_mark_off)) return null;
  const done = () => {
    setOpen(false);
    setBack(null);
    setReason('');
  };
  const why = (example: string) => <input className="input" style={{ flex: 1, minWidth: 180 }} placeholder={example} aria-label={t('Reason')} required maxLength={220} value={reason} onChange={(e) => setReason(e.target.value)} />;
  const cancel = (
    <button type="button" className="btn link" onClick={done}>
      {t('Cancel')}
    </button>
  );
  return (
    <section className="card stack" style={{ gap: 10 }}>
      <div className="card-head" style={{ margin: 0 }}>
        <h2>
          <CalendarOff size={17} aria-hidden style={{ verticalAlign: -3, marginRight: 6 }} />
          {t('Week off')}
        </h2>
        {d.can_mark_off && !open && (
          <button
            className="btn secondary small"
            onClick={() => {
              done();
              setOffice(String(officeId ?? only ?? ''));
              setOpen(true);
            }}>
            {t('Mark this week as off')}
          </button>
        )}
      </div>
      {d.off.length === 0 && !open && d.can_mark_off && (
        <p className="small muted" style={{ margin: 0 }}>
          {t('A holiday? Mark the week as off for a branch or the whole school until it is counted ({when}): then nobody is asked or fined.', { when: dateTime(d.waiting_until ?? d.settles_at) })}
        </p>
      )}
      {d.off.map((o) => (
        <div key={o.office_id ?? 0} className="stack" style={{ gap: 8 }}>
          <div className="toolbar" style={{ gap: 10 }}>
            <strong>{whose(o)}</strong>
            <span className="small muted">{[o.reason, o.by].filter(Boolean).join(', ')}</span>
            {o.can_take_back && (o.office_id !== null || me.all_branches) && back !== (o.office_id ?? 0) && (
              <button
                className="btn link"
                onClick={() => {
                  done();
                  setBack(o.office_id ?? 0);
                }}>
                {t('Take this back')}
              </button>
            )}
          </div>
          {back === (o.office_id ?? 0) && (
            <form
              className="stack"
              style={{ gap: 8 }}
              onSubmit={(e) => {
                e.preventDefault();
                save.mutate({ week: d.week, officeId: o.office_id, off: false, reason }, { onSuccess: done });
              }}>
              <Notice tone="warning">{takeBackWords(d, o)}</Notice>
              <div className="toolbar" style={{ gap: 8, flexWrap: 'wrap' }}>
                {why(t('Reason'))}
                <button className="btn" disabled={save.isPending}>
                  {save.isPending ? t('Saving…') : t('Take it back')}
                </button>
                {cancel}
              </div>
            </form>
          )}
        </div>
      ))}
      {open && (
        <form
          className="stack"
          style={{ gap: 8 }}
          onSubmit={(e) => {
            e.preventDefault();
            save.mutate({ week: d.week, officeId: office === 'all' ? null : Number(office), off: true, reason }, { onSuccess: done });
          }}>
          <Notice>{markWords(d)}</Notice>
          <div className="toolbar" style={{ gap: 8, flexWrap: 'wrap' }}>
            <select className="select" aria-label={t('For whom')} required value={office} onChange={(e) => setOffice(e.target.value)}>
              <option value="" disabled>
                {t('For whom?')}
              </option>
              {me.offices.map((o) => (
                <option key={o.id} value={o.id}>
                  {o.name}
                </option>
              ))}
              {me.all_branches && <option value="all">{t('The whole school')}</option>}
            </select>
            {why(t('Why (New Year, a holiday…)'))}
            <button className="btn" disabled={save.isPending}>
              {save.isPending ? t('Saving…') : t('Mark as off')}
            </button>
            {cancel}
          </div>
        </form>
      )}
      {save.isError && (
        <Notice tone="error" title={t('Couldn’t save')}>
          {describe(save.error)}
        </Notice>
      )}
      {d.off_log.length > 0 && (
        <ul className="small faint" style={{ margin: 0, paddingLeft: 18, display: 'grid', gap: 2 }}>
          {d.off_log.map((l, i) => (
            <li key={i}>
              {l.off
                ? t('{when}: {name} marked it as off ({whose}): {reason}', { when: dateTime(l.at), name: l.by, whose: whose(l), reason: l.reason })
                : t('{when}: {name} took the mark back ({whose}): {reason}', { when: dateTime(l.at), name: l.by, whose: whose(l), reason: l.reason })}
              {l.students > 0 && <strong> {tn(l.students, 'No fine for {n} student who wasn’t rated.', 'No fine for {n} students who weren’t rated.')}</strong>}
            </li>
          ))}
        </ul>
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
            {g.no_fines && <span className="small faint" style={{ flexBasis: '100%' }}>{t('No fines: the teachers were told it was a week off')}</span>}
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
