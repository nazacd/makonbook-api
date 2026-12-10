import { ClipboardCheck } from 'lucide-react';
import { useEffect, useState, type FormEvent } from 'react';
import { Link, useNavigate, useParams } from 'react-router';

import { useAddExamSeats, useDeleteExamSession, useExam, useExamOptions, useExamSession, usePublishExamSession, useUpdateExamSession, type ExamSessionDetail } from '../api/hooks';
import { Empty, ErrorNotice, Loading, PageIcon } from '../components/ui';
import { clock, dateTime } from '../lib/dates';
import { useNow } from '../lib/now';
import { fromLocal, KIND, SeatChip, SittingChip, sittingName, stageOf, STATUS, toCheckText, toLocal } from './common';
import { AnswerSheet, SheetOpens } from './Sheet';
import { Progress } from './ToDo';

// A sitting (spec 35.2 to 35.4, D59): before it is over, who sits it; once
// over, its answer sheet, which the examiners type here, and publishing; a
// retake's students are chosen here too.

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
            <Link to="/exams">Exams</Link> / <Link to={`/exams/${s.exam.id}`}>{s.exam.title}</Link>
          </div>
          <h1>
            <PageIcon icon={ClipboardCheck} />
            {sittingName(s)}
            {!s.retake && <span className="h1-note">main sitting</span>}
          </h1>
          <p className="muted">
            {dateTime(s.starts_at)} to {clock(s.ends_at)}, {s.minutes} minutes{s.room ? `, ${s.room}` : ''}. Variant {s.test_code}, {s.questions} questions.
            {s.teacher ? ` ${s.teacher.name} is in the room.` : ''}
          </p>
        </div>
        <div className="toolbar">
          <SittingChip s={s} now={now} />
          {editable && !s.published_at && (
            <button className="btn secondary small" onClick={() => setEditing(!editing)}>
              {editing ? 'Close' : 'Change time or room'}
            </button>
          )}
          {editable && !touched && !s.published_at && (
            <button
              className="btn danger small"
              disabled={remove.isPending}
              onClick={() => window.confirm(`Delete the ${sittingName(s)} sitting?`) && remove.mutate(undefined, { onSuccess: () => void navigate(`/exams/${s.exam.id}`, { replace: true }) })}>
              Delete
            </button>
          )}
        </div>
      </div>
      {remove.isError && <ErrorNotice error={remove.error} title="Not deleted" />}
      {editing && <EditSitting s={s} onDone={() => setEditing(false)} />}

      {over && <Publishing s={s} editable={editable} />}
      {!over && s.seats.length > 0 && <SheetOpens s={s} />}

      {s.retake && !s.published_at && editable && <Candidates s={s} onAdd={(ids) => addSeats.mutate(ids)} busy={addSeats.isPending} />}
      {addSeats.isError && <ErrorNotice error={addSeats.error} title="Not added" />}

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
          Who sits it <span className="muted tabular">{s.seats.length}</span>
        </h2>
        {!s.retake && !s.published_at && editable && (
          <button className="btn secondary small" disabled={busy} onClick={onAddNew} title="Students who joined the groups since the sitting was added">
            Add new students
          </button>
        )}
      </div>
      {s.seats.length === 0 ? (
        <Empty>{s.retake ? 'Nobody sits this retake yet: add students above.' : 'Nobody in the groups now.'}</Empty>
      ) : (
        <>
          {groups.length > 1 && <p className="small muted" style={{ margin: 0 }}>{groups.join(', ')}</p>}
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Student</th>
                  <th>Group</th>
                  <th>Paper</th>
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
  const name = `${KIND[s.exam.kind]} exam, ${sittingName(s)}`;
  if (s.published_at) {
    return (
      <div className="publish-strip published">
        <div>
          <b>Published {dateTime(s.published_at)}</b>
          {s.published_by ? ` by ${s.published_by}` : ' at the time set'}.
          <div className="small muted">Each checked paper is its student’s {KIND[s.exam.kind].toLowerCase()} grade. To change a paper, correct it below with a reason: the student is told.</div>
        </div>
        {s.counts.appeals > 0 && <span className="chip warning">{s.counts.appeals === 1 ? '1 re-check to answer' : `${s.counts.appeals} re-checks to answer`}</span>}
      </div>
    );
  }
  return (
    <div className={`publish-strip${s.ready ? ' ready' : ''}`}>
      <div className="publish-what">
        <b>{s.ready ? 'Ready to publish' : s.counts.pending > 0 ? `${toCheckText(s.counts.pending)} before the results can go out` : s.waiting}</b>
        <Progress s={s} />
        <div className="small muted">
          Each checked paper becomes its student’s {KIND[s.exam.kind].toLowerCase()} grade (right answers out of {s.questions}), and the students are told. Absent and late papers leave the grades alone.
          {s.publish_at && ` Set to go out ${dateTime(s.publish_at)}${s.ready ? '.' : ', or as soon after as every paper is done.'}`}
        </div>
      </div>
      {editable && (
        <div className="publish-do">
          <button className="btn" disabled={!s.ready || publish.isPending} onClick={() => window.confirm(`Publish the ${name}? Students see their results at once.`) && publish.mutate(null)}>
            Publish now
          </button>
          <div className="toolbar">
            <input className="input" type="datetime-local" value={when} onChange={(e) => setWhen(e.target.value)} aria-label="Publish at (Tashkent time)" style={{ width: 'auto' }} />
            <button className="btn secondary small" disabled={when === '' || publish.isPending} onClick={() => publish.mutate(fromLocal(when), { onSuccess: () => setWhen('') })}>
              {s.publish_at ? 'Change the time' : 'Publish then'}
            </button>
            {s.publish_at && (
              <button className="btn danger small" disabled={publish.isPending} onClick={() => publish.mutate('cancel')}>
                Don’t publish then
              </button>
            )}
          </div>
        </div>
      )}
      {publish.isError && <ErrorNotice error={publish.error} title="Not published" />}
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
        <h2 style={{ margin: 0 }}>Who sits the retake</h2>
        <button className="btn small" disabled={picked.length === 0 || busy} onClick={() => onAdd(picked)}>
          {picked.length === 0 ? 'Add students' : `Add ${picked.length} ${picked.length === 1 ? 'student' : 'students'}`}
        </button>
      </div>
      <div className="table-wrap" style={{ maxHeight: 360, overflow: 'auto' }}>
        <table>
          <tbody>
            {s.candidates.map((c) => (
              <tr key={c.client_id}>
                <td style={{ width: 40 }}>
                  <input type="checkbox" checked={picked.includes(c.client_id)} onChange={() => toggle(c.client_id)} aria-label={`${c.first_name} ${c.last_name}: sits the retake`} />
                </td>
                <td>
                  {c.last_name} {c.first_name}
                </td>
                <td className="small">{c.group_name}</td>
                <td>{c.status ? <span className={`chip ${STATUS[c.status].tone}`}>{STATUS[c.status].label}</span> : <span className="small faint">No seat yet</span>}</td>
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
          <label htmlFor="es-start">Starts (Tashkent time)</label>
          <input id="es-start" className="input" type="datetime-local" required value={start} onChange={(e) => setStart(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="es-minutes">Minutes</label>
          <input id="es-minutes" className="input" type="number" min={10} max={300} required value={minutes} onChange={(e) => setMinutes(Number(e.target.value))} />
        </div>
        <div className="field">
          <label htmlFor="es-room">Room</label>
          <input id="es-room" className="input" maxLength={80} value={room} onChange={(e) => setRoom(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="es-teacher">Teacher in the room</label>
          <select id="es-teacher" className="select" value={teacher} onChange={(e) => setTeacher(e.target.value)}>
            <option value="">Nobody named</option>
            {s.teacher && !(options.data?.teachers ?? []).some((t) => t.id === s.teacher!.id) && <option value={s.teacher.id}>{s.teacher.name}</option>}
            {(options.data?.teachers ?? []).map((t) => (
              <option key={t.id} value={t.id}>
                {t.name}
              </option>
            ))}
          </select>
        </div>
      </div>
      {update.isError && <ErrorNotice error={update.error} title="Not saved" />}
      <div className="toolbar">
        <button className="btn" type="submit" disabled={update.isPending}>
          {update.isPending ? 'Saving…' : 'Save'}
        </button>
      </div>
    </form>
  );
}
