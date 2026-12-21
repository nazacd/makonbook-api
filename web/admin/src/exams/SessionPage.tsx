import { ClipboardCheck } from 'lucide-react';
import { useEffect, useState, type FormEvent } from 'react';
import { Link, useNavigate, useParams } from 'react-router';

import { useAddExamSeats, useDeleteExamSession, useExam, useExamOptions, useExamSession, usePublishExamSession, useUpdateExamSession, type ExamSessionDetail } from '../api/hooks';
import { Empty, ErrorNotice, Loading, PageIcon } from '../components/ui';
import { msg, t, tn, tx } from '../i18n';
import { clock, dateTime } from '../lib/dates';
import { useNow } from '../lib/now';
import { EXAM_NAME, fromLocal, SeatChip, SittingChip, sittingName, stageOf, STATUS, toLocal, type ExamKind } from './common';
import { AnswerSheet, SheetOpens } from './Sheet';
import { Progress } from './ToDo';

// A sitting (spec 35.2 to 35.4, D59): before it is over, who sits it; once
// over, its answer sheet, which the examiners type here, and publishing; a
// retake's students are chosen here too.

/** What publishing does to the grades, by the exam's kind. */
const IS_GRADE: Record<ExamKind, string> = {
  monthly: msg('Each checked paper is its student’s monthly grade.'),
  midterm: msg('Each checked paper is its student’s mid-term grade.'),
  final: msg('Each checked paper is its student’s final grade.'),
};
const BECOMES: Record<ExamKind, string> = {
  monthly: msg('Each checked paper becomes its student’s monthly grade (right answers out of {n}), and the students are told.'),
  midterm: msg('Each checked paper becomes its student’s mid-term grade (right answers out of {n}), and the students are told.'),
  final: msg('Each checked paper becomes its student’s final grade (right answers out of {n}), and the students are told.'),
};

export function ExamSessionPage() {
  const { id = '' } = useParams();
  const session = useExamSession(id);
  const now = useNow();
  const s = session.data;
  // The key comes once the sitting is over: fetch it then.
  const ended = !!s && now >= Date.parse(s.ends_at) && s.key.length === 0 && !s.published_at && s.questions > 0;
  const { refetch } = session;
  useEffect(() => {
    if (ended) void refetch();
  }, [ended, refetch]);
  if (session.isPending) return <Loading />;
  if (session.isError) return <ErrorNotice error={session.error} />;
  return <Sitting s={session.data} now={now} />;
}

function Sitting({ s, now }: { s: ExamSessionDetail; now: number }) {
  const exam = useExam(s.exam.id);
  const editable = exam.data?.editable ?? false;
  const addSeats = useAddExamSeats(s.id);
  const remove = useDeleteExamSession(s.id);
  const navigate = useNavigate();
  const [editing, setEditing] = useState(false);
  const touched = s.counts.seats !== s.counts.pending || s.counts.entered > 0;
  const stage = stageOf(s, now);
  const over = stage !== 'coming' && stage !== 'sitting';

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <div className="small">
            <Link to="/exams">{t('Exams')}</Link> / <Link to={`/exams/${s.exam.id}`}>{s.exam.title}</Link>
          </div>
          <h1>
            <PageIcon icon={ClipboardCheck} />
            {sittingName(s)}
            {!s.retake && <span className="h1-note">{t('main sitting')}</span>}
          </h1>
          <p className="muted">
            {t('{start} to {end}', { start: dateTime(s.starts_at), end: clock(s.ends_at) })}, {tn(s.minutes, '{n} minute', '{n} minutes')}
            {s.room ? `, ${s.room}` : ''}. {t('Variant {code}', { code: s.test_code })}, {tn(s.questions, '{n} question', '{n} questions')}.
            {s.teacher ? ` ${t('{name} is in the room.', { name: s.teacher.name })}` : ''}
          </p>
        </div>
        <div className="toolbar">
          <SittingChip s={s} now={now} />
          {editable && !s.published_at && (
            <button className="btn secondary small" onClick={() => setEditing(!editing)}>
              {editing ? t('Close') : t('Change time or room')}
            </button>
          )}
          {editable && !touched && !s.published_at && (
            <button
              className="btn danger small"
              disabled={remove.isPending}
              onClick={() => window.confirm(t('Delete the {sitting} sitting?', { sitting: sittingName(s) })) && remove.mutate(undefined, { onSuccess: () => void navigate(`/exams/${s.exam.id}`, { replace: true }) })}>
              {t('Delete')}
            </button>
          )}
        </div>
      </div>
      {remove.isError && <ErrorNotice error={remove.error} title={t('Not deleted')} />}
      {editing && <EditSitting s={s} onDone={() => setEditing(false)} />}

      {over && <Publishing s={s} editable={editable} />}
      {!over && s.seats.length > 0 && <SheetOpens s={s} />}

      {s.retake && !s.published_at && editable && <Candidates s={s} onAdd={(ids) => addSeats.mutate(ids)} busy={addSeats.isPending} />}
      {addSeats.isError && <ErrorNotice error={addSeats.error} title={t('Not added')} />}

      {over && s.seats.length > 0 ? (
        // Whether the papers can be typed comes with the exam: the sheet waits for it, so it opens ready to type.
        exam.isPending ? (
          <Loading />
        ) : (
          <AnswerSheet key={s.id} s={s} editable={editable} />
        )
      ) : (
        <Students s={s} editable={editable} onAddNew={() => addSeats.mutate([])} busy={addSeats.isPending} />
      )}
    </div>
  );
}

/** Before the sitting is over (or with nobody in it): who sits it. */
function Students({ s, editable, onAddNew, busy }: { s: ExamSessionDetail; editable: boolean; onAddNew: () => void; busy: boolean }) {
  const groups = [...new Set(s.seats.map((p) => p.group.name))];
  return (
    <div className="panel">
      <div className="card-head">
        <h2 style={{ margin: 0 }}>
          {t('Who sits it')} <span className="muted tabular">{s.seats.length}</span>
        </h2>
        {!s.retake && !s.published_at && editable && (
          <button className="btn secondary small" disabled={busy} onClick={onAddNew} title={t('Students who joined the groups since the sitting was added')}>
            {t('Add new students')}
          </button>
        )}
      </div>
      {s.seats.length === 0 ? (
        <Empty>{s.retake ? t('Nobody sits this retake yet: add students above.') : t('Nobody in the groups now.')}</Empty>
      ) : (
        <>
          {groups.length > 1 && <p className="small muted" style={{ margin: 0 }}>{groups.join(', ')}</p>}
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{t('Student')}</th>
                  <th>{t('Group')}</th>
                  <th>{t('Paper')}</th>
                </tr>
              </thead>
              <tbody>
                {s.seats.map((p) => (
                  <tr key={p.id}>
                    <td>
                      {p.student.last_name} {p.student.first_name}
                    </td>
                    <td className="small">{p.group.name}</td>
                    <td>
                      <SeatChip status={p.status} entered={p.entered} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
    </div>
  );
}

/** Where the results stand: what is left before they can go out, publishing now or at a time, or when they went out. */
function Publishing({ s, editable }: { s: ExamSessionDetail; editable: boolean }) {
  const publish = usePublishExamSession(s.id);
  const [when, setWhen] = useState('');
  const kind = s.exam.kind;
  if (s.published_at) {
    return (
      <div className="publish-strip published">
        <div>
          {s.published_by
            ? tx('{published} by {name}.', { published: <b>{t('Published {when}', { when: dateTime(s.published_at) })}</b>, name: s.published_by })
            : tx('{published} at the time set.', { published: <b>{t('Published {when}', { when: dateTime(s.published_at) })}</b> })}
          <div className="small muted">
            {t(IS_GRADE[kind])} {t('To change a paper, correct it below with a reason: the student is told.')}
          </div>
        </div>
        {s.counts.appeals > 0 && <span className="chip warning">{tn(s.counts.appeals, '{n} re-check to answer', '{n} re-checks to answer')}</span>}
      </div>
    );
  }
  return (
    <div className={`publish-strip${s.ready ? ' ready' : ''}`}>
      <div className="publish-what">
        <b>
          {s.ready
            ? t('Ready to publish')
            : s.counts.pending > 0
              ? tn(s.counts.pending, '{n} paper to check before the results can go out', '{n} papers to check before the results can go out')
              : s.waiting}
        </b>
        <Progress s={s} />
        <div className="small muted">
          {t(BECOMES[kind], { n: s.questions })} {t('Absent and late papers leave the grades alone.')}
          {s.publish_at &&
            ` ${s.ready ? t('Set to go out {when}.', { when: dateTime(s.publish_at) }) : t('Set to go out {when}, or as soon after as every paper is done.', { when: dateTime(s.publish_at) })}`}
        </div>
      </div>
      {editable && (
        <div className="publish-do">
          <button className="btn" disabled={!s.ready || publish.isPending} onClick={() => window.confirm(t('Publish the {exam}? Students see their results at once.', { exam: `${t(EXAM_NAME[kind])}, ${sittingName(s)}` })) && publish.mutate(null)}>
            {t('Publish now')}
          </button>
          <div className="toolbar">
            <input className="input" type="datetime-local" value={when} onChange={(e) => setWhen(e.target.value)} aria-label={t('Publish at (Tashkent time)')} style={{ width: 'auto' }} />
            <button className="btn secondary small" disabled={when === '' || publish.isPending} onClick={() => publish.mutate(fromLocal(when), { onSuccess: () => setWhen('') })}>
              {s.publish_at ? t('Change the time') : t('Publish then')}
            </button>
            {s.publish_at && (
              <button className="btn danger small" disabled={publish.isPending} onClick={() => publish.mutate('cancel')}>
                {t('Don’t publish then')}
              </button>
            )}
          </div>
        </div>
      )}
      {publish.isError && <ErrorNotice error={publish.error} title={t('Not published')} />}
    </div>
  );
}

function Candidates({ s, onAdd, busy }: { s: ExamSessionDetail; onAdd: (ids: number[]) => void; busy: boolean }) {
  const [picked, setPicked] = useState<number[]>([]);
  if (s.candidates.length === 0) return null;
  const toggle = (id: number) => setPicked((p) => (p.includes(id) ? p.filter((x) => x !== id) : [...p, id]));
  return (
    <div className="panel">
      <div className="card-head">
        <h2 style={{ margin: 0 }}>{t('Who sits the retake')}</h2>
        <button className="btn small" disabled={picked.length === 0 || busy} onClick={() => onAdd(picked)}>
          {picked.length === 0 ? t('Add students') : tn(picked.length, 'Add {n} student', 'Add {n} students')}
        </button>
      </div>
      <div className="table-wrap" style={{ maxHeight: 360, overflow: 'auto' }}>
        <table>
          <tbody>
            {s.candidates.map((c) => (
              <tr key={c.client_id}>
                <td style={{ width: 40 }}>
                  <input type="checkbox" checked={picked.includes(c.client_id)} onChange={() => toggle(c.client_id)} aria-label={t('{name}: sits the retake', { name: `${c.first_name} ${c.last_name}` })} />
                </td>
                <td>
                  {c.last_name} {c.first_name}
                </td>
                <td className="small">{c.group_name}</td>
                <td>{c.status ? <span className={`chip ${STATUS[c.status].tone}`}>{t(STATUS[c.status].label)}</span> : <span className="small faint">{t('No seat yet')}</span>}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

function EditSitting({ s, onDone }: { s: ExamSessionDetail; onDone: () => void }) {
  const options = useExamOptions();
  const update = useUpdateExamSession(s.id);
  const [start, setStart] = useState(toLocal(s.starts_at));
  const [minutes, setMinutes] = useState(s.minutes);
  const [room, setRoom] = useState(s.room);
  const [teacher, setTeacher] = useState(s.teacher ? String(s.teacher.id) : '');
  const submit = (e: FormEvent) => {
    e.preventDefault();
    update.mutate({ starts_at: fromLocal(start), minutes, room, teacher_id: teacher === '' ? null : Number(teacher) }, { onSuccess: onDone });
  };
  return (
    <form className="panel" onSubmit={submit}>
      <div className="grid-3">
        <div className="field">
          <label htmlFor="es-start">{t('Starts (Tashkent time)')}</label>
          <input id="es-start" className="input" type="datetime-local" required value={start} onChange={(e) => setStart(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="es-minutes">{t('Minutes')}</label>
          <input id="es-minutes" className="input" type="number" min={10} max={300} required value={minutes} onChange={(e) => setMinutes(Number(e.target.value))} />
        </div>
        <div className="field">
          <label htmlFor="es-room">{t('Room')}</label>
          <input id="es-room" className="input" maxLength={80} value={room} onChange={(e) => setRoom(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="es-teacher">{t('Teacher in the room')}</label>
          <select id="es-teacher" className="select" value={teacher} onChange={(e) => setTeacher(e.target.value)}>
            <option value="">{t('Nobody named')}</option>
            {s.teacher && !(options.data?.teachers ?? []).some((x) => x.id === s.teacher!.id) && <option value={s.teacher.id}>{s.teacher.name}</option>}
            {(options.data?.teachers ?? []).map((x) => (
              <option key={x.id} value={x.id}>
                {x.name}
              </option>
            ))}
          </select>
        </div>
      </div>
      {update.isError && <ErrorNotice error={update.error} title={t('Not saved')} />}
      <div className="toolbar">
        <button className="btn" type="submit" disabled={update.isPending}>
          {update.isPending ? t('Saving…') : t('Save')}
        </button>
      </div>
    </form>
  );
}
