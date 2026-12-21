import { ListChecks } from 'lucide-react';
import type { ReactNode } from 'react';
import { Link } from 'react-router';

import type { ExamSession } from '../api/hooks';
import { Empty, ErrorNotice, Loading, PageIcon, Stat } from '../components/ui';
import { t, tn } from '../i18n';
import { clock, dateTime, dayOf, formatDay, monthShort, schoolToday } from '../lib/dates';
import { useNow } from '../lib/now';
import { doneOf, sittingName, SUBJECT, useWork, workCount, type Sitting, type Work } from './common';

// The examiners' first page (spec 35, D59): what waits for them, most
// pressing first (papers to type, re-checks, sittings to publish, retakes to
// arrange), then the sittings of the next weeks by day.

const DAY = 86_400_000;

/** "today", "yesterday", "3 days ago". */
export function ago(iso: string, now: number): string {
  const days = Math.round((Date.parse(`${schoolToday(new Date(now))}T00:00:00Z`) - Date.parse(`${schoolToday(new Date(iso))}T00:00:00Z`)) / DAY);
  return days <= 0 ? t('today') : days === 1 ? t('yesterday') : tn(days, '{n} day ago', '{n} days ago');
}

/** A day as a calendar leaf: the month on top, the day large, the weekday under it. */
export function Leaf({ date }: { date: string }) {
  const day = dayOf(date);
  // "Mon, 12 Oct", "пн, 12 окт", "Dush, 12-okt": the weekday is what comes before the comma.
  const weekday = formatDay(day, { weekday: 'short', month: 'short' }).split(',')[0];
  return (
    <span className="leaf" aria-hidden>
      <span className="leaf-month">{monthShort(date)}</span>
      <b>{day.d}</b>
      <span className="leaf-day">{weekday}</span>
    </span>
  );
}

export function ToDoPage() {
  const now = useNow();
  const { work, exams, appeals } = useWork(now);
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={ListChecks} />
            {t('To do')}
          </h1>
          <p className="muted">{t('What waits for you in the exams, most pressing first, then the sittings coming up.')}</p>
        </div>
        <Link className="btn secondary" to="/exams/new">
          {t('New exam')}
        </Link>
      </div>
      {exams.isError ? (
        <ErrorNotice error={exams.error} />
      ) : appeals.isError ? (
        <ErrorNotice error={appeals.error} />
      ) : !work ? (
        <Loading />
      ) : (
        <Desk work={work} now={now} />
      )}
    </div>
  );
}

function Desk({ work: w, now }: { work: Work; now: number }) {
  const toCheck = w.typing.reduce((n, s) => n + s.counts.pending, 0);
  const soon = w.coming.filter((s) => Date.parse(s.starts_at) - now < 14 * DAY).length;
  const count = workCount(w);
  return (
    <>
      <div className="stats">
        <Stat value={toCheck} label={t('Papers to check')} />
        <Stat value={w.appeals.length} label={t('Re-checks to answer')} />
        <Stat value={w.ready.length} label={t('Ready to publish')} />
        <Stat value={soon} label={t('Sittings in 14 days')} />
      </div>

      {w.sitting.length > 0 && (
        <Section title={t('Being sat now')}>
          {w.sitting.map((s) => (
            <Row
              key={s.id}
              to={`/exams/sessions/${s.id}`}
              title={sittingName(s)}
              meta={`${s.exam.title}. ${t('Until {time}', { time: clock(s.ends_at) })}${s.room ? `, ${s.room}` : ''}, ${tn(s.counts.seats, '{n} paper', '{n} papers')}.`}>
              <span className="chip accent">{t('Being sat')}</span>
            </Row>
          ))}
        </Section>
      )}

      {count === 0 && w.sitting.length === 0 && (
        <div className="panel todo-calm">
          <b>{t('Nothing waits for you.')}</b>
          <span className="muted small">
            {w.coming[0]
              ? t('The next sitting is {sitting}, {when}.', { sitting: sittingName(w.coming[0]), when: dateTime(w.coming[0].starts_at) })
              : t('No sitting is set for the next 30 days.')}
          </span>
        </div>
      )}

      {w.typing.length > 0 && (
        <Section
          title={t('Papers to type and check')}
          note={t('The answer sheet opens when a sitting is over. Every paper must be checked, or marked absent, late or annulled, before the results go out.')}>
          {w.typing.map((s) => (
            <Row
              key={s.id}
              to={`/exams/sessions/${s.id}`}
              title={sittingName(s)}
              meta={t('{exam}, sat on {when}.', { exam: s.exam.title, when: dateTime(s.starts_at) })}
              action={t('Type papers')}>
              <Progress s={s} />
            </Row>
          ))}
        </Section>
      )}

      {w.appeals.length > 0 && (
        <Section title={t('Re-checks to answer')} note={t('Keep the result with an answer the student reads, or correct the paper: its reason answers the re-check.')}>
          {w.appeals.map((a) => (
            <Row
              key={a.id}
              to={`/exams/sessions/${a.session_id}?seat=${a.seat_id}`}
              title={`${a.student.last_name} ${a.student.first_name}`}
              meta={`${sittingName(a)}, ${a.exam.title}, ${a.group_name}. ${t('Asked {ago}.', { ago: ago(a.created_at, now) })}`}
              action={t('Open the paper')}>
              <blockquote className="todo-quote">{a.reason}</blockquote>
              {a.result && (
                <span className="small muted tabular">
                  {t('{n} of {total}', { n: a.result.correct, total: a.result.total })}
                </span>
              )}
            </Row>
          ))}
        </Section>
      )}

      {(w.ready.length > 0 || w.scheduled.length > 0) && (
        <Section title={t('Ready to publish')} note={t('Publishing writes each checked paper as its student’s term grade and tells the students.')}>
          {w.ready.map((s) => (
            <Row
              key={s.id}
              to={`/exams/sessions/${s.id}`}
              title={sittingName(s)}
              meta={t('{exam}. Every paper is done: {n} checked.', { exam: s.exam.title, n: s.counts.checked })}
              action={t('Publish')}
              primary>
              <span className="chip accent">{t('Ready')}</span>
            </Row>
          ))}
          {w.scheduled.map((s) => (
            <Row key={s.id} to={`/exams/sessions/${s.id}`} title={sittingName(s)} meta={t('{exam}. Goes out {when}.', { exam: s.exam.title, when: dateTime(s.publish_at!) })}>
              <span className="chip success">{t('On time')}</span>
            </Row>
          ))}
        </Section>
      )}

      {(w.retakes.length > 0 || w.emptyRetakes.length > 0) && (
        <Section title={t('Retakes to arrange')} note={t('A retake is on a new variant; its students are chosen by hand, absent and late first.')}>
          {w.retakes.map((r) => (
            <Row
              key={r.main.id}
              to={`/exams/${r.exam.id}?add=${r.main.subject}`}
              title={`${t(SUBJECT[r.main.subject])}, ${r.exam.title}`}
              meta={tn(r.missed, '{n} student was absent or late, and there is no retake yet.', '{n} students were absent or late, and there is no retake yet.')}
              action={t('Add a retake')}
            />
          ))}
          {w.emptyRetakes.map((s) => (
            <Row
              key={s.id}
              to={`/exams/sessions/${s.id}`}
              title={sittingName(s)}
              meta={`${s.exam.title}, ${dateTime(s.starts_at)}. ${t('Nobody sits it yet.')}`}
              action={t('Choose students')}
            />
          ))}
        </Section>
      )}

      <Coming list={w.coming} />
    </>
  );
}

function Section({ title, note, children }: { title: string; note?: string; children: ReactNode }) {
  return (
    <section className="panel">
      <div>
        <h2>{title}</h2>
        {note && <p className="small muted" style={{ margin: '4px 0 0' }}>{note}</p>}
      </div>
      <div className="todo-list">{children}</div>
    </section>
  );
}

function Row({ to, title, meta, action, primary, children }: { to: string; title: string; meta: string; action?: string; primary?: boolean; children?: ReactNode }) {
  return (
    <div className="todo-row">
      <div className="todo-main">
        <Link to={to} className="todo-title">
          {title}
        </Link>
        <div className="small muted">{meta}</div>
      </div>
      <div className="todo-side">{children}</div>
      {action && (
        <Link className={`btn small${primary ? '' : ' secondary'}`} to={to}>
          {action}
        </Link>
      )}
    </div>
  );
}

/** Papers done of all, with how many are typed and not checked yet. */
export function Progress({ s }: { s: ExamSession }) {
  const done = doneOf(s);
  const pct = s.counts.seats ? Math.round((done / s.counts.seats) * 100) : 0;
  return (
    <div className="todo-progress">
      <span className="bar" role="img" aria-label={tn(s.counts.seats, '{done} of {n} paper done', '{done} of {n} papers done', { done })}>
        <span style={{ width: `${pct}%` }} />
      </span>
      <span className="small muted tabular nowrap">
        {t('{done} of {total} done', { done, total: s.counts.seats })}
        {s.counts.entered > 0 ? `, ${tn(s.counts.entered, '{n} typed', '{n} typed')}` : ''}
      </span>
    </div>
  );
}

function Coming({ list }: { list: Sitting[] }) {
  if (list.length === 0) return null;
  const days = new Map<string, Sitting[]>();
  for (const s of list) {
    const d = schoolToday(new Date(s.starts_at));
    days.set(d, [...(days.get(d) ?? []), s]);
  }
  return (
    <section className="panel">
      <h2>{t('Coming up')}</h2>
      {list.length === 0 ? (
        <Empty>{t('Nothing in the next 30 days.')}</Empty>
      ) : (
        <div className="agenda">
          {[...days].map(([day, items]) => (
            <div key={day} className="agenda-day">
              <Leaf date={day} />
              <div className="agenda-items">
                {items.map((s) => (
                  <Link key={s.id} to={`/exams/sessions/${s.id}`} className="agenda-item">
                    <span className="agenda-time tabular">
                      {t('{start} to {end}', { start: clock(s.starts_at), end: clock(s.ends_at) })}
                    </span>
                    <span className="agenda-what">
                      <b>{sittingName(s)}</b>
                      <span className="small muted">{s.exam.title}</span>
                    </span>
                    <span className="agenda-where small">
                      {s.room ? s.room : <span className="chip warning">{t('No room yet')}</span>}
                      {s.teacher && <span className="muted">{s.teacher.name}</span>}
                    </span>
                    <span className="small muted tabular nowrap">
                      {tn(s.counts.seats, '{n} paper', '{n} papers')}
                    </span>
                  </Link>
                ))}
              </div>
            </div>
          ))}
        </div>
      )}
    </section>
  );
}
