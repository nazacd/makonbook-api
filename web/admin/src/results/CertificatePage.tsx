import { ArrowLeft, Download, ExternalLink, FileCheck2, X } from 'lucide-react';
import { lazy, Suspense, useState } from 'react';
import { Link, useParams } from 'react-router';

import {
  useSatResult,
  useSatSetCredit,
  useSatSetStatus,
  useSatSetStudent,
  type PlaceOptions,
  type SatCreditShare,
  type SatResultDetail,
  type SatShareIn,
  type SatStatus,
} from '../api/hooks';
import { ErrorNotice, Notice, PageIcon } from '../components/ui';
import { dateTime, longDate, plainDate } from '../lib/dates';
import { branch } from '../lib/names';
import { MATCH, som, STATUS, StatusChip, VALIDITY, Waiting } from './common';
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
          {r.history.length > 1 && <History r={r} />}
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
  // Which editor is open: a subject's one teacher or place, or its split.
  const [open, setOpen] = useState<string | null>(null);
  const toggle = (key: string) => setOpen(open === key ? null : key);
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
                {!c.reaches ? (
                  <span className="small faint">earns no points</span>
                ) : c.earns ? (
                  <span className="small muted">
                    {c.replaced_by ? <s>{pointsWord(c.points)}</s> : pointsWord(c.points)}
                    {c.bonus > 0 && `, a bonus of ${som(c.bonus)}${c.teacher_id == null && c.shares.length === 0 ? ' with no teacher to pay' : ''}`}
                  </span>
                ) : (
                  <span className="small muted">
                    <s>{pointsWord(c.points)}</s>
                  </span>
                )}
                {c.reaches && !c.earns && (
                  <div className="small sat-nopoints" role="note">
                    No points or bonus: {c.why_not}. It still counts in the statistics.
                    {c.replaced_by && (
                      <>
                        {' '}
                        The student’s later score, <Link to={`/results/certificates/${c.replaced_by.result_id}`}>of {plainDate(c.replaced_by.test_date)}</Link>, has
                        this subject’s points.
                      </>
                    )}
                  </div>
                )}
                {c.reaches && c.earns && c.replaced_by && (
                  <div className="small sat-nopoints" role="note">
                    No points: the student’s later score,{' '}
                    <Link to={`/results/certificates/${c.replaced_by.result_id}`}>of {plainDate(c.replaced_by.test_date)}</Link>, has them.
                    {c.bonus > 0 ? ' Its bonus stays paid, and it still counts in the statistics.' : ' It still counts in the statistics.'}
                  </div>
                )}
                <div className="small">
                  <CreditWho c={c} />
                  {c.manual && c.shares.length === 0 && <span className="chip plain sat-left">Set by a person</span>}
                </div>
              </div>
              <div className="toolbar">
                <button type="button" className="btn secondary small" onClick={() => toggle(`${c.subject}:one`)}>
                  {open === `${c.subject}:one` ? 'Close' : c.shares.length > 0 ? 'One teacher' : 'Change'}
                </button>
                {c.reaches && (
                  <button type="button" className="btn secondary small" onClick={() => toggle(`${c.subject}:split`)}>
                    {open === `${c.subject}:split` ? 'Close' : c.shares.length > 0 ? 'Change the split' : 'Split between teachers'}
                  </button>
                )}
                {(c.teacher_id != null || c.office_id != null) && (
                  <button type="button" className="btn danger small" disabled={set.isPending} onClick={() => set.mutate({ id: r.id, subject: c.subject, teacher: null, office: null })}>
                    Take away
                  </button>
                )}
              </div>
            </div>
            {open === `${c.subject}:split` && (
              <SplitEditor
                key={c.shares.map((s) => `${s.teacher_id}-${s.points}`).join(',')}
                c={c}
                places={r.places}
                busy={set.isPending}
                onSave={(shares, bonusTeacher) => set.mutate({ id: r.id, subject: c.subject, teacher: null, office: null, shares, bonusTeacher }, { onSuccess: () => setOpen(null) })}
              />
            )}
            {open === `${c.subject}:one` && (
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

const SUBJECT_SHORT: Record<string, string> = { english: 'R&W', math: 'Math' };

/** "+40", "−20", "" for no change or nothing to compare with. */
function change(now: number, before: number | undefined): string {
  if (before == null || !now || !before || now === before) return '';
  return now > before ? `+${now - before}` : `\u2212${before - now}`;
}

/** The student's scores over time (spec 37.8): each sitting, how it moved
 * from the one before, and whose points it has (spec 37.7: the latest score,
 * taken while the student was ours). */
function History({ r }: { r: SatResultDetail }) {
  return (
    <section className="card stack" style={{ gap: 10 }}>
      <h2>Score history</h2>
      <p className="small muted">
        {r.student_name || 'The student'}’s results, oldest first. The points of a subject are the latest score’s, while the student was still ours; the scores before
        it keep counting in the statistics, with no points, and keep their bonus.
      </p>
      <div className="table-wrap">
        <table className="sat-history">
          <thead>
            <tr>
              <th>SAT</th>
              <th className="num">Total</th>
              <th className="num">R&amp;W</th>
              <th className="num">Math</th>
              <th>Points</th>
            </tr>
          </thead>
          <tbody>
            {r.history.map((h, i) => {
              const before = i > 0 ? r.history[i - 1] : undefined;
              const here = h.id === r.id;
              const cell = (now: number, was: number | undefined) => {
                const d = change(now, was);
                return (
                  <td className="num tabular">
                    {now || <span className="faint">none</span>}
                    {d && <span className={`small sat-change ${d.startsWith('+') ? 'up' : 'down'}`}> {d}</span>}
                  </td>
                );
              };
              return (
                <tr key={h.id} className={here ? 'sat-history-here' : undefined} aria-current={here ? 'true' : undefined}>
                  <td>
                    {here ? <b>{plainDate(h.test_date)}</b> : <Link to={`/results/certificates/${h.id}`}>{plainDate(h.test_date)}</Link>}
                    {!h.counted && <span className="small faint"> not counted yet</span>}
                  </td>
                  {cell(h.total, before?.total)}
                  {cell(h.reading_writing, before?.reading_writing)}
                  {cell(h.math, before?.math)}
                  <td className="small">{h.points.length > 0 ? h.points.map((p) => SUBJECT_SHORT[p]).join(', ') : <span className="faint">none</span>}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </section>
  );
}

/** "Aziz Karimov, IELTS 5, Novza", "No teacher, Online", "Counted nowhere",
 * or a split subject's teachers each with their points. */
function CreditWho({ c }: { c: Credit }) {
  if (c.shares.length > 0)
    return (
      <>
        <span className="chip plain sat-left-0">Split between teachers</span>
        <ul className="sat-shares">
          {c.shares.map((s) => {
            const where = [s.group_name, s.office_name && branch(s.office_name)].filter(Boolean).join(', ');
            return (
              <li key={s.teacher_id}>
                <span>
                  <b>{s.teacher_name}</b>
                  {where && <span className="muted">, {where}</span>}
                  {s.bonus && c.bonus > 0 && <span className="chip success sat-left">Bonus {som(c.bonus)}</span>}
                  <span className="small muted sat-share-facts">{taughtWords(s)}</span>
                </span>
                <span className="sat-share-points tabular">{pointsWord(s.points)}</span>
              </li>
            );
          })}
        </ul>
      </>
    );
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
      {c.shares.length > 0 && <p className="small muted">Saving one teacher or a place ends the split.</p>}
      <div className="field">
        <label htmlFor={id}>Place</label>
        <PlaceSelect id={id} places={places} value={office} onChange={setOffice} empty={teacher ? 'The teacher’s group’s branch' : 'Choose a place'} />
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

/** The places a credit can go to: the Online department, each region's
 * branches, the offices not placed yet. */
function PlaceSelect({ id, places, value, onChange, empty }: { id: string; places: PlaceOptions; value: number | null; onChange: (office: number | null) => void; empty: string }) {
  return (
    <select id={id} className="select" value={value ?? ''} onChange={(e) => onChange(e.target.value === '' ? null : Number(e.target.value))}>
      <option value="">{empty}</option>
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
  );
}

/** "1 point", "2.5 points". */
function pointsWord(p: number) {
  return `${pts(p)} ${p === 1 ? 'point' : 'points'}`;
}

/** Days as the API words them: "5 days", "3 weeks", "5 months". */
function spanWords(days: number) {
  const [n, unit] = days >= 60 ? [Math.floor(days / 30), 'month'] : days >= 14 ? [Math.floor(days / 7), 'week'] : [days, 'day'];
  return `${n} ${n === 1 ? unit : `${unit}s`}`;
}

/** What HolliHop's lessons say of a share's teacher: "Taught them 5 months, until 3 June 2025". */
function taughtWords(s: SatCreditShare) {
  if (s.taught_days <= 0) return 'HolliHop has no lessons of theirs with the student';
  return `Taught them ${spanWords(s.taught_days)}${s.last_day ? `, until ${plainDate(s.last_day)}` : ''}`;
}

type ShareRow = { teacher: { id: number; name: string } | null; office: number | null; points: string };

/** Points typed as people write them, "1.5" or "1,5": a number above 0
 * with two decimals at most, else null. */
function readPoints(s: string): number | null {
  const t = s.trim().replace(',', '.');
  if (!/^\d+(\.\d{1,2})?$/.test(t)) return null;
  const n = Number(t);
  return n > 0 ? n : null;
}

const MAX_SHARES = 5;

/**
 * A subject split between teachers who taught the student one after the
 * other (spec 37.8): a teacher, a place and points a row; the last row
 * takes what is left of what the score earns, so with two teachers typing
 * one share fills in the other. Each teacher counts the top score; each
 * share counts for its teacher's place.
 */
function SplitEditor({ c, places, busy, onSave }: { c: Credit; places: PlaceOptions; busy: boolean; onSave: (shares: SatShareIn[], bonusTeacher: number) => void }) {
  const [rows, setRows] = useState<ShareRow[]>(() =>
    c.shares.length > 0
      ? c.shares.map((s) => ({ teacher: { id: s.teacher_id, name: s.teacher_name }, office: s.office_id, points: String(s.points) }))
      : [
          { teacher: c.teacher_id != null ? { id: c.teacher_id, name: c.teacher_name } : null, office: c.teacher_id != null ? c.office_id : null, points: '' },
          { teacher: null, office: null, points: '' },
        ],
  );
  const [finding, setFinding] = useState<number | null>(null);
  // Who gets the bonus: 0 is as the lessons say.
  const [bonusTo, setBonusTo] = useState<number>(() => c.shares.find((s) => s.bonus)?.teacher_id ?? 0);
  const subject = c.subject === 'math' ? 'Math' : 'Reading and Writing';
  const last = rows.length - 1;
  const typed = rows.slice(0, last).map((r) => readPoints(r.points));
  const rest = Math.round((c.points - typed.reduce<number>((s, p) => s + (p ?? 0), 0)) * 100) / 100;
  const set = (i: number, change: Partial<ShareRow>) => setRows(rows.map((r, j) => (j === i ? { ...r, ...change } : r)));
  const ids = rows.map((r) => r.teacher?.id).filter((x): x is number => x != null);
  const problem = rows.some((r) => r.teacher == null)
    ? 'Choose a teacher for each share.'
    : new Set(ids).size < ids.length
      ? 'Each teacher can have one share.'
      : typed.some((p) => p == null)
        ? 'Points are a number above 0, with two decimals at most.'
        : rest <= 0
          ? `The shares above leave nothing for the last teacher: together they must be less than ${pts(c.points)}.`
          : null;
  const chosen = rows.flatMap((r) => (r.teacher ? [r.teacher] : []));
  const bonusTeacher = chosen.some((t) => t.id === bonusTo) ? bonusTo : 0;
  const save = () =>
    onSave(
      rows.map((r, i) => ({ teacher_id: r.teacher?.id ?? 0, office_id: r.office, points: i === last ? rest : (typed[i] ?? 0) })),
      bonusTeacher,
    );
  return (
    <div className="sat-credit-edit">
      <p className="small muted">
        {subject} {c.score} earns {pointsWord(c.points)}. Share them between the teachers who taught the student one after the other: each of them counts it as a top
        score, with their share of the points, in their own place. The last teacher gets what is left.
      </p>
      <ol className="sat-split">
        {rows.map((r, i) => (
          <li key={i} className="sat-split-row">
            <div className="field">
              <span className="label">Teacher {i + 1}</span>
              {finding === i ? (
                <TeacherPicker
                  busy={busy}
                  label={`Teacher ${i + 1} of ${subject}`}
                  onPick={(tid, name) => {
                    set(i, { teacher: { id: tid, name } });
                    setFinding(null);
                  }}
                />
              ) : (
                <div className="toolbar">
                  {r.teacher ? <b>{r.teacher.name}</b> : <span className="muted">Nobody yet</span>}
                  <button type="button" className="btn secondary small" onClick={() => setFinding(i)}>
                    {r.teacher ? 'Another teacher' : 'Choose a teacher'}
                  </button>
                </div>
              )}
            </div>
            <div className="field">
              <label htmlFor={`split-place-${c.subject}-${i}`}>Place</label>
              <PlaceSelect id={`split-place-${c.subject}-${i}`} places={places} value={r.office} onChange={(office) => set(i, { office })} empty="The teacher’s group’s branch" />
            </div>
            <div className="field sat-split-points">
              <label htmlFor={`split-points-${c.subject}-${i}`}>Points</label>
              {i === last ? (
                <output id={`split-points-${c.subject}-${i}`} className={`sat-split-rest tabular${rest <= 0 ? ' bad' : ''}`} aria-live="polite">
                  <b>{rest > 0 ? pts(rest) : '0'}</b> <span className="small muted">of {pts(c.points)}, what is left</span>
                </output>
              ) : (
                <input
                  id={`split-points-${c.subject}-${i}`}
                  className="input tabular"
                  inputMode="decimal"
                  autoComplete="off"
                  placeholder="1.5"
                  value={r.points}
                  aria-invalid={r.points !== '' && typed[i] == null}
                  onChange={(e) => set(i, { points: e.target.value })}
                />
              )}
            </div>
            {rows.length > 2 && (
              <button type="button" className="icon-btn sat-split-remove" aria-label={`Remove teacher ${i + 1}`} onClick={() => setRows(rows.filter((_, j) => j !== i))}>
                <X size={16} aria-hidden />
              </button>
            )}
          </li>
        ))}
      </ol>
      {c.bonus > 0 && (
        <div className="field sat-split-bonus">
          <label htmlFor={`split-bonus-${c.subject}`}>Bonus of {som(c.bonus)} goes to</label>
          <select id={`split-bonus-${c.subject}`} className="select" value={bonusTeacher} onChange={(e) => setBonusTo(Number(e.target.value))}>
            <option value={0}>As the lessons say: who taught them last, for more than a month</option>
            {chosen.map((t) => (
              <option key={t.id} value={t.id}>
                {t.name}
              </option>
            ))}
          </select>
          <span className="small muted">A bonus is never split: it goes to one of the teachers.</span>
        </div>
      )}
      <div className="toolbar">
        {rows.length < MAX_SHARES && (
          <button type="button" className="btn secondary small" onClick={() => setRows([...rows, { teacher: null, office: null, points: '' }])}>
            Add a teacher
          </button>
        )}
        <button type="button" className="btn small" disabled={busy || problem !== null} onClick={save}>
          Save the split
        </button>
        {problem && <span className="small muted">{problem}</span>}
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
