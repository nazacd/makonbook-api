import { LifeBuoy } from 'lucide-react';
import { useState, type FormEvent } from 'react';
import { Link, useNavigate, useParams } from 'react-router';

import {
  useCancelSupportSession,
  useChangeSupportTeacher,
  useRemoveSupportTeacher,
  useSupportHours,
  useSupportTeacher,
  type SupportSession,
  type SupportTeacherDetail,
} from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { num, t, tn } from '../i18n';
import { dateTime } from '../lib/dates';
import { useNow } from '../lib/now';
import { quoted } from '../school/charts';
import { AttachedTeachers } from './Attached';
import { AccountPanel, DeletedNotice, SupportLog, SwitchPanel } from './Account';
import { PublicPhoto } from './PublicPhoto';
import { AboutFields, BookedBy, BranchAndSubjects, HoursEditor, recordInput, SessionChip, sessionWhen, Stars, STUDENT_STATUS, SUBJECT, type SupportRecord } from './common';

// A support teacher (spec 36.2): the record the office keeps, the weekly
// hours, what is planned and waiting, what was held and the reviews.

export function SupportTeacherPage() {
  const id = Number(useParams().id);
  const q = useSupportTeacher(id);
  if (q.isPending) return <Loading />;
  if (q.isError) return <ErrorNotice error={q.error} />;
  return <Teacher key={q.data.profile.id} data={q.data} />;
}

function Teacher({ data }: { data: SupportTeacherDetail }) {
  const p = data.profile;
  const navigate = useNavigate();
  const now = useNow();
  const change = useChangeSupportTeacher(p.id);
  const hours = useSupportHours(p.id);
  const remove = useRemoveSupportTeacher(p.id);
  const [record, setRecord] = useState<SupportRecord>({
    office: p.office.id,
    subjects: p.subjects.length === 0 ? ['english', 'math'] : p.subjects,
    headline: p.headline,
    bio: p.bio,
    languages: p.languages,
    room: p.room,
    link: p.meeting_link,
    notice: p.notice_hours,
  });
  const [saved, setSaved] = useState(false);
  const offices = data.offices.some((o) => o.id === p.office.id) ? data.offices : [p.office, ...data.offices];
  const waiting = data.waiting.reduce((n, w) => n + w.requests.length, 0);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    setSaved(false);
    change.mutate(recordInput(record, p.active), { onSuccess: () => setSaved(true) });
  };

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <div className="small">
            <Link to="/support/teachers">{t('Support teachers')}</Link>
          </div>
          <h1>
            <PageIcon icon={LifeBuoy} />
            {p.name} {data.account && <span className="chip accent">{t('Added here')}</span>}
          </h1>
          <p className="muted">
            {data.added_by
              ? t('Support teacher of {branch}. Added by {who} on {when}.', { branch: p.office.name, who: data.added_by, when: dateTime(data.added_at) })
              : t('Support teacher of {branch}. Added by someone on {when}.', { branch: p.office.name, when: dateTime(data.added_at) })}
          </p>
        </div>
        {!data.off_at && (
          <div className="toolbar">
            <span className="small muted">{p.active ? t('Students find them') : t('Hidden from students')}</span>
            <button
              className={`switch ${p.active ? 'on' : ''}`}
              role="switch"
              aria-checked={p.active}
              aria-label={t('Students find them')}
              disabled={change.isPending}
              onClick={() =>
                change.mutate({
                  office_id: p.office.id,
                  active: !p.active,
                  subjects: p.subjects,
                  headline: p.headline,
                  bio: p.bio,
                  languages: p.languages,
                  room: p.room,
                  meeting_link: p.meeting_link,
                  notice_hours: p.notice_hours,
                })
              }>
              <span />
            </button>
          </div>
        )}
      </div>
      {data.deleted && <DeletedNotice />}
      {(data.off_at || data.can_switch_on) && <SwitchPanel data={data} />}
      {data.overlaps.length > 0 && (
        <Notice tone="warning" title={t('Planned lessons at one hour')}>
          {t('Two accounts of theirs became one, and both had a lesson then. Both are kept: cancel one of each two below.')}
          <ul style={{ margin: '6px 0 0', paddingLeft: 18 }}>
            {data.overlaps.map((o) => (
              <li key={o.sessions.join()}>{t('{when}: {topics}', { when: dateTime(o.starts_at), topics: o.topics.join(', ') })}</li>
            ))}
          </ul>
        </Notice>
      )}
      {!data.employed && !data.account && !data.off_at && !data.can_switch_on && !data.deleted && (
        <Notice tone="warning" title={t('Gone from HolliHop')}>
          {t('HolliHop says they were fired or no longer lists them, so students don’t see them and they can’t sign in. Their sessions and history stay here.')}
        </Notice>
      )}
      {!p.active && data.employed && !data.off_at && (
        <Notice tone="info">
          {t('Turned off: students don’t find them and can’t ask them for a topic. They still see their planner, and what is planned stays planned.')}
        </Notice>
      )}

      <div className="stats">
        <div className="stat">
          <b>{waiting}</b>
          <span>{t('Waiting|requests')}</span>
        </div>
        <div className="stat">
          <b>{data.sessions.length}</b>
          <span>{t('Planned')}</span>
        </div>
        <div className="stat">
          <b>{data.history.filter((s) => s.status === 'done').length}</b>
          <span>{t('Held in 60 days')}</span>
        </div>
        <div className="stat">
          <b>{data.reviews.length > 0 ? num(data.average, { minimumFractionDigits: 1, maximumFractionDigits: 1 }) : '0'}</b>
          <span>{data.reviews.length > 0 ? tn(data.reviews.length, 'Out of 5, from {n} rating', 'Out of 5, from {n} ratings') : t('No ratings yet')}</span>
        </div>
      </div>

      {data.account && <AccountPanel key={JSON.stringify(data.account)} data={data} account={data.account} />}

      {!data.off_at && <PublicPhoto data={data} />}

      {!data.off_at && <AttachedTeachers id={p.id} name={p.name} />}

      {!data.off_at && (
        <div className="grid-2" style={{ alignItems: 'start' }}>
          <form className="panel" onSubmit={submit}>
            <h2>{t('What students read')}</h2>
            <BranchAndSubjects value={record} onChange={setRecord} offices={offices} />
            <AboutFields value={record} onChange={setRecord} />
            {change.isError && <ErrorNotice error={change.error} title={t('Not saved')} />}
            <div className="toolbar">
              <button className="btn" type="submit" disabled={change.isPending || record.subjects.length === 0}>
                {change.isPending ? t('Saving…') : t('Save')}
              </button>
              <span className="small muted">{record.subjects.length === 0 ? t('Choose at least one subject.') : saved ? t('Saved.') : ''}</span>
            </div>
          </form>

          <div className="panel">
            <h2>{t('Weekly hours')}</h2>
            <p className="small muted" style={{ marginTop: 0 }}>
              {t('School time. Sessions are planned inside these windows; students see them on the teacher’s card.')}
            </p>
            <HoursEditor
              key={JSON.stringify(data.hours)}
              hours={data.hours}
              saving={hours.isPending}
              onSave={(h) => hours.mutate(h)}
              error={hours.isError ? <ErrorNotice error={hours.error} title={t('Not saved')} /> : undefined}
            />
          </div>
        </div>
      )}

      <div className="panel">
        <h2>
          {t('Waiting|requests')} <span className="muted tabular">{waiting}</span>
        </h2>
        {data.waiting.length === 0 ? (
          <Empty>{t('Nobody is waiting for a time.')}</Empty>
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{t('Topic')}</th>
                  <th>{t('Student')}</th>
                  <th>{t('Their note')}</th>
                  <th>{t('Asked|date')}</th>
                </tr>
              </thead>
              <tbody>
                {data.waiting.flatMap((w) =>
                  w.requests.map((r, i) => (
                    <tr key={r.id}>
                      <td>{i === 0 && <b>{w.topic.name}</b>}</td>
                      <td>{r.student.name}</td>
                      <td className="small">{r.note || <span className="faint">{t('None')}</span>}</td>
                      <td className="small nowrap">{dateTime(r.created_at)}</td>
                    </tr>
                  )),
                )}
              </tbody>
            </table>
          </div>
        )}
      </div>

      <Sessions title={t('Planned')} list={data.sessions} now={now} empty={t('Nothing planned.')} />
      <Sessions title={t('Held and cancelled, 60 days')} list={data.history} now={now} empty={t('Nothing yet.')} />

      <div className="panel">
        <h2>{t('Reviews')}</h2>
        <p className="small muted" style={{ marginTop: 0 }}>
          {t('Students rate a lesson they had. The teacher reads them without names; the office reads who wrote them.')}
        </p>
        {data.reviews.length === 0 ? (
          <Empty>{t('No ratings yet.')}</Empty>
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{t('Rating')}</th>
                  <th>{t('Student')}</th>
                  <th>{t('Topic')}</th>
                  <th>{t('What they wrote')}</th>
                  <th>{t('When')}</th>
                </tr>
              </thead>
              <tbody>
                {data.reviews.map((r, i) => (
                  <tr key={i}>
                    <td className="nowrap">
                      <Stars value={r.rating} />
                    </td>
                    <td>{r.student}</td>
                    <td className="small">{r.topic}</td>
                    <td className="small">{r.feedback || <span className="faint">{t('Nothing')}</span>}</td>
                    <td className="small nowrap">{dateTime(r.at)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      <SupportLog log={data.log} />

      {!data.off_at && !data.can_switch_on && !data.removable && <SwitchPanel data={data} />}
      {data.removable && !data.off_at && (
        <div className="panel">
          <div className="setting">
            <span>
              <b>{t('Remove')}</b>
              <div className="small muted">{t('They have never had a request, so they can be taken off the list entirely. Once they have, switch them off instead.')}</div>
            </span>
            <button
              className="btn danger"
              disabled={remove.isPending}
              onClick={() =>
                window.confirm(t('Remove {name} from the support teachers?', { name: p.name })) &&
                remove.mutate(undefined, { onSuccess: () => void navigate('/support/teachers', { replace: true }) })
              }>
              {t('Remove')}
            </button>
          </div>
          {remove.isError && <ErrorNotice error={remove.error} title={t('Not removed')} />}
        </div>
      )}
    </div>
  );
}

export function Sessions({ title, list, now, empty, teacher }: { title: string; list: (SupportSession & { teacher?: { name: string }; office?: { name: string } })[]; now: number; empty: string; teacher?: boolean }) {
  const cancel = useCancelSupportSession();
  return (
    <div className="panel">
      <h2>
        {title} <span className="muted tabular">{list.length}</span>
      </h2>
      {cancel.isError && <ErrorNotice error={cancel.error} title={t('Not cancelled')} />}
      {list.length === 0 ? (
        <Empty>{empty}</Empty>
      ) : (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>{t('When')}</th>
                {teacher && <th>{t('Teacher')}</th>}
                <th>{t('Topic')}</th>
                <th>{t('Where')}</th>
                <th>{t('Students')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {list.map((s) => (
                <tr key={s.id}>
                  <td className="small nowrap">{sessionWhen(s)}</td>
                  {teacher && (
                    <td className="small">
                      {s.teacher?.name}
                      {s.office && <div className="faint">{s.office.name}</div>}
                    </td>
                  )}
                  <td>
                    {s.topic.name}
                    <div className="small faint">
                      {t(SUBJECT[s.topic.subject])}
                      {s.status === 'scheduled' &&
                        `, ${
                          s.open
                            ? tn(s.capacity, '{taken} of {n} seat', '{taken} of {n} seats', { taken: s.taken })
                            : tn(s.capacity, '{taken} of {n} seat, closed to new students', '{taken} of {n} seats, closed to new students', { taken: s.taken })
                        }`}
                    </div>
                    <BookedBy s={s} />
                  </td>
                  <td className="small">
                    {s.room || (s.meeting_link ? t('Online') : <span className="faint">{t('Not set')}</span>)}
                    {s.room && s.meeting_link && <div className="faint">{t('and online')}</div>}
                  </td>
                  <td className="small">
                    {s.students.length === 0 ? (
                      s.status !== 'cancelled' && <span className="faint">{t('Nobody')}</span>
                    ) : (
                      s.students.map((st) => (
                        <div key={st.request_id}>
                          {st.student.name}
                          {st.status !== 'booked' && STUDENT_STATUS[st.status] && <span className="faint"> ({t(STUDENT_STATUS[st.status]!).toLowerCase()})</span>}
                          {st.note && <div className="faint">{quoted(st.note)}</div>}
                        </div>
                      ))
                    )}
                    {s.status === 'cancelled' && (
                      <div className="faint">
                        {s.cancel_reason
                          ? t('Why cancelled: {reason}', { reason: s.cancel_reason })
                          : s.students.some((x) => x.booked_by)
                            ? t('Cancelled; the teacher who booked it was told.')
                            : t('Cancelled; its students went back to waiting.')}
                      </div>
                    )}
                  </td>
                  <td className="nowrap">
                    <SessionChip s={s} now={now} />
                    {s.status === 'scheduled' && now < Date.parse(s.starts_at) && (
                      <button
                        className="btn link small"
                        style={{ marginLeft: 10 }}
                        disabled={cancel.isPending}
                        onClick={() => {
                          const reason = window.prompt(
                            s.bookings.length > 0
                              ? t('Cancel this session? Its students are told, and the teacher who booked can choose another time. Why (they read it):')
                              : t('Cancel this session? Its students go back to waiting. Why (they read it):'),
                          );
                          if (reason !== null) cancel.mutate({ id: s.id, reason: reason.trim() });
                        }}>
                        {t('Cancel')}
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
