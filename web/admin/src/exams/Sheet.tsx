import { ChevronDown, ChevronLeft, ChevronRight, CircleCheck, History, MessageSquareWarning, PencilLine, Search } from 'lucide-react';
import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react';
import { useSearchParams } from 'react-router';

import { useCheckTyped, useCorrectPaper, useKeepResult, useSavePapers, type ExamChange, type ExamKeyItem, type ExamSeatStatus, type ExamSessionDetail, type PaperInput } from '../api/hooks';
import { ErrorNotice, Notice } from '../components/ui';
import { clock, dateTime } from '../lib/dates';
import { useNow } from '../lib/now';
import { keyText, markOf, type Mark } from './grade';
import { STATUS } from './common';
import { ago } from './ToDo';

// The answer sheet (spec 35.3, D59): the examiners type a sitting's papers
// here once it is over. A paper at a time, as they come off the pile: its
// answers into numbered cells by module (a letter moves on by itself),
// right and wrong shown from the key as a preview (the API grades on save),
// then its status: checked, absent, late, or annulled with a reason.
// Typed papers wait in this tab until saved (sessionStorage), and the
// browser asks before the tab closes with any unsaved. Ctrl+Enter saves the
// paper as checked and opens the next one not checked. Once published, a
// paper is corrected with a reason, which the student is told and which
// answers its open re-check; a re-check is also answered here by keeping
// the result.

type Seat = ExamSessionDetail['seats'][number];
type Draft = { answers: Record<string, string>; status: ExamSeatStatus; reason: string };
type Drafts = Record<number, Draft>;
type Filter = 'all' | 'todo' | 'done';

const ANSWER_MAX = 12;
const REASON_MAX = 300;
const RESPONSE_MAX = 1000;
const TYPING: ExamSeatStatus[] = ['pending', 'checked', 'absent', 'late', 'annulled'];
const FIXING: ExamSeatStatus[] = ['checked', 'absent', 'late', 'annulled'];
const PICK_LABEL: Record<ExamSeatStatus, string> = { pending: 'Not checked', checked: 'Checked', absent: 'Absent', late: 'Late', annulled: 'Annulled' };

const draftOf = (s: Seat): Draft => ({ answers: s.answers, status: s.status, reason: s.reason });
const filled = (a: Record<string, string>) => Object.keys(a).filter((k) => a[k]?.trim());
const sameAnswers = (a: Record<string, string>, b: Record<string, string>) => {
  const ka = filled(a);
  return ka.length === filled(b).length && ka.every((k) => a[k] === b[k]);
};
/** The same paper: a reason counts only on an annulled one. */
const same = (a: Draft, b: Draft) => a.status === b.status && (a.status !== 'annulled' || a.reason.trim() === b.reason.trim()) && sameAnswers(a.answers, b.answers);
const fullName = (s: Seat) => `${s.student.last_name} ${s.student.first_name}`;
/** Statuses whose papers have answers on them. */
const answered = (status: ExamSeatStatus) => status === 'pending' || status === 'checked' || status === 'annulled';
const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform);

function useDrafts(id: string): [Drafts, (fn: (d: Drafts) => Drafts) => void] {
  const key = `mb.admin.examSheet.${id}`;
  const [drafts, setDrafts] = useState<Drafts>(() => {
    try {
      return JSON.parse(sessionStorage.getItem(key) ?? '{}') as Drafts;
    } catch {
      return {};
    }
  });
  useEffect(() => {
    try {
      if (Object.keys(drafts).length) sessionStorage.setItem(key, JSON.stringify(drafts));
      else sessionStorage.removeItem(key);
    } catch {
      // Not kept past this page.
    }
  }, [key, drafts]);
  return [drafts, setDrafts];
}

export function AnswerSheet({ s, editable }: { s: ExamSessionDetail; editable: boolean }) {
  const [params, setParams] = useSearchParams();
  const [drafts, setDrafts] = useDrafts(s.id);
  const save = useSavePapers(s.id);
  const checkTyped = useCheckTyped(s.id);
  const seats = s.seats;
  const published = !!s.published_at;
  const wanted = Number(params.get('seat'));
  const [current, setCurrent] = useState<number | null>(() =>
    seats.some((x) => x.id === wanted) ? wanted : ((published ? seats.find((x) => x.appeal?.status === 'open') : seats.find((x) => x.status === 'pending')) ?? seats[0])?.id ?? null,
  );
  // On a laptop the cursor starts in the paper's first empty cell (a phone's keyboard waits for a tap).
  const [focusFirst, setFocusFirst] = useState(() => (s.open && editable && window.innerWidth >= 1024 ? 1 : 0));
  const [listOpen, setListOpen] = useState(false);
  const editor = useRef<HTMLDivElement>(null);

  const paperOf = (x: Seat): Draft => drafts[x.id] ?? draftOf(x);
  const dirty = seats.filter((x) => drafts[x.id] && !same(drafts[x.id]!, draftOf(x)));
  const typedPending = seats.filter((x) => x.status === 'pending' && x.entered).length;
  const seat = seats.find((x) => x.id === current) ?? null;
  const index = seat ? seats.indexOf(seat) : -1;

  // Unsaved papers: the browser asks before the tab is closed or reloaded.
  useEffect(() => {
    if (!dirty.length) return;
    const ask = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener('beforeunload', ask);
    return () => window.removeEventListener('beforeunload', ask);
  }, [dirty.length]);

  const pick = (id: number, focus = false) => {
    setCurrent(id);
    setListOpen(false);
    if (params.get('seat')) setParams({}, { replace: true });
    if (focus) setFocusFirst((n) => n + 1);
    if (window.innerWidth < 1024) editor.current?.scrollIntoView({ behavior: 'smooth', block: 'start' });
  };
  const change = (id: number, d: Draft) =>
    setDrafts((all) => {
      const x = seats.find((y) => y.id === id);
      const next = { ...all };
      if (x && same(d, draftOf(x))) delete next[id];
      else next[id] = d;
      return next;
    });
  const send = (list: Drafts, then?: () => void) => {
    const ids = Object.keys(list).map(Number);
    if (!ids.length) return then?.();
    const body: PaperInput[] = ids.map((id) => ({ id, answers: list[id]!.answers, status: list[id]!.status, reason: list[id]!.status === 'annulled' ? list[id]!.reason.trim() : '' }));
    save.mutate(body, {
      onSuccess: () => {
        setDrafts((all) => Object.fromEntries(Object.entries(all).filter(([k]) => !ids.includes(Number(k)))));
        then?.();
      },
    });
  };
  const pending = Object.fromEntries(dirty.map((x) => [x.id, drafts[x.id]!]));
  const blocked = dirty.find((x) => drafts[x.id]!.status === 'annulled' && !drafts[x.id]!.reason.trim());
  const nextUnchecked = (after: number) => seats.slice(after + 1).concat(seats.slice(0, after + 1)).find((x, i) => i < seats.length - 1 && paperOf(x).status === 'pending');

  const done = () => {
    if (!seat) return;
    const d = paperOf(seat);
    const mine = d.status === 'pending' ? { ...d, status: 'checked' as const } : d;
    const list = { ...pending };
    if (!same(mine, draftOf(seat))) list[seat.id] = mine;
    if (Object.values(list).some((x) => x.status === 'annulled' && !x.reason.trim())) return;
    const next = nextUnchecked(index);
    const go = () => send(list, () => next && pick(next.id, true));
    if (d.status === 'pending' && filled(d.answers).length === 0) {
      if (window.confirm('Nothing is typed on this paper. Mark it checked with every question skipped?')) go();
    } else go();
  };

  if (seats.length === 0) return null;
  const canType = s.open && editable;

  return (
    <section className="sheet" aria-label="Answer sheet">
      <div className="sheet-head">
        <h2>Answer sheet</h2>
        <SheetCounts s={s} />
        {canType && typedPending > 0 && (
          <button
            className="btn secondary small"
            disabled={checkTyped.isPending || dirty.length > 0}
            title={dirty.length > 0 ? 'Save the typed papers first' : undefined}
            onClick={() => window.confirm(`Mark ${typedPending} typed ${typedPending === 1 ? 'paper' : 'papers'} checked? Each saved paper whose answers are typed and that isn’t checked yet becomes checked: look over each against its paper first.`) && checkTyped.mutate()}>
            <CircleCheck size={15} aria-hidden /> Mark typed papers checked
          </button>
        )}
      </div>
      {checkTyped.isError && <ErrorNotice error={checkTyped.error} title="Not marked" />}
      <div className="sheet-body">
        <PaperList seats={seats} s={s} current={current} paperOf={paperOf} dirty={dirty} onPick={pick} open={listOpen} onToggle={() => setListOpen((v) => !v)} />
        <div ref={editor} className="sheet-editor-wrap">
          {seat ? (
            <Editor
              key={seat.id}
              s={s}
              seat={seat}
              draft={paperOf(seat)}
              unsaved={!!drafts[seat.id] && dirty.includes(seat)}
              canType={canType}
              editable={editable}
              onChange={(d) => change(seat.id, d)}
              focusFirst={focusFirst}
              index={index}
              count={seats.length}
              onStep={(by) => {
                const x = seats[index + by];
                if (x) pick(x.id, true);
              }}
              busy={save.isPending}
              error={save.isError ? save.error : blocked ? new Error(`${blocked.student.first_name} ${blocked.student.last_name}: write why the paper is annulled.`) : null}
              canSave={dirty.length > 0 && !blocked}
              dirtyCount={dirty.length}
              onSave={() => send(pending)}
              onDone={done}
            />
          ) : (
            <div className="card muted">Choose a paper.</div>
          )}
        </div>
      </div>
    </section>
  );
}

function SheetCounts({ s }: { s: ExamSessionDetail }) {
  const c = s.counts;
  const notTyped = c.pending - c.entered;
  const parts: [string, number, string][] = [
    ['checked', c.checked, 'success'],
    ['typed, not checked', c.entered, 'accent'],
    ['not typed', notTyped, 'warning'],
    ['absent or late', c.absent + c.late, 'plain'],
    ['annulled', c.annulled, 'danger'],
  ];
  return (
    <div className="sheet-counts small">
      <span className="tabular">
        <b>{c.seats}</b> papers:
      </span>
      {parts
        .filter(([, n]) => n > 0)
        .map(([label, n, tone]) => (
          <span key={label} className={`chip ${tone}`}>
            <span className="tabular">{n}</span> {label}
          </span>
        ))}
    </div>
  );
}

function PaperList(p: { seats: Seat[]; s: ExamSessionDetail; current: number | null; paperOf: (x: Seat) => Draft; dirty: Seat[]; onPick: (id: number, focus?: boolean) => void; open: boolean; onToggle: () => void }) {
  const { seats, s, current, paperOf, dirty } = p;
  const [find, setFind] = useState('');
  const [filter, setFilter] = useState<Filter>('all');
  const groups = new Set(seats.map((x) => x.group.id)).size;
  const todo = (x: Seat) => paperOf(x).status === 'pending' || x.appeal?.status === 'open';
  const counts = { all: seats.length, todo: seats.filter(todo).length, done: seats.filter((x) => !todo(x)).length };
  const q = find.trim().toLowerCase();
  const shown = seats.filter((x) => (filter === 'all' || (filter === 'todo') === todo(x)) && (!q || `${fullName(x)} ${x.group.name}`.toLowerCase().includes(q)));
  const right = (x: Seat) => {
    const d = paperOf(x);
    if (!s.key.length || !answered(d.status)) return null;
    if (!x.entered && d.status !== 'checked' && filled(d.answers).length === 0) return null;
    return s.key.filter((k) => markOf(k, d.answers[String(k.number)]) === 'right').length;
  };
  return (
    <div className="sheet-list card">
      <button type="button" className="sheet-list-toggle" onClick={p.onToggle} aria-expanded={p.open}>
        <b>
          Papers <span className="faint tabular">{seats.length}</span>
        </b>
        <span className="toolbar">
          {dirty.length > 0 && <span className="chip warning">{dirty.length} not saved</span>}
          <ChevronDown size={17} className="sheet-list-chevron" aria-hidden />
        </span>
      </button>
      <div className={`sheet-list-body${p.open ? ' open' : ''}`}>
        <div className="seg sheet-filter" role="tablist" aria-label="Show">
          {(
            [
              ['all', 'All'],
              ['todo', s.published_at ? 'Re-checks' : 'To check'],
              ['done', 'Done'],
            ] as const
          ).map(([f, label]) => (
            <button key={f} type="button" role="tab" aria-selected={filter === f} className={filter === f ? 'on' : ''} onClick={() => setFilter(f)}>
              {label}
              <span className="count">{counts[f]}</span>
            </button>
          ))}
        </div>
        {seats.length > 10 && (
          <label className="sheet-find">
            <Search size={15} aria-hidden />
            <input value={find} onChange={(e) => setFind(e.target.value)} placeholder="Find a student" aria-label="Find a student" />
          </label>
        )}
        <ul className="sheet-items">
          {shown.length === 0 && <li className="small faint sheet-none">No paper here.</li>}
          {shown.map((x) => {
            const d = paperOf(x);
            const r = right(x);
            const on = x.id === current;
            const unsaved = dirty.includes(x);
            const tone = STATUS[d.status].tone;
            return (
              <li key={x.id}>
                <button type="button" onClick={() => p.onPick(x.id, true)} aria-current={on ? 'true' : undefined} className={`sheet-item${on ? ' on' : ''}`}>
                  <span className="sheet-item-name">
                    <span>
                      {fullName(x)}
                      {unsaved && <span className="dot-unsaved" aria-label="not saved" />}
                    </span>
                    {groups > 1 && <span className="small faint">{x.group.name}</span>}
                  </span>
                  {r != null && (
                    <span className="small muted tabular">
                      {r}/{s.key.length}
                    </span>
                  )}
                  {/* An open re-check stands in for the status: a published paper is done otherwise. */}
                  {x.appeal?.status === 'open' ? (
                    <span className="chip warning">Re-check</span>
                  ) : (
                    <span className={`chip ${tone}`}>{d.status === 'pending' && (x.entered || filled(d.answers).length > 0) ? 'Typed' : STATUS[d.status].label}</span>
                  )}
                </button>
              </li>
            );
          })}
        </ul>
      </div>
    </div>
  );
}

type EditorProps = {
  s: ExamSessionDetail;
  seat: Seat;
  draft: Draft;
  unsaved: boolean;
  canType: boolean;
  editable: boolean;
  onChange: (d: Draft) => void;
  focusFirst: number;
  index: number;
  count: number;
  onStep: (by: number) => void;
  busy: boolean;
  error: unknown;
  canSave: boolean;
  dirtyCount: number;
  onSave: () => void;
  onDone: () => void;
};

function Editor(p: EditorProps) {
  const { s, seat } = p;
  const published = !!s.published_at;
  const [fixing, setFixing] = useState<Draft | null>(null);
  const correct = useCorrectPaper(s.id);
  // Typing before publication edits the draft; after it, only a correction does.
  const d = published ? (fixing ?? draftOf(seat)) : p.draft;
  const typing = published ? fixing != null : p.canType;
  const set = (patch: Partial<Draft>) => (published ? setFixing({ ...d, ...patch }) : p.onChange({ ...d, ...patch }));
  const marks = s.key.map((k) => markOf(k, d.answers[String(k.number)]));
  const right = marks.filter((m) => m === 'right').length;
  const changes = s.changes.filter((c) => c.seat_id === seat.id);
  const showGrid = answered(d.status) && s.key.length > 0;
  const missingReason = d.status === 'annulled' && !d.reason.trim();
  const fixReason = fixing ? (d.status === 'annulled' ? d.reason : fixing.reason) : '';

  const onKey = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === 'Enter' && (e.ctrlKey || e.metaKey) && !published && p.canType) {
      e.preventDefault();
      if (!p.busy && !missingReason) p.onDone();
    } else if (e.altKey && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
      e.preventDefault();
      p.onStep(e.key === 'ArrowDown' ? 1 : -1);
    }
  };

  return (
    <div className="card sheet-editor" onKeyDown={onKey}>
      <div className="sheet-editor-head">
        <div>
          <h3>{fullName(seat)}</h3>
          <div className="small muted">
            {seat.group.name}
            {seat.checked_by ? `. Checked by ${seat.checked_by}, ${dateTime(seat.checked_at!)}` : seat.entered_by ? `. Typed by ${seat.entered_by}` : ''}
          </div>
        </div>
        <div className="toolbar">
          <span className="small faint tabular">
            {p.index + 1} of {p.count}
          </span>
          <button type="button" className="icon-btn" onClick={() => p.onStep(-1)} disabled={p.index === 0} aria-label="Previous paper" title="Previous paper (Alt+↑)">
            <ChevronLeft size={17} />
          </button>
          <button type="button" className="icon-btn" onClick={() => p.onStep(1)} disabled={p.index === p.count - 1} aria-label="Next paper" title="Next paper (Alt+↓)">
            <ChevronRight size={17} />
          </button>
        </div>
      </div>

      {seat.appeal && <AppealBox seat={seat} editable={p.editable} />}

      <fieldset className="sheet-status">
        <legend className="small faint">Paper</legend>
        {typing ? (
          <div role="radiogroup" aria-label="The paper’s status" className="status-pick">
            {(published ? FIXING : TYPING).map((st) => (
              <button key={st} type="button" role="radio" aria-checked={d.status === st} className={`${d.status === st ? 'on' : ''} ${st}`} onClick={() => set({ status: st })}>
                {PICK_LABEL[st]}
              </button>
            ))}
          </div>
        ) : (
          <span className={`chip ${STATUS[d.status].tone}`}>{STATUS[d.status].label}</span>
        )}
        {d.status === 'annulled' &&
          (typing ? (
            <div className="field" style={{ marginTop: 10 }}>
              <label htmlFor="annul-reason">Why is it annulled? The student reads this.</label>
              <input id="annul-reason" className="input" value={d.reason} maxLength={REASON_MAX} onChange={(e) => set({ reason: e.target.value })} placeholder="Used a phone during the exam" aria-invalid={missingReason} />
            </div>
          ) : (
            d.reason && <p className="small muted" style={{ margin: '6px 0 0' }}>{d.reason}</p>
          ))}
        {(d.status === 'absent' || d.status === 'late') && (
          <p className="small muted" style={{ margin: '8px 0 0' }}>
            An {d.status} paper has no result, and the student’s term grade is left as it was. A retake is for them.
          </p>
        )}
      </fieldset>

      {showGrid && (
        <div>
          <div className="sheet-score">
            <span className="small faint">Answers</span>
            <span>
              <b className="tabular">{right}</b> <span className="muted">of {s.key.length} right</span>
            </span>
          </div>
          <AnswerGrid keyItems={s.key} answers={d.answers} marks={marks} editable={typing} focusFirst={p.focusFirst} onAnswer={(n, v) => set({ answers: { ...d.answers, [n]: v } })} />
          {typing && (
            <p className="small faint sheet-hint">
              Type a letter and it moves on; arrows and Enter move between questions, Backspace clears.{' '}
              <span className="sheet-keys">
                <kbd>{isMac ? '⌘' : 'Ctrl'}</kbd>+<kbd>Enter</kbd> saves the paper as checked and opens the next; <kbd>Alt</kbd>+<kbd>↑</kbd> <kbd>↓</kbd> turn the papers.{' '}
              </span>
              Right and wrong are a preview: the paper is graded when it’s saved.
            </p>
          )}
        </div>
      )}

      {published ? (
        fixing ? (
          <form
            className="sheet-actions stack"
            style={{ gap: 10 }}
            onSubmit={(e) => {
              e.preventDefault();
              if (!fixReason.trim() || d.status === 'pending') return;
              correct.mutate({ seat: seat.id, answers: d.answers, status: d.status as Exclude<ExamSeatStatus, 'pending'>, reason: fixReason.trim() }, { onSuccess: () => setFixing(null) });
            }}>
            <p className="small muted" style={{ margin: 0 }}>
              The student is told of the correction and its reason, and their term grade follows.{seat.appeal?.status === 'open' ? ' It answers their re-check.' : ''}
            </p>
            {d.status !== 'annulled' && (
              <div className="field">
                <label htmlFor="fix-reason">Why the correction?</label>
                <input id="fix-reason" className="input" value={fixing.reason} maxLength={REASON_MAX} onChange={(e) => setFixing({ ...fixing, reason: e.target.value })} placeholder="Question 14 was typed wrongly: the paper says C" />
              </div>
            )}
            {correct.isError && <ErrorNotice error={correct.error} title="Not corrected" />}
            <div className="toolbar" style={{ justifyContent: 'flex-end' }}>
              <button type="button" className="btn secondary" onClick={() => setFixing(null)}>
                Cancel
              </button>
              <button type="submit" className="btn" disabled={!fixReason.trim() || correct.isPending || same(fixing, draftOf(seat))}>
                {correct.isPending ? 'Saving…' : 'Save the correction'}
              </button>
            </div>
          </form>
        ) : (
          p.editable && (
            <div className="sheet-actions toolbar" style={{ justifyContent: 'flex-end' }}>
              <button type="button" className="btn secondary" onClick={() => setFixing({ ...draftOf(seat), reason: seat.status === 'annulled' ? seat.reason : '' })}>
                <PencilLine size={15} aria-hidden /> Correct this paper
              </button>
            </div>
          )
        )
      ) : (
        p.canType && (
          <div className="sheet-actions stack" style={{ gap: 10 }}>
            {p.error != null && <ErrorNotice error={p.error} title="Not saved" />}
            <div className="toolbar" style={{ justifyContent: 'flex-end' }}>
              {p.unsaved && <span className="small sheet-unsaved">Not saved yet</span>}
              <button type="button" className="btn secondary" onClick={p.onSave} disabled={!p.canSave || p.busy}>
                {p.dirtyCount > 1 ? `Save ${p.dirtyCount} papers` : 'Save'}
              </button>
              <button type="button" className="btn" onClick={p.onDone} disabled={p.busy || missingReason}>
                {p.busy ? 'Saving…' : d.status === 'pending' ? 'Checked, next paper' : 'Save, next paper'}
              </button>
            </div>
          </div>
        )
      )}

      {changes.length > 0 && <Journal changes={changes} />}
    </div>
  );
}

function AppealBox({ seat, editable }: { seat: Seat; editable: boolean }) {
  const now = useNow();
  const keep = useKeepResult();
  const [answer, setAnswer] = useState('');
  const a = seat.appeal!;
  const open = a.status === 'open';
  return (
    <div className={`appeal-box${open ? ' open' : ''}`}>
      <div className="appeal-head">
        <MessageSquareWarning size={17} aria-hidden />
        <b>{open ? 'Re-check asked' : a.status === 'accepted' ? 'Re-check answered: corrected' : 'Re-check answered: the result stays'}</b>
        <span className="small faint">
          {ago(a.created_at, now)}, {clock(a.created_at)}
        </span>
      </div>
      <blockquote className="todo-quote">{a.reason}</blockquote>
      {!open && a.response && (
        <p className="small" style={{ margin: 0 }}>
          <span className="muted">Answer{a.resolved_by ? ` from ${a.resolved_by}` : ''}:</span> {a.response}
        </p>
      )}
      {open && editable && (
        <form
          className="stack"
          style={{ gap: 8 }}
          onSubmit={(e) => {
            e.preventDefault();
            if (answer.trim()) keep.mutate({ id: a.id, response: answer.trim() }, { onSuccess: () => setAnswer('') });
          }}>
          <div className="field">
            <label htmlFor={`keep-${a.id}`}>If the result stays, tell the student why</label>
            <textarea id={`keep-${a.id}`} className="input" rows={2} maxLength={RESPONSE_MAX} value={answer} onChange={(e) => setAnswer(e.target.value)} placeholder="Question 2 is B on your paper, and the key says C." />
          </div>
          {keep.isError && <ErrorNotice error={keep.error} title="Not answered" />}
          <div className="toolbar">
            <button type="submit" className="btn small" disabled={!answer.trim() || keep.isPending}>
              {keep.isPending ? 'Sending…' : 'Keep the result'}
            </button>
            <span className="small muted">or correct the paper below: its reason answers the re-check.</span>
          </div>
        </form>
      )}
    </div>
  );
}

function AnswerGrid({ keyItems, answers, marks, editable, focusFirst, onAnswer }: { keyItems: ExamKeyItem[]; answers: Record<string, string>; marks: Mark[]; editable: boolean; focusFirst: number; onAnswer: (n: string, v: string) => void }) {
  const cells = useRef<(HTMLInputElement | null)[]>([]);
  const go = (i: number) => {
    const el = cells.current[Math.max(0, Math.min(keyItems.length - 1, i))];
    el?.focus();
    el?.select();
  };
  // A paper picked from the list: the cursor waits in its first empty cell.
  useEffect(() => {
    if (!focusFirst || !editable) return;
    const empty = keyItems.findIndex((k) => !answers[String(k.number)]);
    go(empty < 0 ? 0 : empty);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focusFirst]);
  const onKey = (e: KeyboardEvent<HTMLInputElement>, i: number, k: ExamKeyItem) => {
    const n = String(k.number);
    const value = answers[n] ?? '';
    if (e.ctrlKey || e.metaKey || e.altKey) return; // the editor's shortcuts
    if (e.key === 'ArrowRight' || (e.key === 'Enter' && !e.shiftKey)) {
      e.preventDefault();
      go(i + 1);
    } else if (e.key === 'ArrowLeft' || (e.key === 'Enter' && e.shiftKey)) {
      e.preventDefault();
      go(i - 1);
    } else if (k.type === 'mcq') {
      if (/^[a-d]$/i.test(e.key)) {
        e.preventDefault();
        onAnswer(n, e.key.toUpperCase());
        go(i + 1);
      } else if (e.key === 'Backspace' || e.key === 'Delete' || e.key === ' ') {
        e.preventDefault();
        if (value) onAnswer(n, '');
        else if (e.key === 'Backspace') go(i - 1);
      } else if (e.key.length === 1) {
        e.preventDefault(); // only A to D on a multiple-choice question
      }
    } else if (e.key === 'Backspace' && !value) {
      e.preventDefault();
      go(i - 1);
    }
  };
  const modules = [...new Set(keyItems.map((k) => k.module))];
  return (
    <div className="cells-wrap">
      {modules.map((m) => (
        <div key={m} className="cells-module">
          {modules.length > 1 && <div className="small faint cells-label">Module {m}</div>}
          <ol className="cells">
            {keyItems.map((k, i) => {
              if (k.module !== m) return null;
              const n = String(k.number);
              const value = answers[n] ?? '';
              const mark = marks[i];
              return (
                <li key={n} className={`cell ${mark ?? ''}${k.type === 'grid_in' ? ' grid-in' : ''}`}>
                  <label htmlFor={`q-${n}`}>
                    {n}
                    {k.type === 'grid_in' && <span> grid-in</span>}
                  </label>
                  {editable ? (
                    <input
                      id={`q-${n}`}
                      ref={(el) => {
                        cells.current[i] = el;
                      }}
                      value={value}
                      onKeyDown={(e) => onKey(e, i, k)}
                      onChange={(e) => {
                        // Phones' keyboards send no key names: take what was typed.
                        const v = e.target.value;
                        if (k.type === 'mcq') {
                          const letter = v.slice(-1).toUpperCase();
                          if (/^[A-D]$/.test(letter)) {
                            onAnswer(n, letter);
                            go(i + 1);
                          } else if (!v) onAnswer(n, '');
                        } else onAnswer(n, v.slice(0, ANSWER_MAX));
                      }}
                      onFocus={(e) => e.target.select()}
                      maxLength={k.type === 'mcq' ? 2 : ANSWER_MAX}
                      autoComplete="off"
                      autoCorrect="off"
                      autoCapitalize="characters"
                      spellCheck={false}
                      aria-label={`Question ${n}, ${mark}`}
                    />
                  ) : (
                    <span className="cell-value" aria-label={`Question ${n}: ${value || 'blank'}, ${mark}`}>
                      {value || <span className="faint">–</span>}
                    </span>
                  )}
                  {mark === 'wrong' && <span className="cell-key">{keyText(k)}</span>}
                </li>
              );
            })}
          </ol>
        </div>
      ))}
    </div>
  );
}

const fieldText = (c: ExamChange) => (c.field === 'status' ? 'Paper' : `Question ${c.field}`);
const valueText = (c: ExamChange, v: string) => (c.field === 'status' ? (PICK_LABEL[v as ExamSeatStatus] ?? v) : v || 'blank');

function Journal({ changes }: { changes: ExamChange[] }) {
  const [open, setOpen] = useState(false);
  const list = useMemo(() => [...changes].sort((a, b) => b.at.localeCompare(a.at)), [changes]);
  return (
    <div className="journal">
      <button type="button" className="btn link" onClick={() => setOpen((v) => !v)} aria-expanded={open}>
        <History size={15} aria-hidden /> Changes <span className="faint tabular">{list.length}</span>
      </button>
      {open && (
        <ul>
          {list.map((c, i) => (
            <li key={i} className="small">
              <b>{fieldText(c)}</b>: {valueText(c, c.old)} to {valueText(c, c.new)}
              <span className="faint">
                , {c.by}, {dateTime(c.at)}
              </span>
              {c.reason && <div>{c.reason}</div>}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

/** Before the sitting is over: a word on when the sheet opens. */
export function SheetOpens({ s }: { s: ExamSessionDetail }) {
  return (
    <Notice tone="info" title={`The answer sheet opens at ${clock(s.ends_at)}, when the sitting is over`}>
      Then type each paper’s answers here and check it. {s.questions} questions a paper.
    </Notice>
  );
}
