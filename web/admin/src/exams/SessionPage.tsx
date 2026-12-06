import { ClipboardCheck } from 'lucide-react';
import { useState, type FormEvent } from 'react';
import { Link, useNavigate, useParams } from 'react-router';

import { useAddExamSeats, useDeleteExamSession, useExam, useExamOptions, useExamSession, usePublishExamSession, useUpdateExamSession, type ExamSessionDetail } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon, Stat } from '../components/ui';
import { dateTime } from '../lib/dates';
import { useNow } from '../lib/now';
import { fromLocal, KIND, SeatChip, SittingChip, sittingName, STATUS, toLocal } from './common';

// A sitting (spec 35.2 to 35.4): its papers as the teachers left them,
// publishing, and for a retake, who sits it.

export function ExamSessionPage() {
  const { id = '' } = useParams();
  const session = useExamSession(id);
  if (session.isPending) return <Loading />;
  if (session.isError) return <ErrorNotice error={session.error} />;
  return <Sitting s={session.data} />;
}

function Sitting({ s }: { s: ExamSessionDetail }) {
  const now = useNow();
  const exam = useExam(s.exam.id);
  const editable = exam.data?.editable ?? false;
  const publish = usePublishExamSession(s.id);
  const addSeats = useAddExamSeats(s.id);
  const remove = useDeleteExamSession(s.id);
  const navigate = useNavigate();
  const [when, setWhen] = useState('');
  const [editing, setEditing] = useState(false);
  const touched = s.counts.seats !== s.counts.pending || s.counts.entered > 0;
  const name = `${KIND[s.exam.kind]} exam, ${sittingName(s)}`;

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
          </h1>
          <p className="muted">
            {dateTime(s.starts_at)}, {s.minutes} minutes{s.room ? `, ${s.room}` : ''}. Variant {s.test_code}, {s.questions} questions.
            {s.teacher ? ` ${s.teacher.name} keeps the room.` : ''}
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

      <div className="stats">
        <Stat value={s.counts.seats} label="Papers" />
        <Stat value={s.counts.checked} label="Checked" />
        <Stat value={s.counts.pending} label={s.counts.entered > 0 ? `Not checked (${s.counts.entered} typed)` : 'Not checked'} />
        <Stat value={s.counts.absent + s.counts.late} label="Absent or late" />
        <Stat value={s.counts.annulled} label="Annulled" />
      </div>

      <div className="panel">
        <h2>Publishing</h2>
        {s.published_at ? (
          <p>
            Published {dateTime(s.published_at)}
            {s.published_by ? ` by ${s.published_by}` : ' at the time set'}. Each checked paper is its student’s term grade for the group; corrections come from the teachers, with a reason.
          </p>
        ) : (
          <>
            <p className="small muted" style={{ margin: 0 }}>
              Each checked paper becomes its student’s {KIND[s.exam.kind].toLowerCase()} grade for the group (right answers out of {s.questions}), and the students are told. Absent and late papers leave the grades alone.
            </p>
            {s.waiting && <Notice tone="info">{s.waiting}</Notice>}
            {s.publish_at && (
              <Notice tone="success" title={`Published ${dateTime(s.publish_at)}`}>
                {s.ready ? 'It is ready.' : 'At that time, or as soon after as every paper is done.'}
              </Notice>
            )}
            {editable && (
              <div className="toolbar" style={{ flexWrap: 'wrap' }}>
                <button className="btn" disabled={!s.ready || publish.isPending} onClick={() => window.confirm(`Publish the ${name}? Students see their results at once.`) && publish.mutate(null)}>
                  Publish now
                </button>
                <span className="small muted">or at</span>
                <input className="input" type="datetime-local" value={when} onChange={(e) => setWhen(e.target.value)} aria-label="Publish at (Tashkent time)" style={{ width: 'auto' }} />
                <button className="btn secondary" disabled={when === '' || publish.isPending} onClick={() => publish.mutate(fromLocal(when), { onSuccess: () => setWhen('') })}>
                  {s.publish_at ? 'Change the time' : 'Publish then'}
                </button>
                {s.publish_at && (
                  <button className="btn danger" disabled={publish.isPending} onClick={() => publish.mutate('cancel')}>
                    Don’t publish then
                  </button>
                )}
              </div>
            )}
            {publish.isError && <ErrorNotice error={publish.error} title="Not published" />}
          </>
        )}
      </div>

      {s.retake && !s.published_at && editable && <Candidates s={s} onAdd={(ids) => addSeats.mutate(ids)} busy={addSeats.isPending} />}
      {addSeats.isError && <ErrorNotice error={addSeats.error} title="Not added" />}

      <div className="panel">
        <div className="card-head">
          <h2 style={{ margin: 0 }}>Papers</h2>
          {!s.retake && !s.published_at && editable && (
            <button className="btn secondary small" disabled={addSeats.isPending} onClick={() => addSeats.mutate([])} title="Students who joined the groups since the sitting was added">
              Add new students
            </button>
          )}
        </div>
        {s.seats.length === 0 ? (
          <Empty>{s.retake ? 'Nobody sits this retake yet: add students above.' : 'Nobody in the groups now.'}</Empty>
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Student</th>
                  <th>Group</th>
                  <th>Paper</th>
                  <th className="num">Right</th>
                  <th className="num">Percent</th>
                  <th>Checked</th>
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
                      {p.reason && <div className="small muted">{p.reason}</div>}
                    </td>
                    <td className="num tabular">{p.result ? `${p.result.correct} of ${p.result.total}` : <span className="faint">–</span>}</td>
                    <td className="num tabular">{p.result ? `${p.result.percent}%` : <span className="faint">–</span>}</td>
                    <td className="small faint">{p.checked_by ? `${p.checked_by}, ${dateTime(p.checked_at!)}` : p.entered_by ? `Typed by ${p.entered_by}` : ''}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <p className="small muted" style={{ margin: 0 }}>
          The groups’ teachers type and check the papers in the web app once the sitting is over.
        </p>
      </div>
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
