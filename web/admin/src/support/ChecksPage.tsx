import { ClipboardCheck } from 'lucide-react';
import { Link, useParams, useSearchParams } from 'react-router';

import type { Schemas } from '../api/client';
import { useHomeworkCheck, useHomeworkChecks, type HomeworkCheckSummary } from '../api/hooks';
import { Empty, ErrorNotice, Loading, OfficeSelect, PageIcon, useOfficeParam } from '../components/ui';
import { msg, t } from '../i18n';
import { clock, isDate, mediumDate, schoolToday } from '../lib/dates';
import { useNow } from '../lib/now';

// The support teachers' homework checks (spec 43.3), read only: a day's
// checks of the admin's branches, and one check with its students' marks.
// Support teachers mark them in the phone app; one left unfinished is
// closed after its day and nobody is told.

const STATUS: Record<string, { label: string; tone: string }> = {
  open: { label: msg('Open|check'), tone: 'accent' },
  finished: { label: msg('Finished|check'), tone: 'success' },
  closed: { label: msg('Not finished'), tone: 'warning' },
};

export function StatusChip({ c }: { c: Pick<HomeworkCheckSummary, 'status'> }) {
  const s = STATUS[c.status] ?? { label: c.status, tone: 'plain' };
  return <span className={`chip ${s.tone}`}>{t(s.label)}</span>;
}

/** ?day=, today by default. */
export function useDayParam(): [string, (d: string) => void] {
  const now = useNow();
  const [params, setParams] = useSearchParams();
  const day = isDate(params.get('day')) ? params.get('day')! : schoolToday(new Date(now));
  const set = (d: string) =>
    setParams(
      (p) => {
        p.set('day', d);
        return p;
      },
      { replace: true },
    );
  return [day, set];
}

export function SupportChecksPage() {
  const [day, setDay] = useDayParam();
  const [officeId, setOfficeId] = useOfficeParam();
  const q = useHomeworkChecks(day, officeId);
  const checks = q.data?.checks ?? [];
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={ClipboardCheck} />
            {t('Homework checks')}
          </h1>
          <p className="muted">{t('At the start of each lesson, the teacher’s support teacher marks every student’s homework done or not done in the phone app. When they finish, the parents of those not done are told, unless the student was absent.')}</p>
        </div>
      </div>
      <div className="toolbar">
        <input className="input" type="date" value={day} onChange={(e) => e.target.value && setDay(e.target.value)} aria-label={t('Day')} style={{ width: 160 }} />
        <OfficeSelect value={officeId} onChange={setOfficeId} />
      </div>
      {q.isPending ? (
        <Loading />
      ) : q.isError ? (
        <ErrorNotice error={q.error} />
      ) : checks.length === 0 ? (
        <Empty>{t('No checks this day: no lesson of a teacher with a support teacher.')}</Empty>
      ) : (
        <div className="panel">
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{t('Lesson')}</th>
                  <th>{t('Group')}</th>
                  <th>{t('Support teacher')}</th>
                  <th>{t('Marked')}</th>
                  <th>{t('Not done')}</th>
                  <th>{t('Status')}</th>
                </tr>
              </thead>
              <tbody>
                {checks.map((c) => (
                  <tr key={c.id}>
                    <td className="nowrap tabular">{clock(c.starts_at)}</td>
                    <td>
                      <Link to={`/support/checks/${c.id}`}>{c.group.name}</Link>
                      <div className="small faint">{c.group.office}</div>
                    </td>
                    <td className="small">{c.support_teacher?.name}</td>
                    <td className="tabular">{t('{marked} of {students}', { marked: c.marked, students: c.students })}</td>
                    <td className="tabular">{c.not_done}</td>
                    <td>
                      <StatusChip c={c} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}
    </div>
  );
}

const CHANNEL: Record<string, string> = { sms: msg('SMS'), telegram: msg('Telegram'), app: msg('App'), none: msg('Nobody') };
const ALERT: Record<string, string> = { pending: msg('Waiting|alert'), sent: msg('Sent'), failed: msg('Failed'), skipped: msg('Not sent'), sending: msg('Sending'), unknown: msg('Unclear, not sent again') };

export const channelName = (c: string) => (CHANNEL[c] ? t(CHANNEL[c]) : c);
export const alertStatus = (s: string) => (ALERT[s] ? t(ALERT[s]) : s);

/** The mistakes the app had no more similar problems for, with how many were right. */
function ranOut(app: Schemas['HomeworkAppState'] | null): string {
  return (app?.lessons ?? [])
    .flatMap(({ homework: h }) => h.exhausted.map((id) => t('{item}: {n} of 3 similar problems right, no more left', { item: id, n: h.similar_right[id] ?? 0 })))
    .join('; ');
}

export function SupportCheckPage() {
  const id = useParams().id ?? '';
  const q = useHomeworkCheck(id);
  if (q.isPending) return <Loading />;
  if (q.isError) return <ErrorNotice error={q.error} />;
  const c = q.data;
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <div className="small">
            <Link to={`/support/checks?day=${c.day}`}>{t('Homework checks')}</Link>
          </div>
          <h1>
            <PageIcon icon={ClipboardCheck} />
            {c.group.name}
          </h1>
          <p className="muted">
            {t('{day}, the lesson at {time}. Support teacher: {name}. Teachers: {teachers}.', {
              day: c.day,
              time: clock(c.starts_at),
              name: c.support_teacher?.name ?? '',
              teachers: c.teachers.map((x) => x.name).join(', '),
            })}
          </p>
        </div>
        <StatusChip c={c} />
      </div>
      <div className="panel">
        <h2>{t('What it covers')}</h2>
        <p className="small muted" style={{ marginTop: 0 }}>
          {c.covers_from ? t('The homework given since the group’s previous check ({when}).', { when: mediumDate(c.covers_from) }) : t('The homework given before this lesson (the group’s first check).')}{' '}
          {c.lessons.length > 0
            ? t('In the app: {lessons}.', { lessons: c.lessons.map((l) => t('lesson {n}, {title}', { n: l.number, title: l.title })).join('; ') })
            : t('No lesson in the app: paper or PDF homework only.')}
        </p>
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>{t('Student')}</th>
                <th>{t('In the app')}</th>
                <th>{t('Mark')}</th>
              </tr>
            </thead>
            <tbody>
              {c.cards.map((s) => (
                <tr key={s.client_id}>
                  <td>
                    {s.last_name} {s.first_name}
                  </td>
                  <td className="small">
                    {s.app === null || s.app.done_in_app === null ? (
                      <span className="faint">{t('Nothing in the app')}</span>
                    ) : s.app.done_in_app ? (
                      <span className="chip success">{t('Done in the app')}</span>
                    ) : (
                      <span className="chip warning">{t('Not done in the app')}</span>
                    )}
                    {ranOut(s.app) && <div className="faint">{ranOut(s.app)}</div>}
                  </td>
                  <td className="small">
                    {s.attendance === 'absent' && <span className="chip plain">{t('Absent|alert')}</span>}{' '}
                    {s.mark === null ? (
                      s.attendance !== 'absent' && <span className="faint">{t('Not marked')}</span>
                    ) : (
                      <>
                        <span className={`chip ${s.mark.done ? 'success' : 'danger'}`}>{s.mark.done ? t('Done') : t('Not done')}</span>{' '}
                        <span className="faint">{t('{name}, {when}', { name: s.mark.by.name, when: clock(s.mark.marked_at) })}</span>
                      </>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
      {c.status === 'finished' && (
        <div className="panel">
          <h2>{t('Parents told')}</h2>
          {c.alerts.length === 0 ? (
            <Empty>
              {c.cards.some((s) => s.mark?.done === false)
                ? t('Nobody was told yet: the alerts wait for the lesson’s attendance.')
                : t('Everyone did their homework: nobody was told.')}
            </Empty>
          ) : (
            <div className="toolbar" style={{ gap: 14 }}>
              {c.alerts.map((a) => (
                <span key={a.channel + a.status} className="small">
                  {channelName(a.channel)}: {alertStatus(a.status)} <b className="tabular">{a.count}</b>
                </span>
              ))}
              <Link className="small" to={`/support/alerts?day=${c.day}`}>
                {t('The alerts of the day')}
              </Link>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
