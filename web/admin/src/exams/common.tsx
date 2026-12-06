import type { ExamSeat, ExamSession } from '../api/hooks';
import { SCHOOL_TZ } from '../lib/dates';

// Words and small pieces the exams' pages share (spec 35).

export const KIND: Record<'midterm' | 'final', string> = { midterm: 'Mid-term', final: 'Final' };
export const SUBJECT: Record<'english' | 'math', string> = { english: 'Reading and Writing', math: 'Math' };

export const STATUS: Record<ExamSeat['status'], { label: string; tone: string }> = {
  pending: { label: 'Not checked', tone: 'warning' },
  checked: { label: 'Checked', tone: 'success' },
  absent: { label: 'Absent', tone: 'plain' },
  late: { label: 'Late', tone: 'plain' },
  annulled: { label: 'Annulled', tone: 'danger' },
};

export function SeatChip({ status, entered }: { status: ExamSeat['status']; entered?: boolean }) {
  const s = STATUS[status];
  return <span className={`chip ${s.tone}`}>{status === 'pending' && entered ? 'Typed, not checked' : s.label}</span>;
}

/** "Math", "Math retake". */
export function sittingName(s: Pick<ExamSession, 'subject' | 'retake'>): string {
  return SUBJECT[s.subject] + (s.retake ? ' retake' : '');
}

/** Where a sitting stands, as a chip. */
export function SittingChip({ s, now }: { s: ExamSession; now: number }) {
  if (s.published_at) return <span className="chip success">Published</span>;
  if (now < Date.parse(s.starts_at)) return <span className="chip plain">Coming</span>;
  if (now < Date.parse(s.ends_at)) return <span className="chip accent">Being sat</span>;
  if (s.ready) return <span className="chip accent">Ready to publish</span>;
  return <span className="chip warning">{s.counts.pending === 1 ? '1 paper to check' : `${s.counts.pending} papers to check`}</span>;
}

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
