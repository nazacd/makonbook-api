import { Plus, Trash2 } from 'lucide-react';
import { useState, type FormEvent } from 'react';

import { ApiError } from '../api/client';
import {
  examTestFigure,
  useAddExamTestQuestion,
  useDeleteExamTestQuestion,
  useReplaceExamTestFigure,
  useSaveExamTest,
  useSaveExamTestQuestion,
  useTaxonomy,
  type ExamTest,
  type ExamTestModule,
  type ExamTestQuestion,
  type ExamTestQuestionInput,
} from '../api/hooks';
import { ErrorNotice } from '../components/ui';
import { RichEditor } from '../practice/RichEditor';
import { RichText } from '../practice/RichText';
import { KIND, SUBJECT, type ExamKind } from './common';

// The forms of a library test's page: its details, and a question to change
// or add. Text is the question format (math in \( \), figures as
// ![words](fig:name) on their own line, kept as written here); the figures
// themselves are chosen below the question: the cut from the page, Claude's
// redraw, or a picture of the examiner's own.

const LETTERS = ['A', 'B', 'C', 'D'] as const;

type FigureChoice = { name: string; alt: string; use: '' | 'cut' | 'redrawn' };

type Form = {
  module: number;
  type: 'mcq' | 'grid_in';
  passage: string;
  stem: string;
  choices: Record<string, string>;
  correct: string;
  accepted: string;
  explanation: string;
  domain: string;
  skill: string;
  difficulty: '' | 'easy' | 'medium' | 'hard';
  figures: FigureChoice[];
  number: number; // a new question's place: 0 is last
};

function formOf(q?: ExamTestQuestion): Form {
  return {
    module: q?.module ?? 1,
    type: q?.type ?? 'mcq',
    passage: q?.passage ?? '',
    stem: q?.stem ?? '',
    choices: { A: '', B: '', C: '', D: '', ...(q?.choices ?? {}) },
    correct: q?.correct ?? '',
    accepted: (q?.accepted ?? []).join(', '),
    explanation: q?.explanation ?? '',
    domain: q?.domain ?? '',
    skill: q?.skill ?? '',
    difficulty: q?.difficulty ?? '',
    figures: (q?.figures ?? []).map((f) => ({ name: f.name, alt: f.alt, use: '' })),
    number: 0,
  };
}

function bodyOf(f: Form): ExamTestQuestionInput {
  const mcq = f.type === 'mcq';
  return {
    module: f.module,
    type: f.type,
    passage: f.passage.trim() ? f.passage : null,
    stem: f.stem,
    choices: mcq ? Object.fromEntries(LETTERS.filter((l) => f.choices[l]?.trim()).map((l) => [l, f.choices[l]!])) : undefined,
    correct: mcq && f.correct ? f.correct : null,
    accepted: mcq
      ? []
      : f.accepted
          .split(',')
          .map((a) => a.trim())
          .filter(Boolean),
    explanation: f.explanation,
    domain: f.domain.trim(),
    skill: f.skill.trim(),
    difficulty: f.difficulty || null,
    figures: f.figures,
  };
}

export function QuestionForm({ t, q, onDone }: { t: ExamTest; q?: ExamTestQuestion; onDone: () => void }) {
  const [form, setForm] = useState<Form>(() => formOf(q));
  const save = useSaveExamTestQuestion(t.id);
  const add = useAddExamTestQuestion(t.id);
  const remove = useDeleteExamTestQuestion(t.id);
  const replace = useReplaceExamTestFigure(t.id);
  const taxonomy = useTaxonomy();
  const domains = taxonomy.data?.subjects[t.subject] ?? {};
  const set = <K extends keyof Form>(k: K, v: Form[K]) => setForm((f) => ({ ...f, [k]: v }));
  const mcq = form.type === 'mcq';
  const modules = Math.max(t.modules.length, 1, form.module);
  const pending = save.isPending || add.isPending || remove.isPending;
  const error = save.error ?? add.error ?? remove.error;
  const current = q && t.questions.find((x) => x.number === q.number);
  const resolve = (ref: string) => (q && (ref.startsWith('fig:') || ref.startsWith('r2:')) ? examTestFigure(t.id, q.number, ref.slice(ref.indexOf(':') + 1)) : null);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    const body = bodyOf(form);
    if (q) save.mutate({ n: q.number, body }, { onSuccess: onDone });
    else add.mutate({ ...body, number: form.number }, { onSuccess: onDone });
  };
  return (
    <form className="card stack tq" onSubmit={submit}>
      <div className="tq-head">
        <b>{q ? `Question ${q.number}` : 'A new question'}</b>
        {q && (
          <button
            type="button"
            className="btn secondary small"
            disabled={pending}
            onClick={() => window.confirm(`Take question ${q.number} out? The later ones move down.`) && remove.mutate(q.number, { onSuccess: onDone })}>
            <Trash2 size={13} aria-hidden /> Take it out
          </button>
        )}
      </div>
      <div className="grid-3">
        <div className="field">
          <label htmlFor="q-module">Module</label>
          <select id="q-module" className="select" value={form.module} onChange={(e) => set('module', Number(e.target.value))}>
            {Array.from({ length: modules }, (_, i) => (
              <option key={i} value={i + 1}>
                {i + 1}
                {t.modules[i] ? `: ${t.modules[i]!.title}` : ''}
              </option>
            ))}
          </select>
        </div>
        <div className="field">
          <span className="label" id="q-type">
            Answer
          </span>
          <div className="seg" role="radiogroup" aria-labelledby="q-type">
            <button type="button" role="radio" aria-checked={mcq} className={mcq ? 'on' : ''} onClick={() => set('type', 'mcq')}>
              Choices
            </button>
            <button type="button" role="radio" aria-checked={!mcq} className={!mcq ? 'on' : ''} onClick={() => set('type', 'grid_in')}>
              Written
            </button>
          </div>
        </div>
        {!q && (
          <div className="field">
            <label htmlFor="q-number">Number</label>
            <input
              id="q-number"
              className="input"
              type="number"
              min={0}
              max={t.questions.length + 1}
              value={form.number || ''}
              placeholder={`${t.questions.length + 1} (last)`}
              onChange={(e) => set('number', Number(e.target.value) || 0)}
            />
          </div>
        )}
      </div>
      {(t.subject === 'english' || form.passage) && (
        <div className="field">
          <label>Passage</label>
          <RichEditor label="Passage" value={form.passage} onChange={(v) => set('passage', v)} images={false} />
        </div>
      )}
      <div className="field">
        <label>Question</label>
        <RichEditor label="Question" value={form.stem} onChange={(v) => set('stem', v)} images={false} />
        {current && current.figures.length > 0 && (
          <span className="small muted">A figure stands on a line of its own as ![words](fig:name); its picture is chosen under Figures below.</span>
        )}
      </div>
      {mcq ? (
        <div className="field">
          <label>Choices (pick the right one)</label>
          {LETTERS.map((l) => (
            <div key={l} className="choice-edit">
              <label className="check" title="The right answer">
                <input type="radio" name={`correct-${q?.number ?? 'new'}`} checked={form.correct === l} onChange={() => set('correct', l)} /> {l}
              </label>
              <div className="field" style={{ flex: 1 }}>
                <RichEditor
                  compact
                  rich={false}
                  images={false}
                  label={`Choice ${l}`}
                  value={form.choices[l] ?? ''}
                  onChange={(v) => setForm((f) => ({ ...f, choices: { ...f.choices, [l]: v } }))}
                />
              </div>
            </div>
          ))}
        </div>
      ) : (
        <div className="field">
          <label htmlFor="q-accepted">Right answers (every form a student may write, separated by commas)</label>
          <input id="q-accepted" className="input" value={form.accepted} onChange={(e) => set('accepted', e.target.value)} placeholder="17/2, 8.5" />
        </div>
      )}
      <div className="field">
        <label>Explanation (in the key)</label>
        <RichEditor label="Explanation" value={form.explanation} onChange={(v) => set('explanation', v)} images={false} />
      </div>
      <div className="grid-3">
        <div className="field">
          <label htmlFor="q-domain">Domain</label>
          <input id="q-domain" className="input" list="q-domains" maxLength={120} value={form.domain} onChange={(e) => set('domain', e.target.value)} />
          <datalist id="q-domains">
            {Object.keys(domains).map((d) => (
              <option key={d} value={d} />
            ))}
          </datalist>
        </div>
        <div className="field">
          <label htmlFor="q-skill">Skill</label>
          <input id="q-skill" className="input" list="q-skills" maxLength={120} value={form.skill} onChange={(e) => set('skill', e.target.value)} />
          <datalist id="q-skills">
            {(domains[form.domain] ?? Object.values(domains).flat()).map((s) => (
              <option key={s} value={s} />
            ))}
          </datalist>
        </div>
        <div className="field">
          <label htmlFor="q-difficulty">Difficulty</label>
          <select id="q-difficulty" className="select" value={form.difficulty} onChange={(e) => set('difficulty', e.target.value as Form['difficulty'])}>
            <option value="">Not set</option>
            <option value="easy">Easy</option>
            <option value="medium">Medium</option>
            <option value="hard">Hard</option>
          </select>
        </div>
      </div>
      {q && current && current.figures.length > 0 && (
        <div className="field">
          <label>Figures</label>
          {current.figures.map((fig) => {
            const choice = form.figures.find((f) => f.name === fig.name) ?? { name: fig.name, alt: fig.alt, use: '' as const };
            const setChoice = (patch: Partial<FigureChoice>) =>
              setForm((f) => ({ ...f, figures: [...f.figures.filter((x) => x.name !== fig.name), { ...choice, ...patch }] }));
            const using = choice.use || (fig.key === fig.redrawn ? 'redrawn' : fig.key === fig.cut ? 'cut' : 'own');
            return (
              <div key={fig.name} className="tq-figure-edit">
                {/* k: the file shown, so a new picture is fetched, not the cached one */}
                <img src={`${examTestFigure(t.id, q.number, fig.name)}?k=${encodeURIComponent(fig.key)}`} alt={fig.alt} />
                <div className="stack" style={{ gap: 8 }}>
                  <div className="field">
                    <label htmlFor={`alt-${fig.name}`}>Words for the figure (read when it can’t be seen)</label>
                    <input id={`alt-${fig.name}`} className="input" maxLength={500} value={choice.alt} onChange={(e) => setChoice({ alt: e.target.value })} />
                  </div>
                  {(fig.cut || fig.redrawn) && (
                    <div className="toolbar">
                      {fig.redrawn && (
                        <label className="check">
                          <input type="radio" name={`use-${fig.name}`} checked={using === 'redrawn'} onChange={() => setChoice({ use: 'redrawn' })} /> Redrawn
                        </label>
                      )}
                      {fig.cut && (
                        <label className="check">
                          <input type="radio" name={`use-${fig.name}`} checked={using === 'cut'} onChange={() => setChoice({ use: 'cut' })} /> Cut from the page
                        </label>
                      )}
                      {using === 'own' && <span className="small muted">Your own picture</span>}
                    </div>
                  )}
                  {fig.note && <p className="small muted" style={{ margin: 0 }}>{fig.note}</p>}
                  <label className="small">
                    Put your own picture (PNG, JPEG or SVG):{' '}
                    <input
                      type="file"
                      accept="image/png,image/jpeg,image/svg+xml"
                      disabled={replace.isPending}
                      onChange={(e) => {
                        const file = e.target.files?.[0];
                        if (file) replace.mutate({ n: q.number, name: fig.name, file });
                        e.target.value = '';
                      }}
                    />
                  </label>
                </div>
              </div>
            );
          })}
          {replace.isError && <ErrorNotice error={replace.error} title="The picture wasn’t put in" />}
        </div>
      )}
      <details>
        <summary className="small muted">How it looks</summary>
        <div className="student">
          {form.passage && <RichText text={form.passage} className="passage" resolve={resolve} />}
          <RichText text={form.stem} resolve={resolve} />
          {mcq && (
            <ol className="choices">
              {LETTERS.filter((l) => form.choices[l]?.trim()).map((l) => (
                <li key={l} className={form.correct === l ? 'correct' : ''}>
                  <span className="letter">{l}</span>
                  <RichText text={form.choices[l]} resolve={resolve} displayStyle />
                </li>
              ))}
            </ol>
          )}
        </div>
      </details>
      {t.state === 'ready' && (
        <p className="small muted" style={{ margin: 0 }}>
          The test is approved: saving a change sends it back for review, to approve again once the PDFs are made.
        </p>
      )}
      {error && <ErrorNotice error={error} title={error instanceof ApiError && error.code === 'test_used' ? 'A sitting has this test' : 'Not saved'} />}
      <div className="toolbar">
        <button className="btn" type="submit" disabled={pending || !form.stem.trim()}>
          {save.isPending || add.isPending ? 'Saving…' : q ? 'Save and mark checked' : 'Add the question'}
        </button>
        <button className="btn secondary" type="button" onClick={onDone}>
          Cancel
        </button>
      </div>
    </form>
  );
}

export function MetaForm({ t, onDone }: { t: ExamTest; onDone: () => void }) {
  const save = useSaveExamTest(t.id);
  const [code, setCode] = useState(t.code);
  const [title, setTitle] = useState(t.title);
  const [subject, setSubject] = useState(t.subject);
  const [level, setLevel] = useState(t.level);
  const [kinds, setKinds] = useState<ExamKind[]>(t.kinds);
  const [modules, setModules] = useState<ExamTestModule[]>(t.modules);
  const [note, setNote] = useState(t.note);
  const setModule = (i: number, patch: Partial<ExamTestModule>) => setModules((ms) => ms.map((m, j) => (j === i ? { ...m, ...patch } : m)));
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate({ code, title, subject, level, kinds, modules, note }, { onSuccess: onDone });
  };
  return (
    <form className="card stack" onSubmit={submit}>
      <b>The test’s details</b>
      <div className="grid-3">
        <div className="field">
          <label htmlFor="m-code">Code</label>
          <input id="m-code" className="input" required pattern="[A-Za-z0-9][A-Za-z0-9_\-]{0,23}" value={code} onChange={(e) => setCode(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="m-title">Title</label>
          <input id="m-title" className="input" required maxLength={120} value={title} onChange={(e) => setTitle(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="m-subject">Subject</label>
          <select id="m-subject" className="select" value={subject} disabled={t.questions.length > 0} onChange={(e) => setSubject(e.target.value as typeof subject)}>
            <option value="english">{SUBJECT.english}</option>
            <option value="math">{SUBJECT.math}</option>
          </select>
        </div>
        <div className="field">
          <label htmlFor="m-level">Level</label>
          <input id="m-level" className="input" maxLength={40} value={level} onChange={(e) => setLevel(e.target.value)} placeholder="Foundation" />
        </div>
      </div>
      <fieldset className="field" style={{ border: 0, padding: 0, margin: 0 }}>
        <legend className="label">Suits (none: any exam)</legend>
        <div className="toolbar">
          {(Object.keys(KIND) as ExamKind[]).map((k) => (
            <label key={k} className="check">
              <input type="checkbox" checked={kinds.includes(k)} onChange={(e) => setKinds((ks) => (e.target.checked ? [...ks, k] : ks.filter((x) => x !== k)))} />{' '}
              {KIND[k]}
            </label>
          ))}
        </div>
      </fieldset>
      <div className="field">
        <span className="label">Modules (the booklet’s parts, each with its directions)</span>
        {modules.map((m, i) => (
          <div key={i} className="test-module-edit">
            <div className="toolbar">
              <b className="small">Module {i + 1}</b>
              <input className="input" aria-label={`Module ${i + 1} title`} maxLength={80} value={m.title} onChange={(e) => setModule(i, { title: e.target.value })} style={{ flex: 1 }} />
              <input
                className="input"
                type="number"
                min={0}
                max={300}
                aria-label={`Module ${i + 1} minutes`}
                value={m.minutes}
                onChange={(e) => setModule(i, { minutes: Number(e.target.value) || 0 })}
                style={{ width: 90 }}
              />
              <span className="small muted">minutes</span>
              {i === modules.length - 1 && (
                <button
                  type="button"
                  className="icon-btn"
                  aria-label={`Remove module ${i + 1}`}
                  title={t.questions.some((q) => q.module === i + 1) ? 'Its questions go to another module first' : undefined}
                  disabled={t.questions.some((q) => q.module === i + 1)}
                  onClick={() => setModules((ms) => ms.slice(0, -1))}>
                  <Trash2 size={14} />
                </button>
              )}
            </div>
            <textarea
              className="textarea"
              aria-label={`Module ${i + 1} directions`}
              rows={3}
              maxLength={4000}
              value={m.directions}
              placeholder="The directions printed at its start"
              onChange={(e) => setModule(i, { directions: e.target.value })}
            />
          </div>
        ))}
        {modules.length < 9 && (
          <div>
            <button type="button" className="btn secondary small" onClick={() => setModules((ms) => [...ms, { title: `Module ${ms.length + 1}`, minutes: 0, directions: '' }])}>
              <Plus size={13} aria-hidden /> Add a module
            </button>
          </div>
        )}
      </div>
      <div className="field">
        <label htmlFor="m-note">Note for the examiners</label>
        <textarea id="m-note" className="textarea" rows={2} maxLength={2000} value={note} onChange={(e) => setNote(e.target.value)} />
      </div>
      {save.isError && <ErrorNotice error={save.error} title="Not saved" />}
      <div className="toolbar">
        <button className="btn" type="submit" disabled={save.isPending}>
          {save.isPending ? 'Saving…' : 'Save'}
        </button>
        <button className="btn secondary" type="button" onClick={onDone}>
          Cancel
        </button>
        <span className="small muted">The booklet and the key are made again; an approved test stays approved.</span>
      </div>
    </form>
  );
}
