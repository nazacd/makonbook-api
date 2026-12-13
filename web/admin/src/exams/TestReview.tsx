import { ArrowLeft, Check, FileText, Pencil, Plus } from 'lucide-react';
import { useMemo, useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router';

import {
  examTestFigure,
  rebuilding,
  useCheckExamTestQuestion,
  useDeleteExamTest,
  useExamTest,
  useExamTestAction,
  type ExamTest,
  type ExamTestFileKind,
  type ExamTestQuestion,
} from '../api/hooks';
import type { PdfGoTo } from '../components/PdfView';
import { ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { dateTime } from '../lib/dates';
import { RichText } from '../practice/RichText';
import { SUBJECT } from './common';
import { MetaForm, QuestionForm } from './TestForms';
import { FLAG, filesText, JobLine, kindsText, PdfPane, TestStateChip } from './testParts';

// A library test (spec 40.5): its original beside its questions, flagged
// ones first; each question to check, change or take out; the details; the
// booklet and the key, remade by themselves after a change; then Approve.
// A test a sitting has is shown as it is and never changes.

type Show = 'flagged' | 'all';

const LETTERS = ['A', 'B', 'C', 'D'] as const;

/** Whether a question has its answer. */
export const answered = (q: ExamTestQuestion) => (q.type === 'mcq' ? !!q.correct && !!q.choices?.[q.correct] : (q.accepted ?? []).length > 0);

const toCheck = (q: ExamTestQuestion) => (q.flags.length > 0 || !answered(q)) && !q.checked_at;

export function TestReviewPage() {
  const { id = '' } = useParams();
  const test = useExamTest(id);
  if (test.isPending) return <Loading />;
  if (test.isError) return <ErrorNotice error={test.error} />;
  return <Review t={test.data} />;
}

function Review({ t }: { t: ExamTest }) {
  const action = useExamTestAction(t.id);
  const remove = useDeleteExamTest(t.id);
  const navigate = useNavigate();
  const editable = !t.used_by && t.state !== 'importing';
  const [show, setShow] = useState<Show>(() => (t.questions.some(toCheck) ? 'flagged' : 'all'));
  const [editing, setEditing] = useState<number | null>(null);
  const [adding, setAdding] = useState(false);
  const [details, setDetails] = useState(false);
  const [kind, setKind] = useState<ExamTestFileKind>(t.files.original ? 'original' : 'booklet');
  const [goTo, setGoTo] = useState<PdfGoTo | null>(null);
  const shown = useMemo(() => (show === 'flagged' ? t.questions.filter(toCheck) : t.questions), [show, t.questions]);
  const unanswered = t.questions.filter((q) => !answered(q)).length;
  const blockers = [
    t.questions.length === 0 && 'It has no questions.',
    unanswered > 0 && `${unanswered === 1 ? '1 question has' : `${unanswered} questions have`} no answer.`,
    t.counts.flagged > 0 && `${t.counts.flagged === 1 ? '1 flagged question isn’t' : `${t.counts.flagged} flagged questions aren’t`} checked.`,
    t.files.build_error ? 'The PDFs couldn’t be made.' : (t.files.stale || !t.files.booklet) && 'The PDFs are being made.',
  ].filter((b): b is string => !!b);
  const openPage = (page: number) => {
    setKind('original');
    setGoTo({ page, at: Date.now() });
  };
  const deleteIt = () =>
    window.confirm(`Delete ${t.code} with its files? This can’t be undone.`) &&
    remove.mutate(undefined, { onSuccess: () => void navigate('/exams/tests', { replace: true }) });
  return (
    <div className="stack">
      <Link to="/exams/tests" className="small">
        <ArrowLeft size={14} aria-hidden /> Tests
      </Link>
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={FileText} />
            {t.code}
          </h1>
          <p className="muted" style={{ margin: 0 }}>
            <b>{t.title}</b>. {SUBJECT[t.subject]}
            {t.level ? `, ${t.level}` : ''}. Suits: {kindsText(t.kinds).toLowerCase()}.{' '}
            {t.source === 'variant' ? 'Moved in from an old exam variant.' : `Imported${t.files.original_name ? ` from ${t.files.original_name}` : ''} by ${t.created_by}, ${dateTime(t.created_at)}.`}
          </p>
          <div className="toolbar" style={{ marginTop: 8 }}>
            <TestStateChip t={t} />
            <span className="chip plain">{t.questions.length === 1 ? '1 question' : `${t.questions.length} questions`}</span>
            {t.approved_at && (
              <span className="small muted">
                Approved by {t.approved_by}, {dateTime(t.approved_at)}
              </span>
            )}
          </div>
        </div>
        <div className="toolbar">
          {t.state === 'failed' && (
            <button className="btn" disabled={action.isPending} onClick={() => action.mutate('retry')}>
              Retry the import
            </button>
          )}
          {editable && t.state === 'review' && (
            <button
              className="btn"
              disabled={action.isPending || blockers.length > 0}
              title={blockers.join(' ')}
              onClick={() => window.confirm(`Approve ${t.code}? It can then be chosen for a sitting.`) && action.mutate('approve')}>
              <Check size={15} aria-hidden /> Approve
            </button>
          )}
          {editable && t.state === 'ready' && (
            <button className="btn secondary" disabled={action.isPending} onClick={() => action.mutate('reopen')}>
              Reopen for changes
            </button>
          )}
          {editable && (t.state === 'review' || t.state === 'ready') && !details && (
            <button className="btn secondary" onClick={() => setDetails(true)}>
              <Pencil size={14} aria-hidden /> Details
            </button>
          )}
          {!t.used_by && t.state !== 'importing' && (
            <button className="btn secondary" disabled={remove.isPending} onClick={deleteIt}>
              Delete
            </button>
          )}
        </div>
      </div>

      {action.isError && <ErrorNotice error={action.error} title="Not done" />}
      {remove.isError && <ErrorNotice error={remove.error} title="Not deleted" />}
      {t.used_by && (
        <Notice title="Sat in a sitting">
          <Link to={`/exams/sessions/${t.used_by.session_id}`}>{t.used_by.exam}</Link> is sat on this test, so it stays as it is.
        </Notice>
      )}
      {t.state === 'importing' && t.job && (
        <div className="card stack">
          <b>Claude is reading the PDF</b>
          <JobLine job={t.job} />
          <p className="small muted" style={{ margin: 0 }}>
            You can leave this page; the questions show here as they are read, and the test opens for review when it is done.
          </p>
        </div>
      )}
      {t.state === 'failed' && (
        <Notice tone="error" title="The import stopped">
          {t.job?.error ?? 'Something went wrong.'} Retry goes on from the step it stopped at.
        </Notice>
      )}
      {t.files.build_error && (
        <Notice tone="error" title="The PDFs couldn’t be made">
          <pre className="pre small" style={{ whiteSpace: 'pre-wrap', margin: 0 }}>
            {t.files.build_error}
          </pre>
          Change what it names (often a formula), and they are made again by themselves.
          {editable && (
            <div>
              <button className="btn secondary small" disabled={action.isPending} onClick={() => action.mutate('build')}>
                Try again now
              </button>
            </div>
          )}
        </Notice>
      )}
      {editable && t.state === 'review' && blockers.length > 0 && t.questions.length > 0 && (
        <Notice tone="warning" title="Before approving">
          <ul style={{ margin: 0, paddingLeft: 18 }}>
            {blockers.map((b) => (
              <li key={b}>{b}</li>
            ))}
          </ul>
        </Notice>
      )}
      {details && <MetaForm t={t} onDone={() => setDetails(false)} />}

      <div className="test-review">
        <aside className="card test-review-pdf">
          <PdfPane t={t} kinds={['original', 'booklet', 'key']} kind={kind} onKind={setKind} goTo={goTo} />
          <p className="small muted" style={{ margin: 0 }}>
            {filesText(t)}
            {rebuilding(t) && ' A change is laid out about 20 seconds after the last one.'}
          </p>
        </aside>
        <section className="stack">
          {t.modules.length > 0 && (
            <div className="test-modules">
              {t.modules.map((m, i) => (
                <div key={i} className="test-module">
                  <b className="small">
                    Module {i + 1}: {m.title}
                  </b>
                  <span className="small muted">
                    {t.questions.filter((q) => q.module === i + 1).length} questions{m.minutes ? `, ${m.minutes} minutes` : ''}
                  </span>
                </div>
              ))}
            </div>
          )}
          <div className="toolbar">
            <div className="seg" role="tablist" aria-label="Which questions">
              <button type="button" role="tab" aria-selected={show === 'flagged'} className={show === 'flagged' ? 'on' : ''} onClick={() => setShow('flagged')}>
                To check<span className="count">{t.questions.filter(toCheck).length}</span>
              </button>
              <button type="button" role="tab" aria-selected={show === 'all'} className={show === 'all' ? 'on' : ''} onClick={() => setShow('all')}>
                All<span className="count">{t.questions.length}</span>
              </button>
            </div>
          </div>
          {shown.length === 0 && (
            <div className="card small muted">
              {t.questions.length === 0
                ? t.state === 'importing'
                  ? 'The questions show here as Claude reads them.'
                  : 'No questions.'
                : 'Nothing left to check. Look through All before approving.'}
            </div>
          )}
          {shown.map((q) =>
            editing === q.number ? (
              <QuestionForm key={`edit-${q.number}`} t={t} q={q} onDone={() => setEditing(null)} />
            ) : (
              <QuestionCard key={q.number} t={t} q={q} editable={editable} onEdit={() => setEditing(q.number)} onPage={openPage} />
            ),
          )}
          {editable &&
            (adding ? (
              <QuestionForm t={t} onDone={() => setAdding(false)} />
            ) : (
              <div>
                <button className="btn secondary small" onClick={() => setAdding(true)}>
                  <Plus size={14} aria-hidden /> Add a question
                </button>
              </div>
            ))}
        </section>
      </div>
    </div>
  );
}

function QuestionCard({ t, q, editable, onEdit, onPage }: { t: ExamTest; q: ExamTestQuestion; editable: boolean; onEdit: () => void; onPage: (page: number) => void }) {
  const check = useCheckExamTestQuestion(t.id);
  const resolve = (ref: string) => {
    if (!ref.startsWith('fig:') && !ref.startsWith('r2:')) return null;
    const name = ref.slice(ref.indexOf(':') + 1);
    const fig = q.figures.find((f) => f.name === name);
    // k: the file shown, so a replaced picture is fetched again
    return `${examTestFigure(t.id, q.number, name)}${fig ? `?k=${encodeURIComponent(fig.key)}` : ''}`;
  };
  const answer = q.type === 'mcq' ? q.correct : (q.accepted ?? []).join(', ');
  const module = t.modules[q.module - 1];
  return (
    <article className={`card tq${toCheck(q) ? ' tq-flagged' : ''}`} id={`q-${q.number}`}>
      <div className="tq-head">
        <div>
          <b>Question {q.number}</b>
          <span className="small muted">
            {' '}
            Module {q.module}
            {module ? `, ${module.title}` : ''}
            {q.type === 'grid_in' ? ', written answer' : ''}
          </span>
        </div>
        <div className="toolbar">
          {q.page !== null && t.files.original && (
            <button className="btn link small" onClick={() => onPage(q.page!)}>
              Page {q.page} of the original
            </button>
          )}
          {editable && (
            <>
              <button className="btn secondary small" onClick={onEdit}>
                <Pencil size={13} aria-hidden /> Change
              </button>
              <button
                className={`btn small ${toCheck(q) ? '' : 'secondary'}`}
                disabled={check.isPending}
                onClick={() => check.mutate({ n: q.number, checked: !q.checked_at })}>
                {q.checked_at ? 'Not checked' : 'Mark checked'}
              </button>
            </>
          )}
        </div>
      </div>
      {(q.flags.length > 0 || q.checked_at || !answered(q)) && (
        <div className="toolbar">
          {!answered(q) && <span className="chip danger">No answer</span>}
          {q.flags.map((f) => (
            <span key={f} className="chip warning" title={FLAG[f].help}>
              {FLAG[f].label}
            </span>
          ))}
          {q.checked_at && (
            <span className="chip success" title={dateTime(q.checked_at)}>
              Checked by {q.checked_by}
            </span>
          )}
        </div>
      )}
      <div className="student tq-body">
        {q.passage && <RichText text={q.passage} className="passage" resolve={resolve} />}
        <RichText text={q.stem} resolve={resolve} />
        {q.type === 'mcq' && q.choices && (
          <ol className="choices">
            {LETTERS.filter((l) => q.choices![l] !== undefined).map((l) => (
              <li key={l} className={q.correct === l ? 'correct' : ''}>
                <span className="letter">{l}</span>
                <RichText text={q.choices![l]} resolve={resolve} displayStyle />
              </li>
            ))}
          </ol>
        )}
      </div>
      <dl className="tq-facts small">
        <div>
          <dt>Answer</dt>
          <dd>{answer || <span className="muted">none yet</span>}</dd>
        </div>
        {q.source_key && (
          <div>
            <dt>The PDF’s key</dt>
            <dd>{q.source_key}</dd>
          </div>
        )}
        {q.solves.length > 0 && (
          <div>
            <dt>Claude’s solutions</dt>
            <dd>{q.solves.map((s, i) => (s.error ? `${i + 1}: failed` : `${i + 1}: ${s.answer}`)).join(', ')}</dd>
          </div>
        )}
        {(q.domain || q.skill) && (
          <div>
            <dt>Skill</dt>
            <dd>{[q.domain, q.skill].filter(Boolean).join(', ')}</dd>
          </div>
        )}
        {q.difficulty && (
          <div>
            <dt>Difficulty</dt>
            <dd>{q.difficulty.charAt(0).toUpperCase() + q.difficulty.slice(1)}</dd>
          </div>
        )}
      </dl>
      {q.figures.some((f) => f.cut || f.redrawn) && (
        <details className="tq-figures">
          <summary className="small">
            {q.figures.length === 1 ? 'The figure' : `The ${q.figures.length} figures`}: cut and redrawn
          </summary>
          {q.figures.map((f) => (
            <div key={f.name} className="tq-figure">
              {f.cut && (
                <figure>
                  <img src={examTestFigure(t.id, q.number, f.name, 'cut')} alt={`Cut from the page: ${f.alt}`} loading="lazy" />
                  <figcaption className="small muted">Cut from the page{f.key === f.cut ? ', used' : ''}</figcaption>
                </figure>
              )}
              {f.redrawn && (
                <figure>
                  <img src={examTestFigure(t.id, q.number, f.name, 'redrawn')} alt={`Redrawn: ${f.alt}`} loading="lazy" />
                  <figcaption className="small muted">Redrawn{f.key === f.redrawn ? ', used' : ''}</figcaption>
                </figure>
              )}
              {f.note && <p className="small muted">{f.note}</p>}
            </div>
          ))}
        </details>
      )}
      {(q.explanation || q.solves.some((s) => s.solution)) && (
        <details>
          <summary className="small">Explanation and solutions</summary>
          {q.explanation && <RichText text={q.explanation} resolve={resolve} />}
          {q.solves.map((s, i) =>
            s.solution || s.error ? (
              <div key={i} className="tq-solve">
                <b className="small">
                  Solution {i + 1}
                  {s.answer ? `: ${s.answer}` : ''}
                </b>
                {s.error ? <p className="small muted">{s.error}</p> : <RichText text={s.solution} />}
              </div>
            ) : null,
          )}
        </details>
      )}
      {check.isError && <ErrorNotice error={check.error} title="Not saved" />}
    </article>
  );
}
