import { CalendarCheck } from 'lucide-react';
import { Link, useParams } from 'react-router';

import { ApiError, describe } from '../api/client';
import { useSession, useSetMark, type Mark, type Session } from '../api/hooks';
import { ErrorNotice, Loading, MarkChip, Notice, Stat, WriteChip, PageIcon } from '../components/ui';
import { msg, t, tn, tx } from '../i18n';
import { cap, clock, dateTime, longDate } from '../lib/dates';

const STATES = [
  { state: 'present', label: msg('Present') },
  { state: 'late', label: msg('Late') },
  { state: 'absent', label: msg('Absent') },
] as const;

// A mark inside a line of the history: "late → Present".
const STATE_LABEL: Record<string, string> = { pending: msg('not scanned'), present: msg('present'), late: msg('late'), absent: msg('absent') };

/** A mark's name inside a line, in the panel's language; an unknown one as it is. */
function stateName(state: string): string {
  const label = STATE_LABEL[state];
  return label ? t(label) : state;
}

// One lesson's attendance: every mark, who set it, and corrections.
export function SessionPage() {
  const { id = '' } = useParams();
  const session = useSession(id);
  const setMark = useSetMark(id);

  if (session.isPending) return <Loading />;
  if (session.isError) {
    const notFound = session.error instanceof ApiError && session.error.status === 404;
    return (
      <div className="stack">
        <BackLink />
        {notFound ? (
          <Notice tone="warning" title={t('No such lesson')}>
            {t('It doesn’t exist, or it’s in a branch you don’t have access to.')}
          </Notice>
        ) : (
          <ErrorNotice error={session.error} />
        )}
      </div>
    );
  }
  const s = session.data;
  const busy = setMark.isPending ? setMark.variables.clientId : undefined;

  return (
    <div className="stack">
      <BackLink date={s.date} />
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={CalendarCheck} />
            {s.group_name}</h1>
          <p className="muted">
            {cap(longDate(s.date))}, {clock(s.starts_at)}–{clock(s.ends_at)}
            {s.office && `, ${s.office}`}
          </p>
        </div>
        <span className={`chip ${s.status === 'open' ? 'accent' : 'success'}`}>
          {s.status === 'open' ? t('In progress') : t('Finished|lesson')}
        </span>
      </div>

      <div className="stats">
        <Stat value={s.counts.present} label={t('Present')} />
        <Stat value={s.counts.late} label={t('Late')} />
        <Stat value={s.counts.absent} label={t('Absent')} />
        {s.status === 'open' && <Stat value={s.counts.pending} label={t('Not scanned yet')} />}
      </div>

      <p className="small muted" style={{ margin: 0 }}>
        {[
          t('Started by {name} at {time}.', { name: s.opened_by, time: clock(s.opened_at) }),
          s.finished_at &&
            (s.finished_by === 'auto'
              ? t('Finished automatically at {time}.', { time: clock(s.finished_at) })
              : t('Finished by the teacher at {time}.', { time: clock(s.finished_at) })),
          t('Late means scanned after {time}.', { time: clock(s.late_after) }),
        ]
          .filter(Boolean)
          .join(' ')}
      </p>

      {setMark.isError && (
        <Notice tone="error" title={t('Couldn’t change the mark')}>
          {describe(setMark.error)}
        </Notice>
      )}

      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>{t('Student')}</th>
              <th>{t('Mark')}</th>
              <th>{t('How')}</th>
              <th>HolliHop</th>
            </tr>
          </thead>
          <tbody>
            {s.marks.map((m) => (
              <tr key={m.client_id}>
                <td>
                  {m.first_name} {m.last_name}
                </td>
                <td>
                  <div className="seg" role="group" aria-label={t('Mark for {name}', { name: `${m.first_name} ${m.last_name}` })}>
                    {STATES.map(({ state, label }) => (
                      <button
                        key={state}
                        type="button"
                        className={m.state === state ? `on ${state}` : undefined}
                        aria-pressed={m.state === state}
                        disabled={busy !== undefined}
                        onClick={() => m.state !== state && setMark.mutate({ clientId: m.client_id, state })}>
                        {t(label)}
                      </button>
                    ))}
                  </div>
                  {busy === m.client_id && <span className="spinner" style={{ marginLeft: 8 }} aria-label={t('Saving…')} />}
                </td>
                <td className="small muted">{how(m)}</td>
                <td>{m.hollihop ? <WriteChip status={m.hollihop.status} /> : <span className="faint small">—</span>}</td>
              </tr>
            ))}
            {s.marks.length === 0 && (
              <tr>
                <td colSpan={4} className="empty">
                  {t('No students on this lesson’s list.')}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
      <p className="small faint" style={{ margin: 0 }}>
        {t('Your corrections are saved with your name and sent to HolliHop; the teacher can’t change them back. Billing isn’t touched here: an absence stays billed unless you unbill it in HolliHop.')}
      </p>

      <History session={s} />
    </div>
  );
}

function how(m: Mark): string {
  switch (m.source) {
    case 'scan':
      return m.scanned_at ? t('Scanned at {time}', { time: clock(m.scanned_at) }) : t('Scanned');
    case 'teacher':
      return t('Marked by the teacher');
    case 'admin':
      return t('Corrected by the office');
    case 'auto':
      return t('Didn’t scan');
    default:
      return t('Waiting for a scan');
  }
}

function History({ session }: { session: Session }) {
  const changes = session.history;
  return (
    <section className="card">
      <div className="card-head">
        <h2>{t('History')}</h2>
        <span className="small faint">{tn(changes.length, '{n} change', '{n} changes')}</span>
      </div>
      {changes.length === 0 ? (
        <p className="muted" style={{ margin: 0 }}>
          {t('Nothing yet.')}
        </p>
      ) : (
        <ol className="timeline">
          {changes.map((c, i) => (
            <li key={i}>
              <span className="tabular faint" title={dateTime(c.at)}>
                {clock(c.at)}
              </span>
              <span>
                {c.actor_kind === 'student' ? (
                  tx('{name} scanned: {mark}', { name: <b>{c.student_name}</b>, mark: <MarkChip state={c.to} /> })
                ) : c.actor_kind === 'system' ? (
                  tx('{name} didn’t scan: {mark} when attendance finished', { name: <b>{c.student_name}</b>, mark: <MarkChip state={c.to} /> })
                ) : (
                  <>
                    <b>{c.student_name}</b> {stateName(c.from)} → <MarkChip state={c.to} />{' '}
                    <span className="muted">
                      {c.actor_kind === 'admin'
                        ? t('by {name} (office)', { name: c.actor_name || t('unknown') })
                        : t('by {name} (teacher)', { name: c.actor_name || t('unknown') })}
                    </span>
                  </>
                )}
              </span>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}

function BackLink({ date }: { date?: string }) {
  return (
    <div>
      <Link to={date ? `/lessons?date=${date}` : '/lessons'}>‹ {t('Lessons')}</Link>
    </div>
  );
}
