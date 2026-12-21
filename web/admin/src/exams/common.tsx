import { useMemo } from 'react';

import { useExamAppeals, useExams, type Exam, type ExamAppeal, type ExamSeat, type ExamSession } from '../api/hooks';
import { msg, t, tn } from '../i18n';
import { SCHOOL_TZ } from '../lib/dates';

// Words and small pieces the exams' pages share (spec 35).

export type ExamKind = 'monthly' | 'midterm' | 'final';
export const KIND: Record<ExamKind, string> = { monthly: msg('Monthly'), midterm: msg('Mid-term'), final: msg('Final') };
export const SUBJECT: Record<'english' | 'math', string> = { english: msg('Reading and Writing'), math: msg('Math') };
/** "Mid-term exam": an exam's kind as a name. */
export const EXAM_NAME: Record<ExamKind, string> = { monthly: msg('Monthly exam'), midterm: msg('Mid-term exam'), final: msg('Final exam') };

export const STATUS: Record<ExamSeat['status'], { label: string; tone: string }> = {
  pending: { label: msg('Not checked'), tone: 'warning' },
  checked: { label: msg('Checked'), tone: 'success' },
  absent: { label: msg('Absent'), tone: 'plain' },
  late: { label: msg('Late'), tone: 'plain' },
  annulled: { label: msg('Annulled'), tone: 'danger' },
};

export function SeatChip({ status, entered }: { status: ExamSeat['status']; entered?: boolean }) {
  const s = STATUS[status];
  return <span className={`chip ${s.tone}`}>{status === 'pending' && entered ? t('Typed, not checked') : t(s.label)}</span>;
}

/** "Math", "Math retake". */
export function sittingName(s: Pick<ExamSession, 'subject' | 'retake'>): string {
  return s.retake ? t('{subject} retake', { subject: t(SUBJECT[s.subject]) }) : t(SUBJECT[s.subject]);
}

/** Where a sitting stands. */
export type Stage = 'coming' | 'sitting' | 'typing' | 'ready' | 'published';

export function stageOf(s: ExamSession, now: number): Stage {
  if (s.published_at) return 'published';
  if (now < Date.parse(s.starts_at)) return 'coming';
  if (now < Date.parse(s.ends_at)) return 'sitting';
  return s.ready ? 'ready' : 'typing';
}

/** The papers still to type or check, in words. */
export function toCheckText(n: number): string {
  return tn(n, '{n} paper to check', '{n} papers to check');
}

/** Where a sitting stands, as a chip. */
export function SittingChip({ s, now }: { s: ExamSession; now: number }) {
  switch (stageOf(s, now)) {
    case 'published':
      return <span className="chip success">{t('Published')}</span>;
    case 'coming':
      return <span className="chip plain">{t('Coming')}</span>;
    case 'sitting':
      return <span className="chip accent">{t('Being sat')}</span>;
    case 'ready':
      return <span className="chip accent">{s.publish_at ? t('Publishes on time') : t('Ready to publish')}</span>;
    default:
      return <span className="chip warning">{toCheckText(s.counts.pending)}</span>;
  }
}

/** Checked, absent, late and annulled papers: those done. */
export const doneOf = (s: ExamSession) => s.counts.seats - s.counts.pending;

// <input type="datetime-local"> in school time (UTC+5, no daylight saving).
const localFmt = new Intl.DateTimeFormat('sv-SE', { timeZone: SCHOOL_TZ, year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false });
export const toLocal = (iso: string) => localFmt.format(new Date(iso)).replace(' ', 'T');
export const fromLocal = (v: string) => new Date(`${v}:00+05:00`).toISOString();

/** The academic years around a date: it starts in September. */
export function years(today: string): string[] {
  const y = Number(today.slice(0, 4));
  const start = Number(today.slice(5, 7)) >= 9 ? y : y - 1;
  return [start + 1, start, start - 1].map((s) => `${s}/${s + 1}`);
}

/** A sitting with its exam. */
export type Sitting = ExamSession & { exam: Exam };

/** A main sitting published with absent or late students and no retake of its subject yet. */
export type RetakeDue = { exam: Exam; main: ExamSession; missed: number };

/** What waits for the examiners (spec 35, D59): the To do page and the top bar's counts read it. */
export type Work = {
  sitting: Sitting[]; // being sat now
  typing: Sitting[]; // over, papers not all checked
  ready: Sitting[]; // every paper done, not published or scheduled
  scheduled: Sitting[]; // publishes at a time set
  retakes: RetakeDue[];
  emptyRetakes: Sitting[]; // a retake nobody sits yet
  appeals: ExamAppeal[]; // open re-checks
  coming: Sitting[]; // starts within the next 30 days
};

const DAY = 86_400_000;

export function workOf(exams: Exam[], appeals: ExamAppeal[], now: number): Work {
  const w: Work = { sitting: [], typing: [], ready: [], scheduled: [], retakes: [], emptyRetakes: [], appeals: [], coming: [] };
  for (const exam of exams) {
    for (const s of exam.sessions) {
      const it: Sitting = { ...s, exam };
      const stage = stageOf(s, now);
      if (stage === 'sitting') w.sitting.push(it);
      else if (stage === 'typing') w.typing.push(it);
      else if (stage === 'ready') (s.publish_at ? w.scheduled : w.ready).push(it);
      else if (stage === 'coming' && Date.parse(s.starts_at) - now < 30 * DAY) w.coming.push(it);
      if (s.retake && !s.published_at && s.counts.seats === 0) w.emptyRetakes.push(it);
      if (!s.retake && s.published_at) {
        const missed = s.counts.absent + s.counts.late;
        if (missed > 0 && !exam.sessions.some((x) => x.retake && x.subject === s.subject)) w.retakes.push({ exam, main: s, missed });
      }
    }
  }
  w.appeals = appeals.filter((a) => a.status === 'open');
  const byStart = (a: ExamSession, b: ExamSession) => a.starts_at.localeCompare(b.starts_at);
  w.typing.sort(byStart);
  w.ready.sort(byStart);
  w.scheduled.sort((a, b) => (a.publish_at ?? '').localeCompare(b.publish_at ?? ''));
  w.coming.sort(byStart);
  w.appeals.sort((a, b) => a.created_at.localeCompare(b.created_at));
  return w;
}

/** The examiners' work, from the exams and the re-checks. */
export function useWork(now: number) {
  const exams = useExams();
  const appeals = useExamAppeals();
  const work = useMemo(() => (exams.data && appeals.data ? workOf(exams.data.exams, appeals.data.appeals, now) : null), [exams.data, appeals.data, now]);
  return { work, exams, appeals };
}

/** How many things wait: what the top bar's To do counts. */
export function workCount(w: Work): number {
  return w.typing.length + w.ready.length + w.retakes.length + w.emptyRetakes.length + w.appeals.length;
}
