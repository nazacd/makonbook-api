import { ArrowLeft, Download, ExternalLink, FileCheck2 } from 'lucide-react';
import { lazy, Suspense, useState } from 'react';
import { Link, useParams } from 'react-router';

import { useSatResult, useSatSetCredit, useSatSetStatus, useSatSetStudent, type PlaceOptions, type SatResultDetail, type SatStatus } from '../api/hooks';
import { ErrorNotice, Notice, PageIcon } from '../components/ui';
import { dateTime, longDate } from '../lib/dates';
import { branch } from '../lib/names';
import { MATCH, STATUS, StatusChip, VALIDITY, Waiting } from './common';
import { CandidateRow, StudentPicker, TeacherPicker } from './pickers';
import { pts } from './StatsPage';
import { SubjectTag } from './TeacherPage';

// One certificate (spec 37.8): the file beside what was read from it, the
// student HolliHop has for it, who and where each subject is credited to,
// and its status. A person's choice stays when the results are matched
// again.

const PdfView = lazy(() => import('../components/PdfView'));

const OUTCOME: Record<SatResultDetail['posts'][number]['outcome'], string> = {
  new: 'First seen here',
  again: 'Sent again',
  better: 'A better copy',
  unreadable: 'Couldn’t be read',
};

export function SatCertificatePage() {
  const id = Number(useParams().id);
  const q = useSatResult(id);
  if (q.isPending) return <Waiting reason={q.failureReason} />;
  if (q.isError) return <ErrorNotice error={q.error} />;
  const r = q.data;
  const file = `/v1/admin/sat/results/${r.id}/file`;
  const title = r.student_name || r.paper_name || 'No name on it';
  return (
    <div className="stack">
      <Link to="/results/certificates" className="small sat-back">
        <ArrowLeft size={15} aria-hidden /> Certificates
      </Link>
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={FileCheck2} />
            {title}
          </h1>
          <p className="muted">
            SAT of {longDate(r.test_date)}{' '}
            <span className="sat-head-chips">
              <StatusChip status={r.status} />
              <span className={`chip ${VALIDITY[r.validity].tone}`}>{VALIDITY[r.validity].label}</span>
            </span>
          </p>
        </div>
      </div>
      <div className="sat-cert">
        <section className="card sat-file">
          <div className="sat-card-head">
            <h2>{r.kind === 'pdf' ? 'The PDF' : 'The picture'}</h2>
            {r.has_file && (
              <a className="btn secondary small" href={file} download>
                <Download size={15} aria-hidden /> Download
              </a>
            )}
          </div>
          {!r.has_file ? (
            <p className="small muted sat-file-note">No file is kept for this result.</p>
          ) : r.kind === 'pdf' ? (
            <Suspense fallback={<p className="small muted sat-file-note">Opening the PDF…</p>}>
              <PdfView key={file} url={file} label={`The certificate of ${title}`} max={4} />
            </Suspense>
          ) : (
            <img className="sat-picture" src={file} alt={`The certificate of ${title}`} />
          )}
        </section>
        <div className="stack">
          <Facts r={r} />
          <Student r={r} />
          <Credits r={r} />
          <Status r={r} />
          <Posts r={r} />
        </div>
      </div>
    </div>
  );
}

function Facts({ r }: { r: SatResultDetail }) {
  return (
    <section className="card">
      <h2 className="sat-section-title">What it says</h2>
      <dl className="facts">
        <dt>Name</dt>
        <dd>{r.paper_name || <span className="faint">Not shown</span>}</dd>
        <dt>Sitting</dt>
        <dd>{longDate(r.test_date)}</dd>
        <dt>Total</dt>
        <dd className="tabular">{r.total ? <b>{r.total}</b> : <span className="faint">Not shown</span>}</dd>
        <dt>Reading and Writing</dt>
        <dd className="tabular">{r.reading_writing || <span className="faint">Not shown</span>}</dd>
        <dt>Math</dt>
        <dd className="tabular">{r.math || <span className="faint">Not shown</span>}</dd>
        {r.locator && (
          <>
            <dt>Record locator</dt>
            <dd className="tabular">{r.locator}</dd>
          </>
        )}
        <dt>Collected</dt>
        <dd>
          {r.source === 'telegram' ? 'By the bot' : 'From the group’s history'}, {dateTime(r.created_at)}
        </dd>
        {r.reviewed_by && (
          <>
            <dt>Settled by</dt>
            <dd>
              {r.reviewed_by}
              {r.reviewed_at && <span className="faint">, {dateTime(r.reviewed_at)}</span>}
            </dd>
          </>
        )}
      </dl>
      {r.problems.length > 0 && (
        <Notice tone={r.validity === 'inconsistent' ? 'error' : 'warning'} title={r.validity === 'inconsistent' ? 'The figures don’t agree' : 'About the file'}>
          <ul className="issues">
            {r.problems.map((p) => (
              <li key={p}>{p.charAt(0).toUpperCase() + p.slice(1)}.</li>
            ))}
          </ul>
        </Notice>
      )}
      {r.note && r.note !== r.match_why && (
        <p className="small sat-note">
          <span className="faint">Note: </span>
          {r.note}
        </p>
      )}
    </section>
  );
}

function Student({ r }: { r: SatResultDetail }) {
  const set = useSatSetStudent();
  const [finding, setFinding] = useState(false);
  const others = r.candidates.filter((c) => c.id !== r.student_id);
  return (
    <section className="card stack" style={{ gap: 12 }}>
      <div className="sat-card-head">
        <h2>The student</h2>
        <button type="button" className="btn secondary small" onClick={() => setFinding(!finding)}>
          {finding ? 'Close' : 'Find another'}
        </button>
      </div>
      <div>
        {r.student_name ? <b>{r.student_name}</b> : <span className="faint">No HolliHop student chosen</span>}
        <div className="small muted">
          {r.match === 'person' && r.match_why ? (
            r.match_why.charAt(0).toUpperCase() + r.match_why.slice(1)
          ) : (
            <>
              {MATCH[r.match]}
              {r.match_score != null && `, ${Math.round(r.match_score * 100)}% alike`}
              {r.match_why && `: ${r.match_why}`}
            </>
          )}
        </div>
      </div>
      {set.isError && <ErrorNotice error={set.error} title="Not changed" />}
      {others.length > 0 && (
        <div className="stack" style={{ gap: 6 }}>
          <span className="small faint">Alike names in HolliHop</span>
          {others.map((c) => (
            <CandidateRow key={c.id} c={c} busy={set.isPending} onPick={() => set.mutate({ id: r.id, student: c.id })} />
          ))}
        </div>
      )}
      {finding && <StudentPicker date={r.test_date} current={r.student_id} busy={set.isPending} onPick={(student) => set.mutate({ id: r.id, student }, { onSuccess: () => setFinding(false) })} />}
    </section>
  );
}

type Credit = SatResultDetail['credits'][number];

function Credits({ r }: { r: SatResultDetail }) {
  const set = useSatSetCredit();
  const [open, setOpen] = useState<string | null>(null);
  return (
    <section className="card stack" style={{ gap: 12 }}>
      <h2>Credited to</h2>
      {set.isError && <ErrorNotice error={set.error} title="Not changed" />}
      {r.credits.length === 0 ? (
        <p className="small muted">Nobody yet: choose the student first.</p>
      ) : (
        r.credits.map((c) => (
          <div key={c.subject} className="sat-credit">
            <div className="sat-credit-row">
              <div>
                <SubjectTag subject={c.subject} /> <b className="tabular">{c.score}</b>{' '}
                {c.reaches ? <span className="small muted">{pts(c.points)} {c.points === 1 ? 'point' : 'points'}</span> : <span className="small faint">earns no points</span>}
                <div className="small">
                  <CreditWho c={c} />
                  {c.manual && <span className="chip plain sat-left">Set by a person</span>}
                </div>
              </div>
              <div className="toolbar">
                <button type="button" className="btn secondary small" onClick={() => setOpen(open === c.subject ? null : c.subject)}>
                  {open === c.subject ? 'Close' : 'Change'}
                </button>
                {(c.teacher_id != null || c.office_id != null) && (
                  <button type="button" className="btn danger small" disabled={set.isPending} onClick={() => set.mutate({ id: r.id, subject: c.subject, teacher: null, office: null })}>
                    Take away
                  </button>
                )}
              </div>
            </div>
            {open === c.subject && (
              <CreditEditor
                key={`${c.teacher_id}-${c.office_id}`}
                c={c}
                places={r.places}
                busy={set.isPending}
                onSave={(teacher, office) => set.mutate({ id: r.id, subject: c.subject, teacher, office }, { onSuccess: () => setOpen(null) })}
              />
            )}
          </div>
        ))
      )}
    </section>
  );
}

/** "Aziz Karimov, IELTS 5, Novza", "No teacher, Online", "Counted nowhere". */
function CreditWho({ c }: { c: Credit }) {
  if (c.teacher_id == null && c.office_id == null) return <span className="faint">{c.manual ? 'Counted nowhere: taken away by a person' : 'No teacher found'}</span>;
  const where = [c.group_name, c.office_name && branch(c.office_name)].filter(Boolean).join(', ');
  return (
    <>
      {c.teacher_name ? <b>{c.teacher_name}</b> : <span className="muted">No teacher</span>}
      {where && <span className="muted">, {where}</span>}
    </>
  );
}

/**
 * A subject's credit by hand: a place (the Online department or a branch)
 * and a teacher, either of them optional. A teacher with no place is
 * credited in their group's branch.
 */
function CreditEditor({ c, places, busy, onSave }: { c: Credit; places: PlaceOptions; busy: boolean; onSave: (teacher: number | null, office: number | null) => void }) {
  const [office, setOffice] = useState<number | null>(c.office_id);
  const [teacher, setTeacher] = useState<{ id: number; name: string } | null>(c.teacher_id != null ? { id: c.teacher_id, name: c.teacher_name } : null);
  const [finding, setFinding] = useState(false);
  const subject = c.subject === 'math' ? 'Math' : 'Reading and Writing';
  const id = `credit-place-${c.subject}`;
  return (
    <div className="sat-credit-edit">
      <div className="field">
        <label htmlFor={id}>Place</label>
        <select id={id} className="select" value={office ?? ''} onChange={(e) => setOffice(e.target.value === '' ? null : Number(e.target.value))}>
          <option value="">{teacher ? 'The teacher’s group’s branch' : 'Choose a place'}</option>
          {places.online.length > 0 && (
            <optgroup label="Department">
              {places.online.map((b) => (
                <option key={b.id} value={b.id}>
                  {places.online.length > 1 ? `Online, ${branch(b.name)}` : 'Online'}
                </option>
              ))}
            </optgroup>
          )}
          {places.regions
            .filter((g) => g.branches.length > 0)
            .map((g) => (
              <optgroup key={g.id} label={g.name}>
                {g.branches.map((b) => (
                  <option key={b.id} value={b.id}>
                    {branch(b.name)}
                  </option>
                ))}
              </optgroup>
            ))}
          {places.unplaced.length > 0 && (
            <optgroup label="No region yet">
              {places.unplaced.map((b) => (
                <option key={b.id} value={b.id}>
                  {branch(b.name)}
                </option>
              ))}
            </optgroup>
          )}
        </select>
      </div>
      <div className="field">
        <span className="label">Teacher</span>
        {finding ? (
          <TeacherPicker
            busy={busy}
            label={`Credit ${subject} to`}
            onPick={(tid, name) => {
              setTeacher({ id: tid, name });
              setFinding(false);
            }}
          />
        ) : (
          <div className="toolbar">
            {teacher ? <b>{teacher.name}</b> : <span className="muted">No teacher: it counts for the place only</span>}
            <button type="button" className="btn secondary small" onClick={() => setFinding(true)}>
              {teacher ? 'Another teacher' : 'Choose a teacher'}
            </button>
            {teacher && (
              <button type="button" className="btn secondary small" onClick={() => setTeacher(null)}>
                No teacher
              </button>
            )}
          </div>
        )}
      </div>
      <div className="toolbar">
        <button type="button" className="btn small" disabled={busy || (teacher === null && office === null)} onClick={() => onSave(teacher?.id ?? null, office)}>
          Save
        </button>
        {teacher === null && office === null && <span className="small muted">Choose a place, a teacher, or both.</span>}
      </div>
    </div>
  );
}

const ACTIONS: { status: SatStatus; label: string }[] = [
  { status: 'counted', label: 'Count it' },
  { status: 'not_ours', label: 'Not ours' },
  { status: 'rejected', label: 'Set aside' },
  { status: 'review', label: 'Back to check' },
];

function Status({ r }: { r: SatResultDetail }) {
  const set = useSatSetStatus();
  const [note, setNote] = useState('');
  const [aside, setAside] = useState(false);
  const change = (status: SatStatus) => set.mutate({ id: r.id, status, note: status === 'rejected' ? note.trim() : '' }, { onSuccess: () => (setAside(false), setNote('')) });
  return (
    <section className="card stack" style={{ gap: 12 }}>
      <h2>Status</h2>
      <p className="small muted">
        <StatusChip status={r.status} /> {STATUS[r.status].help}
      </p>
      {set.isError && <ErrorNotice error={set.error} title="Not changed" />}
      <div className="toolbar">
        {ACTIONS.filter((a) => a.status !== r.status).map((a) =>
          a.status === 'rejected' ? (
            <button key={a.status} type="button" className="btn danger small" onClick={() => setAside(!aside)}>
              {a.label}
            </button>
          ) : (
            <button key={a.status} type="button" className={`btn small${a.status === 'counted' ? ' success' : ' secondary'}`} disabled={set.isPending} onClick={() => change(a.status)}>
              {a.label}
            </button>
          ),
        )}
      </div>
      {aside && (
        <div className="field">
          <label htmlFor="sat-aside">Why it’s set aside</label>
          <textarea id="sat-aside" className="textarea" rows={2} value={note} onChange={(e) => setNote(e.target.value)} placeholder="Edited: the score drawn over another" />
          <div className="toolbar">
            <button type="button" className="btn danger small" disabled={set.isPending || note.trim() === ''} onClick={() => change('rejected')}>
              Set it aside
            </button>
          </div>
        </div>
      )}
    </section>
  );
}

function Posts({ r }: { r: SatResultDetail }) {
  if (r.posts.length === 0) return null;
  return (
    <section className="card stack" style={{ gap: 10 }}>
      <h2>Sent in</h2>
      <ul className="sat-posts">
        {r.posts.map((p) => (
          <li key={p.id}>
            <div className="sat-post-head">
              <span>
                <b>{p.sender_name || 'Someone'}</b>
                <span className="small muted">
                  {' '}
                  in {p.topic || 'the group'}, {dateTime(p.posted_at)}
                </span>
              </span>
              <span className={`chip plain${p.outcome === 'unreadable' ? ' danger' : ''}`}>{OUTCOME[p.outcome]}</span>
            </div>
            {p.caption && <p className="small sat-caption">{p.caption}</p>}
            {p.link && (
              <a className="small" href={p.link} target="_blank" rel="noreferrer noopener">
                Open in Telegram <ExternalLink size={12} aria-hidden />
              </a>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}
