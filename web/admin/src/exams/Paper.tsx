import '@fontsource-variable/caveat';
import 'mathlive/fonts.css';

import { MathfieldElement } from 'mathlive';
import { useEffect, useId, useRef, type CSSProperties, type KeyboardEvent, type Ref } from 'react';

import type { ExamKeyItem, ExamSeatStatus, ExamSessionDetail } from '../api/hooks';
import { ShieldMark } from '../components/brand/Logo';
import { t, tn } from '../i18n';
import { formatDay, schoolDayOf } from '../lib/dates';
import { keyText, type Mark } from './grade';
import { latexToPlain, plainToLatex } from './mathAnswer';
import { KIND, SUBJECT } from './common';

// The answer sheet as the paper looks (spec 35.3, D59): the sitting's test
// drawn as a printed sheet, its modules and numbered questions, a bubble a
// letter. A chosen letter is inked in, as with a pen (the strokes are masks
// cut from scans: sheet-ink.webp, sheet-pen.webp, made with Higgsfield); a
// grid-in is a math field that writes like Desmos (/ a fraction, sqrt a
// root, ^ a power) and keeps plain text, which is what the API grades
// (mathAnswer.ts). The preview of right and wrong is the examiner's pen:
// a tick, or a cross with the key's answer ringed. Absent, late and annulled
// papers are stamped, and a checked one carries the checker's stamp.

// MathLive's fonts come bundled with the page (fonts.css above); no sounds.
MathfieldElement.fontsDirectory = null;
MathfieldElement.soundsDirectory = null;

const LETTERS = ['A', 'B', 'C', 'D'] as const;
const ANSWER_MAX = 12; // what the API keeps of a typed answer (exams.answerMax)

/** "12 Oct 2026", the school's day of a moment. */
const dayText = (iso: string) => formatDay(schoolDayOf(iso), { month: 'short', year: true });

type Props = {
  s: ExamSessionDetail;
  name: string;
  group: string;
  status: ExamSeatStatus;
  reason: string;
  answers: Record<string, string>;
  marks: Mark[];
  editable: boolean;
  focusFirst: number;
  checkedBy: string | null;
  checkedAt: string | null;
  onAnswer: (n: string, v: string) => void;
};

/** Where a paper's question sits: a stroke of ink and pen for each. */
const inkOf = (n: number): CSSProperties => {
  const v = (n * 7 + 3) % 12;
  return { '--ix': v % 4, '--iy': Math.floor(v / 4), '--px': (n * 5) % 4 } as CSSProperties;
};

export function Paper(p: Props) {
  const { s, status, answers, marks, editable } = p;
  const rows = useRef<(HTMLElement | null)[]>([]);
  const rough = useId().replace(/:/g, '');
  const keyItems = s.key;
  const blank = status === 'absent' || status === 'late';
  const typed = Object.values(answers).some((v) => v.trim());
  const right = marks.filter((m) => m === 'right').length;
  const showMarks = !blank && keyItems.length > 0;
  const showScore = showMarks && (typed || status === 'checked');
  const canType = editable && !blank;

  const go = (i: number) => {
    const el = rows.current[Math.max(0, Math.min(keyItems.length - 1, i))];
    if (!el) return;
    el.focus();
    if (el instanceof MathfieldElement) {
      // MathLive hands the browser's focus over a moment later: hand it over
      // now, or keys typed meanwhile land on the question before.
      el.shadowRoot?.querySelector<HTMLElement>('[part="keyboard-sink"]')?.focus();
      el.select();
    }
  };
  // A paper picked from the list: the cursor waits at its first empty question.
  useEffect(() => {
    if (!p.focusFirst || !canType) return;
    const empty = keyItems.findIndex((k) => !answers[String(k.number)]);
    go(empty < 0 ? 0 : empty);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [p.focusFirst]);

  const modules = [...new Set(keyItems.map((k) => k.module))];
  return (
    <div className={`paper paper-${status}`} style={{ '--rough': `url(#${rough})` } as CSSProperties}>
      <svg className="paper-defs" width="0" height="0" aria-hidden>
        <filter id={rough}>
          <feTurbulence type="fractalNoise" baseFrequency="0.85" numOctaves="2" seed="7" result="noise" />
          <feColorMatrix in="noise" type="matrix" values="0 0 0 0 0  0 0 0 0 0  0 0 0 0 0  0 0 0 -2.4 1.75" result="holes" />
          <feComposite in="SourceGraphic" in2="holes" operator="in" />
        </filter>
      </svg>

      <header className="paper-head">
        <div className="paper-brand">
          <ShieldMark size={34} />
          <span>
            {/* i18n-ignore: the brand */}
            <b>SAT MAKON</b>
            <span>{t('Answer sheet')}</span>
          </span>
        </div>
        <div className="paper-title">
          <b>{t(SUBJECT[s.subject])}</b>
          <span>
            {t(KIND[s.exam.kind])}, {s.exam.academic_year}
            {s.retake ? `, ${t('retake')}` : ''}
          </span>
        </div>
        {showScore && (
          <div className="paper-score" style={inkOf(right + 1)} aria-label={t('{n} of {total} right', { n: right, total: keyItems.length })}>
            <span>{right}</span>
            <small>/{keyItems.length}</small>
          </div>
        )}
      </header>

      <dl className="paper-fields">
        <div className="paper-field-name">
          <dt>{t('Name')}</dt>
          <dd className="hand">{p.name}</dd>
        </div>
        <div>
          <dt>{t('Group')}</dt>
          <dd>{p.group}</dd>
        </div>
        <div>
          <dt>{t('Test')}</dt>
          <dd>{s.test_code}</dd>
        </div>
        <div>
          <dt>{t('Date')}</dt>
          <dd>{dayText(s.starts_at)}</dd>
        </div>
      </dl>

      <div className="paper-body" inert={blank}>
        {modules.map((m) => {
          const items = keyItems.map((k, i) => ({ k, i })).filter((x) => x.k.module === m);
          const first = items[0]?.k.number;
          const last = items[items.length - 1]?.k.number;
          return (
            <section key={m} className="paper-module" aria-label={t('Module {n}', { n: m })}>
              <h4>
                {modules.length > 1 ? t('Module {n}', { n: m }) : t('Answers')}
                <span>{t('Questions {first} to {last}', { first: first ?? '', last: last ?? '' })}</span>
              </h4>
              <ol className="paper-qs">
                {items.map(({ k, i }) => (
                  <Question
                    key={k.number}
                    k={k}
                    value={blank ? '' : (answers[String(k.number)] ?? '')}
                    mark={showMarks ? marks[i] : undefined}
                    editable={canType}
                    ref={(el) => {
                      rows.current[i] = el;
                    }}
                    onAnswer={(v) => p.onAnswer(String(k.number), v)}
                    onMove={(by) => go(i + by)}
                  />
                ))}
              </ol>
            </section>
          );
        })}
      </div>

      {status === 'absent' && <Stamp tone="slate" text={t('Absent')} />}
      {status === 'late' && <Stamp tone="amber" text={t('Late')} />}
      {status === 'annulled' && <Stamp tone="red" text={t('Annulled')} note={p.reason.trim() || undefined} />}
      {status === 'checked' && <Stamp tone="green" small text={t('Checked')} note={p.checkedBy ? `${p.checkedBy}, ${dayText(p.checkedAt!)}` : undefined} />}
    </div>
  );
}

function Stamp({ tone, text, note, small }: { tone: 'slate' | 'amber' | 'red' | 'green'; text: string; note?: string; small?: boolean }) {
  return (
    <div className={`paper-stamp ${tone}${small ? ' small' : ''}`} aria-label={note ? `${text}: ${note}` : text}>
      <b>{text}</b>
      {note && <span>{note}</span>}
    </div>
  );
}

type QuestionProps = {
  k: ExamKeyItem;
  value: string;
  mark: Mark | undefined;
  editable: boolean;
  ref: Ref<HTMLElement>;
  onAnswer: (v: string) => void;
  onMove: (by: number) => void;
};

function Question({ ref, ...q }: QuestionProps) {
  const { k, value, mark, editable } = q;
  const n = k.number;
  const said = value ? value : t('blank');
  const markWord = mark === 'right' ? t('right') : mark === 'wrong' ? t('wrong: the key is {key}', { key: keyText(k) }) : '';
  const choicesLabel = markWord ? t('Question {n}: {answer}, {mark}', { n, answer: said, mark: markWord }) : t('Question {n}: {answer}', { n, answer: said });

  if (k.type === 'grid_in') {
    const long = [...value].length > ANSWER_MAX;
    return (
      <li className={`pq pq-grid${mark ? ` ${mark}` : ''}`} style={inkOf(n)}>
        <span className="pq-n">{n}</span>
        <span className={`pq-box${long ? ' long' : ''}`}>
          <MathAnswer ref={ref} value={value} editable={editable} label={markWord ? t('Question {n}, grid-in, {mark}', { n, mark: markWord }) : t('Question {n}, grid-in', { n })} onChange={q.onAnswer} onMove={q.onMove} />
        </span>
        <span className="pq-mark" aria-hidden />
        {mark === 'wrong' && <span className="pq-key hand">{keyText(k)}</span>}
        {long && <span className="pq-long">{tn(ANSWER_MAX, 'The paper keeps {n} character', 'The paper keeps {n} characters')}</span>}
      </li>
    );
  }

  const onKey = (e: KeyboardEvent<HTMLElement>) => {
    if (e.ctrlKey || e.metaKey || e.altKey) return; // the editor's shortcuts
    const letter = e.key.toUpperCase();
    if ((LETTERS as readonly string[]).includes(letter)) {
      e.preventDefault();
      q.onAnswer(letter);
      q.onMove(1);
    } else if (e.key === 'ArrowDown' || e.key === 'ArrowRight' || (e.key === 'Enter' && !e.shiftKey)) {
      e.preventDefault();
      q.onMove(1);
    } else if (e.key === 'ArrowUp' || e.key === 'ArrowLeft' || (e.key === 'Enter' && e.shiftKey)) {
      e.preventDefault();
      q.onMove(-1);
    } else if (e.key === 'Backspace' || e.key === 'Delete' || e.key === ' ') {
      e.preventDefault();
      if (value) q.onAnswer('');
      else if (e.key === 'Backspace') q.onMove(-1);
    } else if (e.key.length === 1) {
      e.preventDefault(); // only A to D on a multiple-choice question
    }
  };
  const bubble = (l: string) => `bubble${value === l ? ' inked' : ''}${mark === 'wrong' && k.correct === l ? ' key' : ''}`;

  return (
    <li className={`pq${mark ? ` ${mark}` : ''}`} style={inkOf(n)}>
      <span className="pq-n">{n}</span>
      {editable ? (
        <span ref={ref} className="pq-choices" role="radiogroup" aria-label={choicesLabel} tabIndex={0} onKeyDown={onKey}>
          {LETTERS.map((l) => (
            <button
              key={l}
              type="button"
              role="radio"
              aria-checked={value === l}
              aria-label={l}
              tabIndex={-1}
              className={bubble(l)}
              onClick={(e) => {
                q.onAnswer(value === l ? '' : l);
                (e.currentTarget.parentElement as HTMLElement | null)?.focus();
              }}>
              <span aria-hidden>{l}</span>
            </button>
          ))}
        </span>
      ) : (
        <span className="pq-choices" aria-label={choicesLabel}>
          {LETTERS.map((l) => (
            <span key={l} className={bubble(l)} aria-hidden>
              <span>{l}</span>
            </span>
          ))}
        </span>
      )}
      <span className="pq-mark" aria-hidden />
    </li>
  );
}

/** A grid-in's math field, keeping its answer as plain text. */
function MathAnswer({ ref, ...m }: { ref: Ref<HTMLElement>; value: string; editable: boolean; label: string; onChange: (v: string) => void; onMove: (by: number) => void }) {
  const host = useRef<HTMLSpanElement>(null);
  const field = useRef<MathfieldElement | null>(null);
  const live = useRef(m);
  useEffect(() => {
    live.current = m;
  });

  useEffect(() => {
    const f = new MathfieldElement();
    f.mathVirtualKeyboardPolicy = 'auto';
    f.readOnly = !live.current.editable;
    f.value = plainToLatex(live.current.value);
    f.addEventListener('input', () => live.current.onChange(latexToPlain(f.value)));
    f.addEventListener(
      'keydown',
      (e) => {
        if (e.ctrlKey || e.metaKey || e.altKey || f.readOnly) return;
        if (e.key === 'Enter') {
          e.preventDefault();
          live.current.onMove(e.shiftKey ? -1 : 1);
        } else if (e.key === 'Backspace' && !latexToPlain(f.value)) {
          e.preventDefault();
          live.current.onMove(-1);
        }
      },
      { capture: true },
    );
    f.addEventListener('move-out', (e) => {
      e.preventDefault();
      const d = e.detail.direction;
      live.current.onMove(d === 'forward' || d === 'downward' ? 1 : -1);
    });
    host.current?.appendChild(f);
    f.menuItems = []; // no menu: only once it is on the page
    field.current = f;
    return () => f.remove();
  }, []);
  // The paper moves the cursor to it like to any question.
  useEffect(() => {
    const f = field.current;
    if (!f || !ref) return;
    if (typeof ref === 'function') {
      const undo = ref(f);
      return () => {
        if (typeof undo === 'function') undo();
        else ref(null);
      };
    }
    ref.current = f;
    return () => {
      ref.current = null;
    };
  }, [ref]);

  useEffect(() => {
    const f = field.current;
    if (f && latexToPlain(f.value) !== m.value) f.value = plainToLatex(m.value);
  }, [m.value]);
  useEffect(() => {
    const f = field.current;
    if (!f) return;
    f.readOnly = !m.editable;
    f.tabIndex = m.editable ? 0 : -1;
    f.setAttribute('aria-label', m.label);
  }, [m.editable, m.label]);

  return <span ref={host} className="pq-math" />;
}
