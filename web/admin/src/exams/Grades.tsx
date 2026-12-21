import { GraduationCap, Plus, Scale, Trash2 } from 'lucide-react';
import { useMemo, useState } from 'react';
import { Link, useSearchParams } from 'react-router';

import { describe } from '../api/client';
import {
  useGradeSettings,
  useGroupGrades,
  useSaveGradeSettings,
  type Course,
  type CourseResult,
  type GradeBand,
  type GradeSettings,
  type GradeStudent,
  type GroupGrades,
} from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { msg, num, t, tn, tx } from '../i18n';
import { dateTime, shortDate } from '../lib/dates';
import { KIND } from './common';
import { GroupPicker } from './GroupPicker';

// Course grades (spec 40, D61). A group's course runs to its next final; each
// student's grade of it is made from four parts with the weights set on the
// Grade rules tab: the teachers' ratings, the monthly exams, the mid-term and
// the final. A part with nothing in it yet is left out and the others count
// for more. The API works every figure out; this page only lays them out.

type Weights = GradeSettings['weights'];
type PartKey = keyof Weights;

export const PARTS: { key: PartKey; label: string; short: string }[] = [
  { key: 'rating', label: msg('Teacher assessment'), short: msg('Teachers') },
  { key: 'monthly', label: msg('Monthly exams'), short: msg('Monthly|exams') },
  { key: 'midterm', label: msg('Mid-term'), short: msg('Mid-term') },
  { key: 'final', label: msg('Final'), short: msg('Final') },
];

const pct = (n: number) => `${Number.isInteger(n) ? num(n) : num(n, { minimumFractionDigits: 1, maximumFractionDigits: 1 })}%`;

/** "Now, from 1 Dec" or "To 30 Nov 2026". */
function courseLabel(c: Course): string {
  if (c.current) return c.from ? t('Now, from {date}', { date: shortDate(c.from) }) : t('Now');
  return t('To {date}', { date: shortDate(c.to!) });
}

/** The ?group= and ?course= of the page. */
function useChoice(): [number | undefined, number | undefined, (group: number | undefined, course?: number) => void] {
  const [params, setParams] = useSearchParams();
  const idOf = (k: string) => {
    const v = params.get(k);
    return v && /^\d+$/.test(v) ? Number(v) : undefined;
  };
  const set = (group: number | undefined, course?: number) =>
    setParams(
      (p) => {
        if (group === undefined) p.delete('group');
        else p.set('group', String(group));
        if (course === undefined) p.delete('course');
        else p.set('course', String(course));
        return p;
      },
      { replace: true },
    );
  return [idOf('group'), idOf('course'), set];
}

export function GradesPage() {
  const [group, course, choose] = useChoice();
  const grades = useGroupGrades(group, course);

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={GraduationCap} />
            {t('Grades')}
          </h1>
          <p className="muted">{t('Each student’s course grade, made from the teachers’ ratings and the exams’ results. A course runs to the group’s next final.')}</p>
        </div>
        <div className="toolbar">
          <GroupPicker value={group} onChange={(id) => choose(id)} />
          <Link className="btn secondary" to="/grades/rules">
            <Scale size={16} aria-hidden /> {t('Grade rules')}
          </Link>
        </div>
      </div>

      {group === undefined ? (
        <Empty>{t('Choose a group to see its students’ grades.')}</Empty>
      ) : grades.isPending ? (
        <Loading />
      ) : grades.isError ? (
        <ErrorNotice error={grades.error} title={t('Couldn’t load the grades')} />
      ) : (
        <CourseView data={grades.data} stale={grades.isPlaceholderData} onCourse={(n) => choose(group, n)} />
      )}
    </div>
  );
}

function CourseView({ data, stale, onCourse }: { data: GroupGrades; stale: boolean; onCourse: (n: number) => void }) {
  const [order, setOrder] = useState<'name' | 'grade'>('name');
  const c = data.course;
  const students = useMemo(() => {
    const list = [...data.students];
    if (order === 'grade') list.sort((a, b) => (b.grade?.percent ?? -1) - (a.grade?.percent ?? -1));
    return list;
  }, [data.students, order]);
  const graded = data.students.filter((s) => s.grade !== null);
  const mean = graded.length > 0 ? graded.reduce((sum, s) => sum + s.grade!.percent, 0) / graded.length : null;
  const w = data.settings.weights;

  return (
    <div className="stack" style={{ opacity: stale ? 0.6 : 1, transition: 'opacity .15s' }}>
      <div className="gr-courses">
        <div className="seg" role="tablist" aria-label={t('Course')}>
          {[...data.courses].reverse().map((x) => (
            <button key={x.number} role="tab" aria-selected={x.number === c.number} className={x.number === c.number ? 'on' : ''} onClick={() => onCourse(x.number)}>
              {courseLabel(x)}
            </button>
          ))}
        </div>
      </div>

      <div className="card gr-summary">
        <div>
          <div className="gr-eyebrow">
            {t('{group}, course {n}', { group: data.group.name, n: c.number })}
          </div>
          <h2 className="gr-title">{courseTitle(c)}</h2>
          <p className="small muted">{courseNote(c)}</p>
        </div>
        <div className="gr-figures">
          <div>
            <b>{mean === null ? '–' : pct(Math.round(mean * 10) / 10)}</b>
            <span>{t('Average')}</span>
          </div>
          <div>
            <b>
              {graded.length}
              <small>/{data.students.length}</small>
            </b>
            <span>{t('Graded')}</span>
          </div>
          <div>
            <b>{data.exams.length}</b>
            <span>{tn(data.exams.length, 'Exam', 'Exams')}</span>
          </div>
        </div>
        <div className="gr-weights" aria-label={t('Weights')}>
          {PARTS.map((p) => (
            <span key={p.key} className="gr-weight">
              {t(p.label)} <b>{w[p.key]}%</b>
            </span>
          ))}
          {data.settings.drop_lowest_monthly && <span className="gr-weight">{t('Lowest monthly exam left out')}</span>}
        </div>
      </div>

      {data.students.length === 0 ? (
        <Empty>{t('Nobody is in this group now, and nobody has anything in this course.')}</Empty>
      ) : (
        <div className="table-wrap">
          <table className="gr-table">
            <thead>
              <tr className="gr-groups">
                <th rowSpan={2} className="gr-stick">
                  <button className={`gr-sort ${order === 'name' ? 'on' : ''}`} onClick={() => setOrder('name')} aria-pressed={order === 'name'}>
                    {t('Student')}
                  </button>
                </th>
                <th colSpan={1 + PARTS.length} className="gr-group">
                  {t('Course grade')}
                </th>
                {data.exams.length > 0 && (
                  <th colSpan={data.exams.length} className="gr-group gr-first">
                    {data.exams.length === 1 ? t('The exam') : t('Each exam')}
                  </th>
                )}
              </tr>
              <tr>
                <th className="num">
                  <button className={`gr-sort ${order === 'grade' ? 'on' : ''}`} onClick={() => setOrder('grade')} aria-pressed={order === 'grade'}>
                    {t('Grade')}
                  </button>
                </th>
                {PARTS.map((p) => (
                  <th key={p.key} className="num gr-part-h">
                    {t(p.short)}
                    <span className="gr-h-note">{w[p.key]}%</span>
                  </th>
                ))}
                {data.exams.map((e, i) => (
                  <th key={e.id} className={`num gr-exam ${i === 0 ? 'gr-first' : ''}`}>
                    <span className={`gr-kind ${e.kind}`}>{t(KIND[e.kind])}</span>
                    <span className="gr-exam-title" title={e.title}>
                      {e.title}
                    </span>
                    <span className="gr-h-note">{e.published ? shortDate(e.date) : t('{date}, not out', { date: shortDate(e.date) })}</span>
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {students.map((s) => (
                <Row key={s.client_id} s={s} exams={data.exams} weights={w} />
              ))}
            </tbody>
          </table>
        </div>
      )}
      <p className="small faint gr-foot">
        {t('Teachers is the mean of the student’s ratings in the course, each the mean of its five out of 10.')}{' '}
        {t('Absent, late and annulled papers count 0 until a retake’s paper replaces them.')}{' '}
        {t('A part with nothing in it yet is left out and the others count for more: then the part says what it counts for in that student’s grade.')}
      </p>
    </div>
  );
}

function courseTitle(c: Course): string {
  if (c.current) return c.from ? t('From {date}, no final yet', { date: shortDate(c.from) }) : t('No final yet');
  return c.from ? t('{from} to {to}', { from: shortDate(c.from), to: shortDate(c.to!) }) : t('To {date}', { date: shortDate(c.to!) });
}

function courseNote(c: Course): string {
  if (c.current) return t('Grades so far: the course ends with the group’s next final.');
  const finals = c.finals.map((f) => f.title).join(', ');
  return c.so_far ? t('Ends with {finals}, whose results aren’t out yet: grades so far.', { finals }) : t('Ended with {finals}.', { finals });
}

function Row({ s, exams, weights }: { s: GradeStudent; exams: GroupGrades['exams']; weights: Weights }) {
  const byExam = new Map(s.results.filter((r) => r.exam_id).map((r) => [r.exam_id!, r]));
  const byHand = s.results.filter((r) => r.status === 'by_hand');
  const rating = s.parts.rating;
  return (
    <tr className={s.current ? undefined : 'gr-left'}>
      <td className="gr-stick">
        <div className="gr-name">
          {s.last_name} {s.first_name}
        </div>
        {!s.current && <div className="small faint">{t('Not in the group now')}</div>}
      </td>
      <td className="num">
        <GradeCell s={s} />
      </td>
      {PARTS.map((p) => {
        const notes = [];
        if (p.key === 'rating' && rating) notes.push(tn(rating.count, '{n} rating', '{n} ratings'));
        if (p.key !== 'rating' && byHand.some((r) => r.kind === p.key)) notes.push(t('one by hand'));
        return (
          <td key={p.key} className="num gr-part">
            <PartCell part={s.parts[p.key]} weight={weights[p.key]} notes={notes} />
          </td>
        );
      })}
      {exams.map((e, i) => (
        <td key={e.id} className={`num ${i === 0 ? 'gr-first' : ''}`}>
          <ResultCell r={byExam.get(e.id)} />
        </td>
      ))}
    </tr>
  );
}

/** A part's percent, with its count and, when nothing else is in the course
 *  to share it with, the larger share it counts for. */
function PartCell({ part, weight, notes }: { part: GradeStudent['parts']['rating']; weight: number; notes: string[] }) {
  if (!part) return <span className="faint">–</span>;
  const lines = [...notes];
  if (Math.abs(part.weight - weight) > 0.05) lines.push(t('counts {pct}', { pct: pct(part.weight) }));
  return (
    <div className="gr-cell">
      <span>{pct(part.percent)}</span>
      {lines.length > 0 && <span className="gr-share">{lines.join(', ')}</span>}
    </div>
  );
}

const MISSED: Record<string, string> = { absent: msg('Absent'), late: msg('Late'), annulled: msg('Annulled') };

function ResultCell({ r }: { r?: CourseResult }) {
  if (!r) return <span className="faint">–</span>;
  if (r.status in MISSED)
    return (
      <span className="gr-missed" title={t('{status}: counts 0 until a retake', { status: t(MISSED[r.status]!) })}>
        {t(MISSED[r.status]!)} <b>0</b>
      </span>
    );
  return (
    <div className={`gr-cell ${r.dropped ? 'gr-dropped' : ''}`} title={r.dropped ? t('The lowest monthly exam: left out') : undefined}>
      <span>{pct(r.percent)}</span>
      <span className="gr-share">
        {t('{n} of {total}', { n: r.score ?? '', total: r.maximum ?? '' })}
      </span>
    </div>
  );
}

function GradeCell({ s }: { s: GradeStudent }) {
  if (!s.grade) return <span className="faint">{t('No grade yet')}</span>;
  const tone = s.grade.percent >= 80 ? 'good' : s.grade.percent >= 65 ? 'watch' : 'bad';
  return (
    <div className="gr-grade">
      <b>{pct(s.grade.percent)}</b>
      <span className={`gr-letter ${tone}`} title={t('{n} points', { n: num(s.grade.points, { minimumFractionDigits: 1, maximumFractionDigits: 1 }) })}>
        {s.grade.letter}
      </span>
    </div>
  );
}

// The rules ------------------------------------------------------------------------

type BandDraft = { letter: string; from: string; points: string };

export function GradeRulesPage() {
  const settings = useGradeSettings();
  // Here, not in the form: the form starts again from the saved rules, and
  // the save's outcome has to outlive it.
  const save = useSaveGradeSettings();
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={Scale} />
            {t('Grade rules')}
          </h1>
          <p className="muted">{t('How a course grade is made. A change applies at once to every group’s grades, past courses too.')}</p>
        </div>
        <div className="toolbar">
          <Link className="btn secondary" to="/grades">
            {t('Back to the grades')}
          </Link>
        </div>
      </div>
      {settings.isPending ? <Loading /> : settings.isError ? <ErrorNotice error={settings.error} /> : <RulesForm key={settings.dataUpdatedAt} settings={settings.data} save={save} />}
    </div>
  );
}

function RulesForm({ settings, save }: { settings: GradeSettings; save: ReturnType<typeof useSaveGradeSettings> }) {
  const [weights, setWeights] = useState<Record<PartKey, string>>(() => ({
    rating: String(settings.weights.rating),
    monthly: String(settings.weights.monthly),
    midterm: String(settings.weights.midterm),
    final: String(settings.weights.final),
  }));
  const [drop, setDrop] = useState(settings.drop_lowest_monthly);
  const [bands, setBands] = useState<BandDraft[]>(() => settings.scale.map((b) => ({ letter: b.letter, from: String(b.from), points: b.points.toFixed(1) })));

  const w = Object.fromEntries(PARTS.map((p) => [p.key, Number(weights[p.key])])) as Weights;
  const badWeight = PARTS.some((p) => !/^\d{1,3}$/.test(weights[p.key].trim()) || w[p.key] > 100);
  const sum = PARTS.reduce((acc, p) => acc + (Number.isFinite(w[p.key]) ? w[p.key] : 0), 0);
  const scale: GradeBand[] = bands.map((b) => ({ letter: b.letter.trim(), from: Number(b.from.replace(',', '.')), points: Number(b.points.replace(',', '.')) }));
  const problem = (() => {
    if (badWeight) return t('Each weight is a whole number from 0 to 100.');
    if (sum !== 100) return t('The weights add up to {sum}, not 100.', { sum });
    if (scale.length === 0) return t('The scale needs a letter.');
    if (scale.some((b) => b.letter === '' || [...b.letter].length > 4)) return t('Each letter is 1 to 4 characters.');
    if (new Set(scale.map((b) => b.letter)).size !== scale.length) return t('Each letter once.');
    if (scale.some((b) => !Number.isFinite(b.from) || b.from < 0 || b.from > 100)) return t('Each letter starts at 0 to 100 %.');
    if (scale.some((b) => !Number.isFinite(b.points) || b.points < 0 || b.points > 10)) return t('Points are 0 to 10.');
    if (new Set(scale.map((b) => b.from)).size !== scale.length) return t('Two letters start at the same percent.');
    if (!scale.some((b) => b.from === 0)) return t('The lowest letter starts at 0 %, so every grade has one.');
    return null;
  })();
  const sorted = [...scale].sort((a, b) => b.from - a.from);
  const changed =
    PARTS.some((p) => w[p.key] !== settings.weights[p.key]) ||
    drop !== settings.drop_lowest_monthly ||
    JSON.stringify(sorted) !== JSON.stringify(settings.scale.map((b) => ({ letter: b.letter, from: b.from, points: b.points })));

  // The example the spec gives: ratings 90 %, monthly exams 70 %, a mid-term of 80 %, no final yet.
  const example = { rating: 90, monthly: 70, midterm: 80 } as const;
  const shown = (Object.keys(example) as (keyof typeof example)[]).filter((k) => w[k] > 0);
  const total = shown.reduce((acc, k) => acc + w[k], 0);
  const soFar = total > 0 ? Math.round((shown.reduce((acc, k) => acc + w[k] * example[k], 0) / total) * 10) / 10 : null;
  const letter = soFar === null ? null : (sorted.find((b) => soFar >= b.from)?.letter ?? null);

  return (
    <form
      className="gr-rules"
      onSubmit={(e) => {
        e.preventDefault();
        if (problem) return;
        save.mutate({ weights: w, drop_lowest_monthly: drop, scale: sorted });
      }}>
      <section className="card">
        <div className="card-head">
          <h2>{t('Weights')}</h2>
          <span className={`chip ${sum === 100 && !badWeight ? 'success' : 'warning'}`}>{badWeight ? t('Check the weights') : t('{n} of {total}', { n: sum, total: 100 })}</span>
        </div>
        <div className="gr-weight-grid">
          {PARTS.map((p) => (
            <label key={p.key} className="gr-weight-field">
              <span>{t(p.label)}</span>
              <span className="gr-weight-input">
                <input className="input" inputMode="numeric" value={weights[p.key]} onChange={(e) => setWeights({ ...weights, [p.key]: e.target.value })} aria-label={t('{part} weight', { part: t(p.label) })} />
                <span>%</span>
              </span>
            </label>
          ))}
        </div>
        <div className="gr-bar" aria-hidden>
          {PARTS.map((p) => (
            <span key={p.key} className={`gr-bar-${p.key}`} style={{ flexGrow: Number.isFinite(w[p.key]) ? w[p.key] : 0 }} />
          ))}
        </div>
        <label className="gr-check">
          <input type="checkbox" checked={drop} onChange={(e) => setDrop(e.target.checked)} />
          <span>
            <b>{t('Drop the lowest monthly exam')}</b>
            <span className="small muted"> {t('With three or more in a course, the lowest is left out.')}</span>
          </span>
        </label>
        <p className="small muted gr-example">
          {t('A part with nothing in it yet is left out and the others count for more.')}{' '}
          {tx('With these weights, a student with ratings of 90 %, monthly exams of 70 % and a mid-term of 80 %, before the final, has {grade}.', {
            grade: <b>{soFar === null ? t('no grade yet') : `${pct(soFar)}${letter ? ` (${letter})` : ''}`}</b>,
          })}
        </p>
      </section>

      <section className="card">
        <div className="card-head">
          <h2>{t('Scale')}</h2>
          <button type="button" className="btn secondary small" disabled={bands.length >= 15} onClick={() => setBands([...bands, { letter: '', from: '', points: '' }])}>
            <Plus size={14} aria-hidden /> {t('Add a letter')}
          </button>
        </div>
        <p className="small muted">{t('A grade gets the letter whose starting percent it reaches.')}</p>
        <div className="table-wrap gr-scale">
          <table>
            <thead>
              <tr>
                <th>{t('Letter')}</th>
                <th className="num">{t('From')}</th>
                <th className="num">{t('Points')}</th>
                <th aria-label={t('Remove')} />
              </tr>
            </thead>
            <tbody>
              {bands.map((b, i) => (
                <tr key={i}>
                  <td>
                    <input className="input" value={b.letter} maxLength={4} aria-label={t('Letter')} onChange={(e) => setBands(bands.map((x, j) => (j === i ? { ...x, letter: e.target.value } : x)))} />
                  </td>
                  <td className="num">
                    <span className="gr-weight-input">
                      <input className="input" inputMode="decimal" value={b.from} aria-label={b.letter ? t('Where {letter} starts', { letter: b.letter }) : t('Where this letter starts')} onChange={(e) => setBands(bands.map((x, j) => (j === i ? { ...x, from: e.target.value } : x)))} />
                      <span>%</span>
                    </span>
                  </td>
                  <td className="num">
                    <input className="input" inputMode="decimal" value={b.points} aria-label={b.letter ? t('Points of {letter}', { letter: b.letter }) : t('Points of this letter')} onChange={(e) => setBands(bands.map((x, j) => (j === i ? { ...x, points: e.target.value } : x)))} />
                  </td>
                  <td className="num">
                    <button type="button" className="icon-btn" aria-label={b.letter ? t('Remove {letter}', { letter: b.letter }) : t('Remove this letter')} disabled={bands.length <= 1} onClick={() => setBands(bands.filter((_, j) => j !== i))}>
                      <Trash2 size={15} aria-hidden />
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>

      <div className="gr-save">
        {save.isError ? (
          <Notice tone="error" title={t('Couldn’t save')}>
            {describe(save.error)}
          </Notice>
        ) : (
          <span className="small muted">
            {problem ??
              (save.isSuccess && !changed
                ? t('Saved. Every grade follows.')
                : settings.updated_by
                  ? t('Last changed by {name}, {when}.', { name: settings.updated_by, when: dateTime(settings.updated_at!) })
                  : t('The school’s first rules.'))}
          </span>
        )}
        <button className="btn" disabled={!changed || problem !== null || save.isPending}>
          {save.isPending ? t('Saving…') : t('Save the rules')}
        </button>
      </div>
    </form>
  );
}
