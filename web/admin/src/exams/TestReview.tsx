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
import { t, tn, tx } from '../i18n';
import { dateTime } from '../lib/dates';
import { RichText } from '../practice/RichText';
import { SUBJECT } from './common';
import { MetaForm, QuestionForm } from './TestForms';
import { DIFFICULTY, FLAG, filesText, JobLine, kindsText, PdfPane, TestStateChip } from './testParts';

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

function Review({ t: test }: { t: ExamTest }) {
  const action = useExamTestAction(test.id);
  const remove = useDeleteExamTest(test.id);
  const navigate = useNavigate();
  const editable = !test.used_by && test.state !== 'importing';
  const [show, setShow] = useState<Show>(() => (test.questions.some(toCheck) ? 'flagged' : 'all'));
  const [editing, setEditing] = useState<number | null>(null);
  const [adding, setAdding] = useState(false);
  const [details, setDetails] = useState(false);
  const [kind, setKind] = useState<ExamTestFileKind>(test.files.original ? 'original' : 'booklet');
  const [goTo, setGoTo] = useState<PdfGoTo | null>(null);
  const shown = useMemo(() => (show === 'flagged' ? test.questions.filter(toCheck) : test.questions), [show, test.questions]);
  const unanswered = test.questions.filter((q) => !answered(q)).length;
  const blockers = [
    test.questions.length === 0 && t('It has no questions.'),
    unanswered > 0 && tn(unanswered, '{n} question has no answer.', '{n} questions have no answer.'),
    test.counts.flagged > 0 && tn(test.counts.flagged, '{n} flagged question isn’t checked.', '{n} flagged questions aren’t checked.'),
    test.files.build_error ? t('The PDFs couldn’t be made.') : (test.files.stale || !test.files.booklet) && t('The PDFs are being made.'),
  ].filter((b): b is string => !!b);
  const openPage = (page: number) => {
    setKind('original');
    setGoTo({ page, at: Date.now() });
  };
  const deleteIt = () =>
    window.confirm(t('Delete {code} with its files? This can’t be undone.', { code: test.code })) &&
    remove.mutate(undefined, { onSuccess: () => void navigate('/exams/tests', { replace: true }) });
  return (
    <div className="stack">
      <Link to="/exams/tests" className="small">
        <ArrowLeft size={14} aria-hidden /> {t('Tests')}
      </Link>
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={FileText} />
            {test.code}
          </h1>
          <p className="muted" style={{ margin: 0 }}>
            <b>{test.title}</b>. {t(SUBJECT[test.subject])}
            {test.level ? `, ${test.level}` : ''}. {t('Suits: {kinds}.', { kinds: kindsText(test.kinds).toLowerCase() })}{' '}
            {test.source === 'variant'
              ? t('Moved in from an old exam variant.')
              : test.files.original_name
                ? t('Imported from {file} by {name}, {when}.', { file: test.files.original_name, name: test.created_by, when: dateTime(test.created_at) })
                : t('Imported by {name}, {when}.', { name: test.created_by, when: dateTime(test.created_at) })}
          </p>
          <div className="toolbar" style={{ marginTop: 8 }}>
            <TestStateChip t={test} />
            <span className="chip plain">{tn(test.questions.length, '{n} question', '{n} questions')}</span>
            {test.approved_at && (
              <span className="small muted">
                {t('Approved by {name}, {when}', { name: test.approved_by ?? '', when: dateTime(test.approved_at) })}
              </span>
            )}
          </div>
        </div>
        <div className="toolbar">
          {test.state === 'failed' && (
            <button className="btn" disabled={action.isPending} onClick={() => action.mutate('retry')}>
              {t('Retry the import')}
            </button>
          )}
          {editable && test.state === 'review' && (
            <button
              className="btn"
              disabled={action.isPending || blockers.length > 0}
              title={blockers.join(' ')}
              onClick={() => window.confirm(t('Approve {code}? It can then be chosen for a sitting.', { code: test.code })) && action.mutate('approve')}>
              <Check size={15} aria-hidden /> {t('Approve')}
            </button>
          )}
          {editable && test.state === 'ready' && (
            <button className="btn secondary" disabled={action.isPending} onClick={() => action.mutate('reopen')}>
              {t('Reopen for changes')}
            </button>
          )}
          {editable && (test.state === 'review' || test.state === 'ready') && !details && (
            <button className="btn secondary" onClick={() => setDetails(true)}>
              <Pencil size={14} aria-hidden /> {t('Details')}
            </button>
          )}
          {!test.used_by && test.state !== 'importing' && (
            <button className="btn secondary" disabled={remove.isPending} onClick={deleteIt}>
              {t('Delete')}
            </button>
          )}
        </div>
      </div>

      {action.isError && <ErrorNotice error={action.error} title={t('Not done')} />}
      {remove.isError && <ErrorNotice error={remove.error} title={t('Not deleted')} />}
      {test.used_by && (
        <Notice title={t('Sat in a sitting')}>
          {tx('{exam} is sat on this test, so it stays as it is.', { exam: <Link to={`/exams/sessions/${test.used_by.session_id}`}>{test.used_by.exam}</Link> })}
        </Notice>
      )}
      {test.state === 'importing' && test.job && (
        <div className="card stack">
          <b>{t('Claude is reading the PDF')}</b>
          <JobLine job={test.job} />
          <p className="small muted" style={{ margin: 0 }}>
            {t('You can leave this page; the questions show here as they are read, and the test opens for review when it is done.')}
          </p>
        </div>
      )}
      {test.state === 'failed' && (
        <Notice tone="error" title={t('The import stopped')}>
          {test.job?.error ?? t('Something went wrong.')} {t('Retry goes on from the step it stopped at.')}
        </Notice>
      )}
      {test.files.build_error && (
        <Notice tone="error" title={t('The PDFs couldn’t be made')}>
          <pre className="pre small" style={{ whiteSpace: 'pre-wrap', margin: 0 }}>
            {test.files.build_error}
          </pre>
          {t('Change what it names (often a formula), and they are made again by themselves.')}
          {editable && (
            <div>
              <button className="btn secondary small" disabled={action.isPending} onClick={() => action.mutate('build')}>
                {t('Try again now')}
              </button>
            </div>
          )}
        </Notice>
      )}
      {editable && test.state === 'review' && blockers.length > 0 && test.questions.length > 0 && (
        <Notice tone="warning" title={t('Before approving')}>
          <ul style={{ margin: 0, paddingLeft: 18 }}>
            {blockers.map((b) => (
              <li key={b}>{b}</li>
            ))}
          </ul>
        </Notice>
      )}
      {details && <MetaForm t={test} onDone={() => setDetails(false)} />}

      <div className="test-review">
        <aside className="card test-review-pdf">
          <PdfPane t={test} kinds={['original', 'booklet', 'key']} kind={kind} onKind={setKind} goTo={goTo} />
          <p className="small muted" style={{ margin: 0 }}>
            {filesText(test)}
            {rebuilding(test) && ` ${t('A change is laid out about 20 seconds after the last one.')}`}
          </p>
        </aside>
        <section className="stack">
          {test.modules.length > 0 && (
            <div className="test-modules">
              {test.modules.map((m, i) => (
                <div key={i} className="test-module">
                  <b className="small">{t('Module {n}: {title}', { n: i + 1, title: m.title })}</b>
                  <span className="small muted">
                    {tn(
                      test.questions.filter((q) => q.module === i + 1).length,
                      '{n} question',
                      '{n} questions',
                    )}
                    {m.minutes ? `, ${tn(m.minutes, '{n} minute', '{n} minutes')}` : ''}
                  </span>
                </div>
              ))}
            </div>
          )}
          <div className="toolbar">
            <div className="seg" role="tablist" aria-label={t('Which questions')}>
              <button type="button" role="tab" aria-selected={show === 'flagged'} className={show === 'flagged' ? 'on' : ''} onClick={() => setShow('flagged')}>
                {t('To check')}
                <span className="count">{test.questions.filter(toCheck).length}</span>
              </button>
              <button type="button" role="tab" aria-selected={show === 'all'} className={show === 'all' ? 'on' : ''} onClick={() => setShow('all')}>
                {t('All')}
                <span className="count">{test.questions.length}</span>
              </button>
            </div>
          </div>
          {shown.length === 0 && (
            <div className="card small muted">
              {test.questions.length === 0
                ? test.state === 'importing'
                  ? t('The questions show here as Claude reads them.')
                  : t('No questions.')
                : t('Nothing left to check. Look through All before approving.')}
            </div>
          )}
          {shown.map((q) =>
            editing === q.number ? (
              <QuestionForm key={`edit-${q.number}`} t={test} q={q} onDone={() => setEditing(null)} />
            ) : (
              <QuestionCard key={q.number} t={test} q={q} editable={editable} onEdit={() => setEditing(q.number)} onPage={openPage} />
            ),
          )}
          {editable &&
            (adding ? (
              <QuestionForm t={test} onDone={() => setAdding(false)} />
            ) : (
              <div>
                <button className="btn secondary small" onClick={() => setAdding(true)}>
                  <Plus size={14} aria-hidden /> {t('Add a question')}
                </button>
              </div>
            ))}
        </section>
      </div>
    </div>
  );
}

function QuestionCard({ t: test, q, editable, onEdit, onPage }: { t: ExamTest; q: ExamTestQuestion; editable: boolean; onEdit: () => void; onPage: (page: number) => void }) {
  const check = useCheckExamTestQuestion(test.id);
  const resolve = (ref: string) => {
    if (!ref.startsWith('fig:') && !ref.startsWith('r2:')) return null;
    const name = ref.slice(ref.indexOf(':') + 1);
    const fig = q.figures.find((f) => f.name === name);
    // k: the file shown, so a replaced picture is fetched again
    return `${examTestFigure(test.id, q.number, name)}${fig ? `?k=${encodeURIComponent(fig.key)}` : ''}`;
  };
  const answer = q.type === 'mcq' ? q.correct : (q.accepted ?? []).join(', ');
  const module = test.modules[q.module - 1];
  return (
    <article className={`card tq${toCheck(q) ? ' tq-flagged' : ''}`} id={`q-${q.number}`}>
      <div className="tq-head">
        <div>
          <b>{t('Question {n}', { n: q.number })}</b>
          <span className="small muted">
            {' '}
            {t('Module {n}', { n: q.module })}
            {module ? `, ${module.title}` : ''}
            {q.type === 'grid_in' ? `, ${t('written answer')}` : ''}
          </span>
        </div>
        <div className="toolbar">
          {q.page !== null && test.files.original && (
            <button className="btn link small" onClick={() => onPage(q.page!)}>
              {t('Page {page} of the original', { page: q.page })}
            </button>
          )}
          {editable && (
            <>
              <button className="btn secondary small" onClick={onEdit}>
                <Pencil size={13} aria-hidden /> {t('Change')}
              </button>
              <button
                className={`btn small ${toCheck(q) ? '' : 'secondary'}`}
                disabled={check.isPending}
                onClick={() => check.mutate({ n: q.number, checked: !q.checked_at })}>
                {q.checked_at ? t('Not checked|undo') : t('Mark checked')}
              </button>
            </>
          )}
        </div>
      </div>
      {(q.flags.length > 0 || q.checked_at || !answered(q)) && (
        <div className="toolbar">
          {!answered(q) && <span className="chip danger">{t('No answer')}</span>}
          {q.flags.map((f) => (
            <span key={f} className="chip warning" title={t(FLAG[f].help)}>
              {t(FLAG[f].label)}
            </span>
          ))}
          {q.checked_at && (
            <span className="chip success" title={dateTime(q.checked_at)}>
              {t('Checked by {name}', { name: q.checked_by ?? '' })}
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
          <dt>{t('Answer')}</dt>
          <dd>{answer || <span className="muted">{t('none yet')}</span>}</dd>
        </div>
        {q.source_key && (
          <div>
            <dt>{t('The PDF’s key')}</dt>
            <dd>{q.source_key}</dd>
          </div>
        )}
        {q.solves.length > 0 && (
          <div>
            <dt>{t('Claude’s solutions')}</dt>
            <dd>{q.solves.map((s, i) => (s.error ? `${i + 1}: ${t('failed')}` : `${i + 1}: ${s.answer}`)).join(', ')}</dd>
          </div>
        )}
        {(q.domain || q.skill) && (
          <div>
            <dt>{t('Skill')}</dt>
            <dd>{[q.domain, q.skill].filter(Boolean).join(', ')}</dd>
          </div>
        )}
        {q.difficulty && (
          <div>
            <dt>{t('Difficulty')}</dt>
            <dd>{t(DIFFICULTY[q.difficulty])}</dd>
          </div>
        )}
      </dl>
      {q.figures.some((f) => f.cut || f.redrawn) && (
        <details className="tq-figures">
          <summary className="small">
            {q.figures.length === 1 ? t('The figure: cut and redrawn') : tn(q.figures.length, 'The {n} figure: cut and redrawn', 'The {n} figures: cut and redrawn')}
          </summary>
          {q.figures.map((f) => (
            <div key={f.name} className="tq-figure">
              {f.cut && (
                <figure>
                  <img src={examTestFigure(test.id, q.number, f.name, 'cut')} alt={t('Cut from the page: {alt}', { alt: f.alt })} loading="lazy" />
                  <figcaption className="small muted">{f.key === f.cut ? t('Cut from the page, used') : t('Cut from the page')}</figcaption>
                </figure>
              )}
              {f.redrawn && (
                <figure>
                  <img src={examTestFigure(test.id, q.number, f.name, 'redrawn')} alt={t('Redrawn: {alt}', { alt: f.alt })} loading="lazy" />
                  <figcaption className="small muted">{f.key === f.redrawn ? t('Redrawn, used') : t('Redrawn')}</figcaption>
                </figure>
              )}
              {f.note && <p className="small muted">{f.note}</p>}
            </div>
          ))}
        </details>
      )}
      {(q.explanation || q.solves.some((s) => s.solution)) && (
        <details>
          <summary className="small">{t('Explanation and solutions')}</summary>
          {q.explanation && <RichText text={q.explanation} resolve={resolve} />}
          {q.solves.map((s, i) =>
            s.solution || s.error ? (
              <div key={i} className="tq-solve">
                <b className="small">{s.answer ? t('Solution {n}: {answer}', { n: i + 1, answer: s.answer }) : t('Solution {n}', { n: i + 1 })}</b>
                {s.error ? <p className="small muted">{s.error}</p> : <RichText text={s.solution} />}
              </div>
            ) : null,
          )}
        </details>
      )}
      {check.isError && <ErrorNotice error={check.error} title={t('Not saved')} />}
    </article>
  );
}
