import { ClipboardCheck } from 'lucide-react';
import { useEffect, useMemo, useRef, useState, type FormEvent } from 'react';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router';

import { useAddExamSession, useDeleteExam, useExam, useExamOptions, useSaveExam, type Exam, type ExamOptions, type ExamPaper } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { msg, t, tn, tx } from '../i18n';
import { dateTime, dayOf, monthName, schoolToday } from '../lib/dates';
import { useNow } from '../lib/now';
import { fromLocal, KIND, SittingChip, stageOf, SUBJECT, toLocal, years, type ExamKind } from './common';
import { Track } from './ExamsPage';
import { BookletPane, kindsText } from './testParts';

// An exam (spec 35.2): its groups, each in its subject, and its sittings:
// the main one of each subject, then retakes. A new exam goes on to its
// first sitting; "?add=math" opens the form for a subject's sitting.

type Subject = 'english' | 'math';

/** The title an exam gets when none is typed, as the placeholder suggests it. */
const TITLE_OF: Record<'midterm' | 'final', string> = { midterm: msg('Mid-term exam {year}'), final: msg('Final exam {year}') };

export function ExamPage() {
  const { id = '' } = useParams();
  const isNew = id === 'new';
  const exam = useExam(isNew ? '' : id);
  const options = useExamOptions();
  if ((!isNew && exam.isPending) || options.isPending) return <Loading />;
  if (!isNew && exam.isError) return <ErrorNotice error={exam.error} />;
  if (options.isError) return <ErrorNotice error={options.error} title={t('Couldn’t load the groups')} />;
  return <ExamEditor key={id} exam={isNew ? undefined : exam.data} options={options.data} />;
}

function ExamEditor({ exam, options }: { exam?: Exam; options: ExamOptions }) {
  const navigate = useNavigate();
  const now = useNow();
  const today = schoolToday(new Date(now));
  const save = useSaveExam(exam?.id ?? '');
  const remove = useDeleteExam(exam?.id ?? '');
  const [kind, setKind] = useState<ExamKind>(exam?.kind ?? 'midterm');
  const [year, setYear] = useState(exam?.academic_year ?? years(today)[1]!);
  const [title, setTitle] = useState(exam?.title ?? '');
  const [chosen, setChosen] = useState<Record<number, Subject | ''>>(() => Object.fromEntries((exam?.groups ?? []).map((g) => [g.id, g.subject])));
  const [find, setFind] = useState('');
  const [saved, setSaved] = useState(false);
  const locked = exam !== undefined && !exam.editable;

  // The exam's own groups first (one may have no students now), then the rest.
  const groups = useMemo(() => {
    const known = new Map(options.groups.map((g) => [g.id, g]));
    for (const g of exam?.groups ?? []) if (!known.has(g.id)) known.set(g.id, { id: g.id, name: g.name, discipline: g.discipline, office: null, students: 0, subject: g.subject });
    const q = find.trim().toLowerCase();
    return [...known.values()].filter((g) => chosen[g.id] !== undefined || q === '' || `${g.name} ${g.discipline}`.toLowerCase().includes(q));
  }, [options.groups, exam?.groups, find, chosen]);
  const picked = Object.entries(chosen);
  const missing = picked.filter(([, s]) => s === '').length;

  const toggle = (id: number, guess: Subject | null) =>
    setChosen((c) => {
      const next = { ...c };
      if (next[id] !== undefined) delete next[id];
      else next[id] = guess ?? '';
      return next;
    });

  const submit = (e: FormEvent) => {
    e.preventDefault();
    setSaved(false);
    save.mutate(
      { kind, academic_year: year, title, groups: picked.map(([g, s]) => ({ group_id: Number(g), subject: s as Subject })) },
      {
        onSuccess: (x) => {
          setSaved(true);
          // A new exam goes straight on to its first subject's sitting.
          const first = x.groups.find((g) => g.subject === 'english')?.subject ?? x.groups[0]?.subject;
          if (!exam) void navigate(`/exams/${x.id}${first ? `?add=${first}` : ''}`, { replace: true });
        },
      },
    );
  };

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <div className="small">
            <Link to="/exams">{t('Exams')}</Link>
          </div>
          <h1>
            <PageIcon icon={ClipboardCheck} />
            {exam ? exam.title : t('New exam')}
          </h1>
          {exam && (
            <p className="muted">
              {t(KIND[exam.kind])}, {exam.academic_year}. {t('Set by {name}.', { name: exam.created_by })}
            </p>
          )}
        </div>
        {exam && exam.editable && exam.sessions.length === 0 && (
          <button
            className="btn danger"
            disabled={remove.isPending}
            onClick={() => window.confirm(t('Delete “{title}”?', { title: exam.title })) && remove.mutate(undefined, { onSuccess: () => void navigate('/exams', { replace: true }) })}>
            {t('Delete')}
          </button>
        )}
      </div>
      {remove.isError && <ErrorNotice error={remove.error} title={t('Not deleted')} />}
      {locked && <Notice tone="info">{t('Some of its groups are in another branch, so only an admin with all of them can change it.')}</Notice>}

      <form className="panel" onSubmit={submit}>
        <h2>{t('Details')}</h2>
        <div className="grid-3">
          <div className="field">
            <label>{t('Kind')}</label>
            <div className="seg" role="tablist" aria-label={t('Kind')}>
              {(['monthly', 'midterm', 'final'] as const).map((k) => (
                <button key={k} type="button" role="tab" aria-selected={kind === k} className={kind === k ? 'on' : ''} disabled={locked} onClick={() => setKind(k)}>
                  {t(KIND[k])}
                </button>
              ))}
            </div>
          </div>
          <div className="field">
            <label htmlFor="e-year">{t('Academic year')}</label>
            <select id="e-year" className="select" value={year} disabled={locked} onChange={(e) => setYear(e.target.value)}>
              {[...new Set([year, ...years(today)])].map((y) => (
                <option key={y} value={y}>
                  {y}
                </option>
              ))}
            </select>
          </div>
          <div className="field">
            <label htmlFor="e-title">{t('Title')}</label>
            <input id="e-title" className="input" maxLength={120} value={title} disabled={locked} onChange={(e) => setTitle(e.target.value)} placeholder={kind === 'monthly' ? t('Monthly exam, {month}', { month: monthName(dayOf(today).m) }) : t(TITLE_OF[kind], { year })} />
          </div>
        </div>

        <h2>
          {t('Groups')} <span className="muted tabular">{picked.length}</span>
        </h2>
        <p className="small muted">{t('Each group sits one subject: the one it learns. A final ends the group’s course: its grades are made from what came before it.')}</p>
        <input className="input" type="search" placeholder={t('Find a group')} value={find} onChange={(e) => setFind(e.target.value)} aria-label={t('Find a group')} style={{ maxWidth: 320 }} />
        {groups.length === 0 ? (
          <Empty>{t('No group matches.')}</Empty>
        ) : (
          <div className="table-wrap" style={{ maxHeight: 420, overflow: 'auto' }}>
            <table>
              <thead>
                <tr>
                  <th style={{ width: 40 }} />
                  <th>{t('Group')}</th>
                  <th>{t('Discipline')}</th>
                  <th className="num">{t('Students')}</th>
                  <th>{t('Subject')}</th>
                </tr>
              </thead>
              <tbody>
                {groups.map((g) => {
                  const on = chosen[g.id] !== undefined;
                  return (
                    <tr key={g.id}>
                      <td>
                        <input type="checkbox" checked={on} disabled={locked} onChange={() => toggle(g.id, g.subject)} aria-label={t('{group}: sits this exam', { group: g.name })} />
                      </td>
                      <td>
                        {g.name}
                        {g.office && <div className="small faint">{g.office}</div>}
                      </td>
                      <td className="small muted">{g.discipline}</td>
                      <td className="num">{g.students}</td>
                      <td>
                        {on && (
                          <select
                            className="select"
                            style={{ minWidth: 180, borderColor: chosen[g.id] === '' ? 'var(--danger)' : undefined }}
                            value={chosen[g.id]}
                            disabled={locked}
                            aria-label={t('{group}: subject', { group: g.name })}
                            onChange={(e) => setChosen({ ...chosen, [g.id]: e.target.value as Subject })}>
                            <option value="">{t('Choose')}</option>
                            <option value="math">{t(SUBJECT.math)}</option>
                            <option value="english">{t(SUBJECT.english)}</option>
                          </select>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
        {save.isError && <ErrorNotice error={save.error} title={t('Not saved')} />}
        {!locked && (
          <div className="toolbar">
            <button className="btn" type="submit" disabled={save.isPending || picked.length === 0 || missing > 0}>
              {save.isPending ? t('Saving…') : exam ? t('Save changes') : t('Set the exam')}
            </button>
            <span className="small muted">{missing > 0 ? tn(missing, 'Choose the subject of a group.', 'Choose the subject of {n} groups.') : saved ? t('Saved.') : ''}</span>
          </div>
        )}
      </form>

      {exam && <Sittings exam={exam} options={options} now={now} />}
    </div>
  );
}

function Sittings({ exam, options, now }: { exam: Exam; options: ExamOptions; now: number }) {
  const subjects = (['english', 'math'] as const).filter((s) => exam.groups.some((g) => g.subject === s));
  const [params, setParams] = useSearchParams();
  const asked = params.get('add');
  const [adding, setAdding] = useState<{ subject: Subject; retake: boolean } | null>(() =>
    exam.editable && (asked === 'english' || asked === 'math') && subjects.includes(asked) ? { subject: asked, retake: exam.sessions.some((s) => s.subject === asked && !s.retake) } : null,
  );
  const panel = useRef<HTMLDivElement>(null);
  // Opened from a link: the form is where the eye goes, and the address forgets it.
  useEffect(() => {
    if (!asked) return;
    setParams({}, { replace: true });
    panel.current?.scrollIntoView({ behavior: 'smooth', block: 'start' });
  }, [asked, setParams]);
  return (
    <div className="panel" ref={panel}>
      <h2>{t('Sittings')}</h2>
      {subjects.length === 0 && <p className="small muted">{t('Choose the groups first.')}</p>}
      {subjects.map((sub) => {
        const list = exam.sessions.filter((s) => s.subject === sub);
        const main = list.find((s) => !s.retake);
        return (
          <div key={sub} className="stack" style={{ gap: 8 }}>
            <h3 style={{ margin: 0 }}>
              {t(SUBJECT[sub])} <span className="small muted">{exam.groups.filter((g) => g.subject === sub).map((g) => g.name).join(', ')}</span>
            </h3>
            {list.length > 0 && (
              <div className="table-wrap">
                <table>
                  <thead>
                    <tr>
                      <th>{t('Sitting')}</th>
                      <th>{t('When')}</th>
                      <th>{t('Room')}</th>
                      <th className="num">{t('Papers')}</th>
                      <th>{t('Where it stands')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {list.map((s) => (
                      <tr key={s.id}>
                        <td>
                          <Link to={`/exams/sessions/${s.id}`}>
                            <b>{s.retake ? t('Retake') : t('Main sitting')}</b>
                          </Link>
                          <div className="small faint">{t('Variant {code}', { code: s.test_code })}</div>
                        </td>
                        <td className="small nowrap">
                          {dateTime(s.starts_at)}
                          <div className="faint">{tn(s.minutes, '{n} minute', '{n} minutes')}</div>
                        </td>
                        <td className="small">
                          {s.room || <span className="faint">{t('Not set')}</span>}
                          {s.teacher && <div className="faint">{s.teacher.name}</div>}
                        </td>
                        <td className="num">{s.counts.seats}</td>
                        <td>
                          <div className="stack" style={{ gap: 6 }}>
                            <Track stage={stageOf(s, now)} />
                            <SittingChip s={s} now={now} />
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
            {exam.editable &&
              (adding?.subject === sub ? (
                <AddSitting exam={exam} options={options} subject={sub} retake={adding.retake} onDone={() => setAdding(null)} />
              ) : (
                <div>
                  <button className="btn secondary small" onClick={() => setAdding({ subject: sub, retake: !!main })}>
                    {main ? t('Add a {subject} retake', { subject: t(SUBJECT[sub]) }) : t('Add the {subject} sitting', { subject: t(SUBJECT[sub]) })}
                  </button>
                </div>
              ))}
          </div>
        );
      })}
    </div>
  );
}

function AddSitting({ exam, options, subject, retake, onDone }: { exam: Exam; options: ExamOptions; subject: Subject; retake: boolean; onDone: () => void }) {
  const add = useAddExamSession(exam.id);
  const navigate = useNavigate();
  // Ready tests of the subject no sitting has; those that suit this kind of exam first.
  const suits = (p: ExamPaper) => p.kinds.length === 0 || p.kinds.includes(exam.kind);
  const free = options.papers.filter((p) => p.subject === subject).sort((a, b) => Number(suits(b)) - Number(suits(a)));
  const [paper, setPaper] = useState(free.find(suits)?.id ?? '');
  const chosen = free.find((p) => p.id === paper);
  const [start, setStart] = useState(() => toLocal(new Date(Date.now() + 7 * 86400e3).toISOString()).slice(0, 11) + '09:00');
  const [minutes, setMinutes] = useState(70);
  const [room, setRoom] = useState('');
  const [teacher, setTeacher] = useState('');
  const submit = (e: FormEvent) => {
    e.preventDefault();
    add.mutate(
      { subject, retake, paper_id: paper, starts_at: fromLocal(start), minutes, room, teacher_id: teacher === '' ? null : Number(teacher) },
      { onSuccess: (s) => void navigate(`/exams/sessions/${s.id}`) },
    );
  };
  return (
    <form className="card stack" onSubmit={submit}>
      <b>{retake ? t('A {subject} retake', { subject: t(SUBJECT[subject]) }) : t('The {subject} sitting', { subject: t(SUBJECT[subject]) })}</b>
      <p className="small muted" style={{ margin: 0 }}>
        {retake
          ? t('On another test, so nobody can pass the answers on. You choose its students next, absent and late first.')
          : t('Every student of the groups sitting {subject} gets a seat.', { subject: t(SUBJECT[subject]) })}
      </p>
      <div className="field">
        <label htmlFor="s-paper">{t('Test')}</label>
        <select id="s-paper" className="select" required value={paper} onChange={(e) => setPaper(e.target.value)}>
          <option value="">{t('Choose a test')}</option>
          {free.map((p) => (
            <option key={p.id} value={p.id}>
              {p.code}: {p.title}, {tn(p.questions, '{n} question', '{n} questions')}
              {p.level ? `, ${p.level}` : ''}
              {suits(p) ? '' : ` ${t('(made for {kinds})', { kinds: kindsText(p.kinds).toLowerCase() })}`}
            </option>
          ))}
        </select>
      </div>
      {chosen &&
        (chosen.booklet ? (
          <div className="sitting-paper">
            <BookletPane paper={chosen} />
          </div>
        ) : (
          <p className="small muted" style={{ margin: 0 }}>{t('Its booklet is being made.')}</p>
        ))}
      <div className="grid-3">
        <div className="field">
          <label htmlFor="s-start">{t('Starts (Tashkent time)')}</label>
          <input id="s-start" className="input" type="datetime-local" required value={start} onChange={(e) => setStart(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="s-minutes">{t('Minutes')}</label>
          <input id="s-minutes" className="input" type="number" min={10} max={300} required value={minutes} onChange={(e) => setMinutes(Number(e.target.value))} />
        </div>
        <div className="field">
          <label htmlFor="s-room">{t('Room')}</label>
          <input id="s-room" className="input" maxLength={80} value={room} onChange={(e) => setRoom(e.target.value)} placeholder={t('Room 4')} />
        </div>
        <div className="field">
          <label htmlFor="s-teacher">{t('Teacher in the room')}</label>
          <select id="s-teacher" className="select" value={teacher} onChange={(e) => setTeacher(e.target.value)}>
            <option value="">{t('Nobody named')}</option>
            {options.teachers.map((x) => (
              <option key={x.id} value={x.id}>
                {x.name}
              </option>
            ))}
          </select>
        </div>
      </div>
      {free.length === 0 && (
        <Notice tone="warning">
          {tx('No ready {subject} test is free. Import one or approve one in {tests}: a test is sat in one sitting only.', {
            subject: t(SUBJECT[subject]),
            tests: <Link to="/exams/tests">{t('Tests')}</Link>,
          })}
        </Notice>
      )}
      <p className="small muted" style={{ margin: 0 }}>
        {t('The teacher in the room is a name on the sitting for the students; teachers don’t see the papers. You type them in here once the sitting is over.')}
      </p>
      {add.isError && <ErrorNotice error={add.error} title={t('Not added')} />}
      <div className="toolbar">
        <button className="btn" type="submit" disabled={add.isPending || paper === ''}>
          {add.isPending ? t('Adding…') : t('Add the sitting')}
        </button>
        <button className="btn secondary" type="button" onClick={onDone}>
          {t('Cancel')}
        </button>
      </div>
    </form>
  );
}
