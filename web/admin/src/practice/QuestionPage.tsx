import { useEffect, useState, type ReactNode } from 'react';
import { Link, useBlocker, useParams, useSearchParams } from 'react-router';

import { ApiError, describe } from '../api/client';
import {
  usePracticeQuestion,
  usePracticeTest,
  useApproveQuestion,
  useSaveQuestion,
  useTaxonomy,
  type Figure,
  type Question,
  type QuestionEdit,
} from '../api/hooks';
import { ErrorNotice, Loading, Notice } from '../components/ui';
import { msg, t, tn, tx } from '../i18n';
import { dateTime } from '../lib/dates';
import { AlsoIn, placeLabel, RiskChip, StatusChip, subjectName } from './common';
import { diffWords } from './diff';
import { figuresIn } from './format';
import { downloadPicture } from './picture';
import { RichEditor } from './RichEditor';
import { figureUrl, RichText } from './RichText';

const LETTERS = ['A', 'B', 'C', 'D'] as const;

// One question: the editor on the left; how a student sees it, what the AI
// found, the bank's original screenshots and the history on the right.
export function PracticeQuestionPage() {
  const { id = '' } = useParams();
  const q = usePracticeQuestion(id);
  // Here, not in the form: saving remounts the form, and "Saved" must stay.
  const save = useSaveQuestion(id);
  if (q.isPending) return <Loading />;
  if (q.isError) return <ErrorNotice error={q.error} title={t('Couldn’t load this question')} />;
  // A new version (after saving) starts a fresh form.
  return <Editor key={`${q.data.id}-${q.data.version}`} question={q.data} save={save} />;
}

type Form = {
  passage: string;
  stem: string;
  choices: Record<string, string>;
  correct: string;
  accepted: string; // comma-separated, as typed
  explanation: string;
  domain: string;
  skill: string;
  difficulty: string;
  figures: Figure[];
};

function formOf(c: {
  passage?: string | null;
  stem?: string;
  choices?: Record<string, string> | null;
  correct?: string | null;
  accepted?: string[] | null;
  explanation?: string;
  domain?: string;
  skill?: string;
  difficulty?: string | null;
  figures?: Figure[] | null;
}): Form {
  return {
    passage: c.passage ?? '',
    stem: c.stem ?? '',
    choices: { A: '', B: '', C: '', D: '', ...(c.choices ?? {}) },
    correct: c.correct ?? '',
    accepted: (c.accepted ?? []).join(', '),
    explanation: c.explanation ?? '',
    domain: c.domain ?? '',
    skill: c.skill ?? '',
    difficulty: c.difficulty ?? '',
    figures: c.figures ?? [],
  };
}

function Editor({ question: q, save }: { question: Question; save: ReturnType<typeof useSaveQuestion> }) {
  const [initial] = useState(() => formOf(q));
  const [form, setForm] = useState<Form>(initial);
  const taxonomy = useTaxonomy();
  const [params] = useSearchParams();
  const testCode = params.get('test') ?? undefined;
  const mcq = q.type === 'mcq';

  const dirty = JSON.stringify(form) !== JSON.stringify(initial);
  const blocker = useBlocker(({ currentLocation, nextLocation }) => dirty && currentLocation.pathname !== nextLocation.pathname);
  useEffect(() => {
    if (blocker.state !== 'blocked') return;
    if (window.confirm(t('Leave without saving your changes?'))) blocker.proceed();
    else blocker.reset();
  }, [blocker]);
  useEffect(() => {
    if (!dirty) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener('beforeunload', warn);
    return () => window.removeEventListener('beforeunload', warn);
  }, [dirty]);

  const set = <K extends keyof Form>(key: K, value: Form[K]) => setForm((f) => ({ ...f, [key]: value }));
  const approval = useApproveQuestion(q.id);
  const fields = {
    ...(save.error instanceof ApiError ? (save.error.fields ?? {}) : {}),
    ...(approval.error instanceof ApiError ? (approval.error.fields ?? {}) : {}),
  };
  const conflict = [save.error, approval.error].some((e) => e instanceof ApiError && e.code === 'version_conflict');
  const approved = q.status === 'approved';

  // The figures are the images placed in the text; each keeps the kind the
  // review gave it (graph, chart…), new uploads are "other".
  function figuresOf(f: Form): Figure[] {
    const kinds = new Map(q.figures.map((x) => [x.key, x.kind]));
    const seen = new Set<string>();
    const out: Figure[] = [];
    for (const text of [f.passage, f.stem, ...(mcq ? LETTERS.map((l) => f.choices[l] ?? '') : [])]) {
      for (const x of figuresIn(text)) {
        if (seen.has(x.key)) continue;
        seen.add(x.key);
        out.push({ key: x.key, alt: x.alt, kind: kinds.get(x.key) ?? 'other' });
      }
    }
    return out;
  }

  // The form as the API takes it, for Save and Export image.
  function bodyOf(): QuestionEdit {
    return {
      version: q.version,
      passage: form.passage.trim() ? form.passage : null,
      stem: form.stem,
      choices: mcq ? form.choices : null,
      figures: figuresOf(form),
      correct: mcq ? form.correct : '',
      accepted: mcq ? null : form.accepted.split(',').map((a) => a.trim()).filter(Boolean),
      explanation: form.explanation,
      domain: form.domain,
      skill: form.skill,
      difficulty: (form.difficulty || '') as QuestionEdit['difficulty'],
    };
  }

  function submit() {
    save.mutate(bodyOf());
  }

  const [exporting, setExporting] = useState(false);
  const [exportError, setExportError] = useState<string | null>(null);
  async function exportPicture() {
    setExporting(true);
    setExportError(null);
    try {
      await downloadPicture(q.id, testCode, bodyOf());
    } catch (e) {
      setExportError(describe(e));
    } finally {
      setExporting(false);
    }
  }

  const domains = taxonomy.data?.subjects[q.subject] ?? {};
  const preview: Form = form;

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <div className="small toolbar" style={{ gap: 14 }}>
            <Link to="/practice">{t('Practice tests')}</Link>
            {testCode && <Link to={`/practice/tests/${testCode}`}>{testCode}</Link>}
            <Link to="/practice/queue">{t('Questions to fix')}</Link>
          </div>
          <h1>{q.places.length > 0 ? placeLabel(q.places.find((p) => p.test === testCode) ?? q.places[0]!) : t('Question')}</h1>
          <div className="toolbar" style={{ marginTop: 8 }}>
            <RiskChip risk={q.ai_risk} />
            <StatusChip status={q.status} auto={q.auto_approved} />
            <span className="chip plain">{subjectName(q.subject)}</span>
            <span className="chip plain">{mcq ? t('Multiple choice') : t('Grid-in')}</span>
            <span className="small faint">{t('Version {version}', { version: q.version })}</span>
          </div>
          <AlsoIn places={q.places} test={testCode ?? q.places[0]?.test} />
        </div>
        <div className="toolbar">
          {testCode && <PrevNext test={testCode} id={q.id} />}
          <button className="btn secondary" disabled={exporting} title={t('Download the question as a picture, as it is in the form')} onClick={() => void exportPicture()}>
            {exporting ? t('Drawing…|picture') : t('Export image')}
          </button>
          <button className="btn secondary" disabled={!dirty || save.isPending} onClick={() => setForm(initial)}>
            {t('Undo changes')}
          </button>
          <button className="btn" disabled={!dirty || save.isPending} onClick={submit}>
            {save.isPending ? t('Saving…') : t('Save')}
          </button>
          {approved ? (
            <button
              className="btn secondary"
              disabled={dirty || approval.isPending}
              onClick={() => approval.mutate({ version: q.version, approved: false })}>
              {t('Take back approval')}
            </button>
          ) : (
            <button
              className="btn success"
              disabled={dirty || approval.isPending}
              title={dirty ? t('Save your changes first') : t('It’s right and ready for students')}
              onClick={() => approval.mutate({ version: q.version, approved: true })}>
              {approval.isPending ? t('Approving…') : t('Approve')}
            </button>
          )}
        </div>
      </div>

      {q.places.length > 1 && (
        <Notice tone="info">
          {tn(q.places.length, 'This question is in {n} test; a change here changes it in all of them.', 'This question is in {n} tests; a change here changes it in all of them.')}
        </Notice>
      )}
      {approved && (
        <Notice tone="success">
          {q.auto_approved ? t('Approved automatically: its AI review is green.') : approvedLine(q.approved_by, q.approved_at)}{' '}
          {t('Saving a change sends it back to review.')}
        </Notice>
      )}
      {save.isSuccess && !dirty && save.data.id === q.id && !approved && (
        <Notice tone="info">{t('Saved as version {version}. When it’s right, approve it.', { version: q.version })}</Notice>
      )}
      {exportError && <Notice tone="error" title={t('Couldn’t export the picture')}>{exportError}</Notice>}
      {approval.isError && !conflict && (
        <Notice tone="error" title={Object.keys(fields).length ? t('It can’t be approved yet: fix the marked fields') : t('Couldn’t change the approval')}>
          {Object.keys(fields).length ? null : describe(approval.error)}
        </Notice>
      )}
      {conflict && (
        <Notice tone="error" title={t('Someone saved this question after you opened it')}>
          {tx('Copy what you changed, then {reload} to see their version.', {
            reload: (
              <button className="btn link" onClick={() => window.location.reload()}>
                {t('reload')}
              </button>
            ),
          })}
        </Notice>
      )}
      {save.isError && !conflict && (
        <Notice tone="error" title={Object.keys(fields).length ? t('Fix the marked fields') : t('Couldn’t save')}>
          {Object.keys(fields).length ? null : describe(save.error)}
          {Object.entries(fields)
            .filter(([k]) => k.startsWith('figures'))
            .map(([k, v]) => (
              <div key={k} className="field-error">
                {k === 'figures' ? v : t('Image {n}: {error}', { n: Number(k.split('.')[1]) + 1, error: v })}
              </div>
            ))}
          {fields.choices && <div className="field-error">{fields.choices}</div>}
        </Notice>
      )}

      <div className="editor">
        <div className="stack">
          <div className="panel">
            {(q.subject === 'english' || form.passage) && (
              <RichField label={t('Passage')} value={form.passage} onChange={(v) => set('passage', v)} error={fields.passage} />
            )}
            <RichField label={t('Question')} value={form.stem} onChange={(v) => set('stem', v)} error={fields.stem} />
            {mcq ? (
              <div className="field">
                <label>{t('Choices (pick the correct one)')}</label>
                {LETTERS.map((l) => (
                  <div key={l} className="choice-edit">
                    <label className="check" title={t('Correct answer')}>
                      <input type="radio" name="correct" checked={form.correct === l} onChange={() => set('correct', l)} /> {l}
                    </label>
                    <div className="field" style={{ flex: 1 }}>
                      <RichEditor
                        compact
                        rich={false}
                        label={t('Choice {letter}', { letter: l })}
                        value={form.choices[l] ?? ''}
                        invalid={!!fields[`choices.${l}`]}
                        onChange={(v) => setForm((f) => ({ ...f, choices: { ...f.choices, [l]: v } }))}
                      />
                      {fields[`choices.${l}`] && <span className="field-error">{fields[`choices.${l}`]}</span>}
                    </div>
                  </div>
                ))}
                {fields.correct && <span className="field-error">{fields.correct}</span>}
              </div>
            ) : (
              <div className="field">
                <label htmlFor="accepted">{t('Correct answers (every form a student may enter, separated by commas)')}</label>
                <input id="accepted" className="input" value={form.accepted} onChange={(e) => set('accepted', e.target.value)} placeholder="17/2, 8.5" />
                {fields.accepted && <span className="field-error">{fields.accepted}</span>}
              </div>
            )}
            <RichField label={t('Explanation')} value={form.explanation} onChange={(v) => set('explanation', v)} error={fields.explanation} images={false} />

            <div className="grid-3">
              <div className="field">
                <label htmlFor="domain">{t('Domain')}</label>
                <select
                  id="domain"
                  className="select"
                  value={form.domain}
                  onChange={(e) => setForm((f) => ({ ...f, domain: e.target.value, skill: '' }))}>
                  <option value="">—</option>
                  {Object.keys(domains).map((d) => (
                    <option key={d}>{d}</option>
                  ))}
                </select>
                {fields.domain && <span className="field-error">{fields.domain}</span>}
              </div>
              <div className="field">
                <label htmlFor="skill">{t('Skill')}</label>
                <select id="skill" className="select" value={form.skill} onChange={(e) => set('skill', e.target.value)}>
                  <option value="">—</option>
                  {(domains[form.domain] ?? []).map((s) => (
                    <option key={s}>{s}</option>
                  ))}
                </select>
                {fields.skill && <span className="field-error">{fields.skill}</span>}
              </div>
              <div className="field">
                <label htmlFor="difficulty">{t('Difficulty')}</label>
                <select id="difficulty" className="select" value={form.difficulty} onChange={(e) => set('difficulty', e.target.value)}>
                  <option value="">—</option>
                  <option value="easy">{t('Easy')}</option>
                  <option value="medium">{t('Medium')}</option>
                  <option value="hard">{t('Hard')}</option>
                </select>
              </div>
            </div>

            <EditorHelp />
          </div>
        </div>

        <div className="stack">
          <div className="panel">
            <h2>{t('Student view')}</h2>
            <QuestionView form={preview} mcq={mcq} />
            <details>
              <summary className="small muted">{t('Explanation')}</summary>
              <RichText text={preview.explanation} />
            </details>
          </div>
          {q.reviews.map((r) => (
            <AIReview
              key={`${r.test}-${r.qid}`}
              review={r}
              form={form}
              saved={initial}
              mcq={mcq}
              fixApplied={q.versions.some((v) => v.source === 'ai_fix')}
              onApply={(patch) => setForm((f) => ({ ...f, ...patch, choices: { ...f.choices, ...patch.choices } }))}
            />
          ))}
          <History question={q} onLoad={(content) => setForm(formOf(content as Parameters<typeof formOf>[0]))} />
        </div>
      </div>
    </div>
  );
}

function RichField({ label, value, onChange, error, images = true }: { label: string; value: string; onChange: (v: string) => void; error?: string; images?: boolean }) {
  return (
    <div className="field">
      <label>{label}</label>
      <RichEditor label={label} value={value} onChange={onChange} images={images} invalid={!!error} />
      {error && <span className="field-error">{error}</span>}
    </div>
  );
}

function QuestionView({ form, mcq }: { form: Form; mcq: boolean }) {
  return (
    <div className="student">
      {form.passage && <RichText text={form.passage} className="passage" />}
      <RichText text={form.stem} />
      {mcq ? (
        <ol className="choices">
          {LETTERS.map((l) => (
            <li key={l} className={form.correct === l ? 'correct' : ''}>
              <span className="letter">{l}</span>
              <RichText text={form.choices[l]} />
            </li>
          ))}
        </ol>
      ) : (
        <p className="small muted">{t('Answer: {answer}', { answer: form.accepted || '—' })}</p>
      )}
    </div>
  );
}

function EditorHelp() {
  // What to type, as it is typed: never translated.
  const sqrt = <b>sqrt</b>; // i18n-ignore
  const pi = <b>pi</b>; // i18n-ignore
  return (
    <details className="small muted">
      <summary>{t('How to edit')}</summary>
      <ul>
        <li>{t('Select words and press B, I or U (or Ctrl+B, Ctrl+I, Ctrl+U).')}</li>
        <li>
          {tx('√x adds math (or Ctrl+M). Type as on a calculator: {slash} makes a fraction, {caret} a power, {sqrt} a root, {pi} gives π. Click any math to change it.', {
            slash: <b>/</b>,
            caret: <b>^</b>,
            sqrt,
            pi,
          })}
        </li>
        <li>{t('Paste a screenshot straight into the text, or use the picture button; then describe what it shows.')}</li>
        <li>{t('___ adds a blank to fill. Lists and tables have their own buttons.')}</li>
        <li>{t('</> shows the text code behind it, if you ever need it.')}</li>
      </ul>
    </details>
  );
}

/** "Approved by Aziza, Mon, 12 Oct 2026, 14:05." */
function approvedLine(by: string | null | undefined, at: string | null | undefined): string {
  if (by && at) return t('Approved by {name}, {when}.', { name: by, when: dateTime(at) });
  if (by) return t('Approved by {name}.', { name: by });
  if (at) return t('Approved, {when}.', { when: dateTime(at) });
  return t('Approved.');
}

// ---- What the AI found ----

type Rec = Record<string, unknown>;
const obj = (v: unknown): Rec => (v && typeof v === 'object' && !Array.isArray(v) ? (v as Rec) : {});
const arr = (v: unknown): Rec[] => (Array.isArray(v) ? v.map(obj) : []);
const str = (v: unknown): string => (typeof v === 'string' ? v : v == null ? '' : String(v));

// The headline of a review: what the AI concluded, in a sentence.
function verdictLine(r: Rec): string {
  const key = str(r.key);
  const answer = key || (Array.isArray(r.accepted) ? r.accepted.map(String).join(', ') : ''); // grid-in: every accepted form
  const solves = arr(r.blind_solves);
  const agree = solves.length > 0 && solves.every((s) => s.matches_key === true);
  switch (str(r.verdict)) {
    case 'key_correct':
      if (answer) return agree ? t('The answer ({answer}) is right: both AI solvers got it.', { answer }) : t('The answer ({answer}) is right.', { answer });
      return agree ? t('The answer is right: both AI solvers got it.') : t('The answer is right.');
    case 'key_wrong': {
      const bank = str(r.bank_key);
      const ai = str(r.proposed_key) || key;
      if (bank && ai) return t('The bank’s answer ({bank}) looks wrong; the AI’s answer is {answer}. Check it and fix the key.', { bank, answer: ai });
      if (bank) return t('The bank’s answer ({bank}) looks wrong. Check it and fix the key.', { bank });
      if (ai) return t('The bank’s answer looks wrong; the AI’s answer is {answer}. Check it and fix the key.', { answer: ai });
      return t('The bank’s answer looks wrong. Check it and fix the key.');
    }
    case 'ambiguous':
      return t('More than one answer can be argued for. The question needs a fix so only one is right.');
    case 'broken':
      return t('The question can’t be answered as written (something is missing or wrong). It needs a fix.');
    case 'unsolvable':
      return t('The AI couldn’t solve it. Check it by hand.');
    default:
      return str(r.verdict).replace(/_/g, ' ');
  }
}

// Why a review isn't green, in plain words (its risk reasons; issues and the
// verdict are shown on their own).
function whyLines(r: Rec): string[] {
  const out = new Set<string>();
  for (const reason of Array.isArray(r.risk_reasons) ? r.risk_reasons.map(String) : []) {
    if (reason.startsWith('transcription')) out.add(t('The text was copied from the bank’s screenshots with some doubt: compare it with them.'));
    else if (reason.endsWith('disagrees with the key')) out.add(t('One AI solver got a different answer: check the key.'));
    else if (/^(opus|sonnet) (medium|low)$/.test(reason)) out.add(t('An AI solver wasn’t fully sure of its answer.'));
  }
  return [...out];
}

// A proposed fix as form changes: {"stem": …, "choices.B": …, "key": "C",
// "accepted": [...]}. Null if it names a field the form doesn't have.
type Patch = Partial<Omit<Form, 'choices'>> & { choices?: Record<string, string> };
function patchOf(fix: Rec, mcq: boolean): Patch | null {
  const p: Patch = {};
  for (const [field, v] of Object.entries(fix)) {
    const choice = /^choices\.([A-D])$/.exec(field)?.[1];
    if (field === 'passage' || field === 'stem' || field === 'explanation') p[field] = str(v);
    else if (field === 'key' && mcq) p.correct = str(v);
    else if (field === 'accepted' && !mcq && Array.isArray(v)) p.accepted = v.map(String).join(', ');
    else if (choice && mcq) p.choices = { ...p.choices, [choice]: str(v) };
    else return null;
  }
  return Object.keys(p).length ? p : null;
}

const FIELD: Record<string, string> = {
  passage: msg('Passage'),
  stem: msg('Question'),
  correct: msg('Answer key'),
  accepted: msg('Accepted answers'),
  explanation: msg('Explanation'),
};

// Images in a compared text read as their description.
const plain = (s: string) => s.replace(/!\[([^\]]*)\]\([^)]*\)/g, (_, alt: string) => t('[image: {alt}]', { alt }));

// The fix step's labels (tools/prompts/fix.md in the questionbank).
const KIND: Record<string, { label: string; tone: string }> = {
  corrected: { label: msg('Corrected'), tone: 'plain' },
  restored: { label: msg('Restored missing text'), tone: 'plain' },
  invented: { label: msg('Made up by the AI'), tone: 'warning' },
  redrawn: { label: msg('Figure redrawn'), tone: 'plain' },
};

// How sure the AI was, in the review's own words.
const CONFIDENCE: Record<string, string> = { high: msg('high'), medium: msg('medium'), low: msg('low') };
const confidence = (v: unknown) => {
  const c = str(v);
  return CONFIDENCE[c] ? t(CONFIDENCE[c]) : c;
};

function ProposedFix({
  fix,
  saved,
  form,
  mcq,
  onApply,
  title,
  children,
}: {
  fix: Rec;
  saved: Form;
  form: Form;
  mcq: boolean;
  onApply: (p: Patch) => void;
  title?: string;
  children?: ReactNode;
}) {
  const patch = patchOf(fix, mcq);
  if (!patch) {
    return (
      <div>
        <div className="small muted">{t('The AI’s proposed fix (apply it by hand if it’s right)')}</div>
        <pre className="pre small">{JSON.stringify(fix, null, 1)}</pre>
      </div>
    );
  }
  // Each change: the field, as saved, in the form, and as the fix has it.
  const rows: [string, string, string, string][] = [];
  for (const [k, v] of Object.entries(patch)) {
    if (k === 'choices') {
      for (const [l, text] of Object.entries(v as Record<string, string>)) rows.push([t('Choice {letter}', { letter: l }), saved.choices[l] ?? '', form.choices[l] ?? '', text]);
    } else {
      rows.push([FIELD[k] ? t(FIELD[k]) : k, String(saved[k as keyof Form] ?? ''), String(form[k as keyof Form] ?? ''), String(v)]);
    }
  }
  if (rows.every(([, was, , next]) => was === next)) return <p className="small muted ai-summary">{t('Its proposed fix is in the saved question.')}</p>;
  const inForm = rows.every(([, , now, next]) => now === next);
  return (
    <div className="ai-fix">
      <div className="toolbar" style={{ justifyContent: 'space-between' }}>
        <b>{title ?? t('The AI’s proposed fix')}</b>
        {inForm ? (
          <span className="small muted">{t('Applied in the form: check it, then Save and Approve.')}</span>
        ) : (
          <button className="btn small" onClick={() => onApply(patch)}>
            {t('Apply fix')}
          </button>
        )}
      </div>
      {children}
      {rows.map(([label, was, , next]) => (
        <div key={label} className="ai-fix-row">
          <div className="small faint">{label}</div>
          <div className="small ai-fix-diff">
            {diffWords(plain(was), plain(next)).map((sg, k) =>
              sg.kind === 'same' ? (
                <span key={k}>{sg.text}</span>
              ) : (
                <span key={k} className={sg.kind === 'del' ? 'ai-fix-old' : 'ai-fix-new'}>
                  {sg.text}
                </span>
              ),
            )}
          </div>
        </div>
      ))}
    </div>
  );
}

/** The fix step's corrected version: what kind of change, why, and the change itself. */
function FixView({ fix, saved, form, mcq, onApply }: { fix: Rec; saved: Form; form: Form; mcq: boolean; onApply: (p: Patch) => void }) {
  const kinds = Array.isArray(fix.kinds) ? fix.kinds.map(String) : [];
  const figures = arr(fix.figures);
  const needsPerson = str(fix.needs_person);
  const changes = obj(fix.changes);
  return (
    <>
      {needsPerson && (
        <Notice tone="warning" title={t('A person must step in')}>
          {needsPerson}
        </Notice>
      )}
      {Object.keys(changes).length === 0 ? (
        <p className="small muted ai-summary">{t('No change needed: {note}', { note: str(fix.note) })}</p>
      ) : (
        <ProposedFix fix={changes} saved={saved} form={form} mcq={mcq} onApply={onApply} title={t('The AI’s fixed version')}>
          <div className="toolbar">
            {kinds.map((k) => (
              <span key={k} className={`chip ${KIND[k]?.tone ?? 'plain'}`}>
                {KIND[k] ? t(KIND[k].label) : k}
              </span>
            ))}
            <span className="small faint">{t('Confidence: {level}', { level: confidence(fix.confidence) })}</span>
          </div>
          <div className="small">{str(fix.note)}</div>
          {figures.map((f) => (
            <img key={str(f.key)} className="ai-fix-figure" src={figureUrl(str(f.key))} alt={str(f.alt)} />
          ))}
          {str(fix.check) && <div className="small muted">{str(fix.check)}</div>}
        </ProposedFix>
      )}
    </>
  );
}

/** The AI review, summed up; everything it recorded is one click away. */
function AIReview({
  review,
  form,
  saved,
  mcq,
  fixApplied,
  onApply,
}: {
  review: Question['reviews'][number];
  form: Form;
  saved: Form;
  mcq: boolean;
  fixApplied: boolean;
  onApply: (p: Patch) => void;
}) {
  const r = obj(review.record);
  const adj = obj(r.adjudication);
  const ex = obj(r.explanation);
  const images = obj(obj(r.source).images);
  const issues = arr(r.issues);
  const toFix = issues.filter((i) => str(i.severity) !== 'cosmetic');
  const keyChanged = str(r.bank_key) !== str(r.key);
  return (
    <div className="panel">
      <div className="card-head" style={{ margin: 0 }}>
        <h2>{t('AI review, {test}', { test: review.test })}</h2>
        <RiskChip risk={review.risk} />
      </div>
      <p className="ai-summary">{verdictLine(r)}</p>
      {whyLines(r).length > 0 && (
        <ul className="issues small">
          {whyLines(r).map((w) => (
            <li key={w}>{w}</li>
          ))}
        </ul>
      )}
      {toFix.length > 0 && (
        <ul className="issues">
          {toFix.map((i, k) => (
            <li key={k}>
              <span className={`chip ${str(i.severity) === 'blocking' ? 'danger' : 'warning'}`}>{str(i.severity) === 'blocking' ? t('must fix') : t('fix')}</span>{' '}
              {str(i.detail)}
            </li>
          ))}
        </ul>
      )}
      {r.fix != null ? (
        <FixView fix={obj(r.fix)} saved={saved} form={form} mcq={mcq} onApply={onApply} />
      ) : (
        r.proposed_fix != null &&
        (fixApplied ? (
          <p className="small muted ai-summary">{t('Its proposed fix was applied automatically (see History; you can load the earlier version).')}</p>
        ) : (
          <ProposedFix fix={obj(r.proposed_fix)} saved={saved} form={form} mcq={mcq} onApply={onApply} />
        ))
      )}
      <details>
        <summary className="small muted">{t('Full review')}</summary>
        <dl className="facts">
          <dt>{t('Verdict')}</dt>
          <dd>{str(r.verdict).replace('_', ' ')}</dd>
          <dt>{t('Bank’s key')}</dt>
          <dd>
            {str(r.bank_key) || '—'}
            {keyChanged && (
              <>
                {' '}
                → {tx('AI proposes {key}', { key: <b>{str(r.key)}</b> })}
              </>
            )}
          </dd>
          <dt>{t('Blind solves')}</dt>
          <dd>
            {arr(r.blind_solves).map((s, i) => (
              <div key={i}>
                <b>{str(s.answer)}</b> <span className="faint">({str(s.solver)}, {confidence(s.confidence)})</span> {str(s.reasoning)}
              </div>
            ))}
          </dd>
          {str(adj.reason) && (
            <>
              <dt>{t('Decision')}</dt>
              <dd>
                {str(adj.reason)}
                {str(adj.proof) && <div className="small muted pre">{str(adj.proof)}</div>}
              </dd>
            </>
          )}
          <dt>{t('Bank explanation')}</dt>
          <dd>
            {str(ex.bank_status).replace('_', ' ') || '—'}
            {str(ex.disputed_quote) && <div className="small muted">{t('Disputed: “{quote}”', { quote: str(ex.disputed_quote) })}</div>}
          </dd>
        </dl>
        {issues.length > 0 && (
          <ul className="issues">
            {issues.map((i, k) => (
              <li key={k}>
                <span className={`chip ${str(i.severity) === 'blocking' ? 'danger' : str(i.severity) === 'content' ? 'warning' : 'plain'}`}>
                  {str(i.severity)}
                </span>{' '}
                <b>{str(i.kind).replace(/_/g, ' ')}</b>: {str(i.detail)}
              </li>
            ))}
          </ul>
        )}
      </details>
      {Object.keys(images).length > 0 && (
        <details>
          <summary className="small muted">{t('The bank’s original screenshots')}</summary>
          <div className="originals">
            {Object.entries(images).map(([slot, key]) => (
              <figure key={slot}>
                <img src={figureUrl(str(key))} alt={slot === 'question' ? t('Original question') : t('Original choice {letter}', { letter: slot })} loading="lazy" />
                <figcaption className="small faint">{slot === 'question' ? t('Question') : t('Choice {letter}', { letter: slot })}</figcaption>
              </figure>
            ))}
          </div>
        </details>
      )}
    </div>
  );
}

function History({ question: q, onLoad }: { question: Question; onLoad: (content: Rec) => void }) {
  return (
    <div className="panel">
      <h2>{t('History')}</h2>
      <ul className="timeline">
        {q.versions.map((v) => (
          <li key={v.version}>
            {/* i18n-ignore */}
            <span className="small faint">v{v.version}</span>
            <span className="toolbar" style={{ justifyContent: 'space-between' }}>
              <span>
                {v.source === 'import'
                  ? t('Loaded from the AI review')
                  : v.source === 'ai_fix'
                    ? t('Fixed by the AI review (its proposed fix)')
                    : v.source === 'draft'
                      ? t('Added as a draft, written outside the AI review')
                      : v.source === 'report_fix'
                        ? t('Fixed by the AI after a student’s report the teachers’ group found genuine')
                        : v.created_by
                          ? t('Edited by {name}', { name: v.created_by })
                          : t('Edited by an editor')}
                <span className="small faint">, {dateTime(v.created_at)}</span>
              </span>
              {v.version !== q.version && (
                <button className="btn link small" onClick={() => onLoad(obj(v.content))}>
                  {t('Load into the editor')}
                </button>
              )}
            </span>
          </li>
        ))}
      </ul>
    </div>
  );
}

// ---- Moving through a test ----

function PrevNext({ test, id }: { test: string; id: string }) {
  const tq = usePracticeTest(test);
  const slots = tq.data?.slots ?? [];
  const i = slots.findIndex((s) => s.id === id);
  if (i < 0) return null;
  const link = (j: number) => `/practice/questions/${slots[j]!.id}?test=${encodeURIComponent(test)}`;
  return (
    <span className="toolbar">
      {i > 0 ? (
        <Link className="btn secondary small" to={link(i - 1)}>
          ‹ {t('Previous')}
        </Link>
      ) : null}
      <span className="small faint tabular">
        {i + 1}/{slots.length}
      </span>
      {i < slots.length - 1 ? (
        <Link className="btn secondary small" to={link(i + 1)}>
          {t('Next')} ›
        </Link>
      ) : null}
    </span>
  );
}
