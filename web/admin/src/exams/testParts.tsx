import { Download } from 'lucide-react';
import { lazy, Suspense, useState } from 'react';

import { examTestFile, rebuilding, type ExamTestFileKind, type ExamTestJob, type ExamTestQuestion, type ExamTestSummary } from '../api/hooks';
import type { PdfGoTo } from '../components/PdfView';
import { KIND, type ExamKind } from './common';

// The examiners' test library (spec 40.5): the words and pieces the list,
// a test's page and the sitting form share.

const PdfView = lazy(() => import('../components/PdfView'));

export const TEST_STATE: Record<ExamTestSummary['state'], { label: string; tone: string }> = {
  importing: { label: 'Importing', tone: 'accent' },
  failed: { label: 'Import failed', tone: 'danger' },
  review: { label: 'To review', tone: 'warning' },
  ready: { label: 'Ready', tone: 'success' },
};

export function TestStateChip({ t }: { t: ExamTestSummary }) {
  if (t.used_by) return <span className="chip">In a sitting</span>;
  const s = TEST_STATE[t.state];
  return <span className={`chip ${s.tone}`}>{s.label}</span>;
}

/** What Claude is doing at each step of an import. */
export const STEP: Record<ExamTestJob['step'], string> = {
  queued: 'Waiting for the worker',
  outline: 'Finding the modules and their pages',
  read: 'Reading the questions',
  key: 'Reading the answer key',
  figures: 'Cutting out the figures',
  redraw: 'Redrawing the figures',
  solve: 'Solving every question twice',
  check: 'Comparing the answers',
  build: 'Laying out the booklet and the key',
  done: 'Done',
};

export const FLAG: Record<ExamTestQuestion['flags'][number], { label: string; help: string }> = {
  solvers_disagree: { label: 'Solutions differ', help: 'The two solutions came to different answers.' },
  key_differs: { label: 'Key differs', help: 'The answer key in the PDF says otherwise.' },
  not_solved: { label: 'Not solved', help: 'Claude couldn’t solve it; the answer is yours to give.' },
  figure_cut: { label: 'Figure as cut', help: 'The redraw didn’t show the same, so the figure is the cut from the page.' },
  unclear: { label: 'Hard to read', help: 'Part of the page was hard to read.' },
};

export const kindsText = (kinds: string[]) => (kinds.length === 0 ? 'Any exam' : kinds.map((k) => KIND[k as ExamKind] ?? k).join(', '));

/** The import's progress: the step in words and a bar for the steps that count. */
export function JobLine({ job }: { job: ExamTestJob }) {
  const pct = job.total > 0 ? Math.min(100, Math.round((job.done / job.total) * 100)) : null;
  return (
    <div className="stack" style={{ gap: 6 }}>
      <div className="small">
        <span className="spinner" aria-hidden /> {STEP[job.step]}
        {job.total > 0 && (
          <span className="muted tabular">
            {' '}
            {job.done} of {job.total}
          </span>
        )}
      </div>
      {pct !== null && (
        <div className="bar" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct} aria-label={STEP[job.step]}>
          <span style={{ width: `${pct}%` }} />
        </div>
      )}
    </div>
  );
}

/** Where the test's PDFs stand, in a line. */
export function filesText(t: ExamTestSummary): string {
  if (t.files.build_error) return 'The PDFs couldn’t be made.';
  if (rebuilding(t)) return 'The PDFs are being made again.';
  if (!t.files.booklet) return 'No PDFs yet.';
  return 'The booklet and the key are up to date.';
}

const FILE_LABEL: Record<ExamTestFileKind, string> = { original: 'Original', booklet: 'Booklet', key: 'Key' };

/** A test's PDFs to read here and download: tabs for those it has. */
export function PdfPane({
  t,
  kinds = ['booklet', 'key', 'original'],
  goTo,
  onKind,
  kind: shownKind,
  className,
}: {
  t: ExamTestSummary;
  kinds?: ExamTestFileKind[];
  goTo?: PdfGoTo | null;
  kind?: ExamTestFileKind;
  onKind?: (k: ExamTestFileKind) => void;
  className?: string;
}) {
  const have = kinds.filter((k) => (k === 'original' ? t.files.original : t.files[k]));
  const [own, setOwn] = useState<ExamTestFileKind | null>(null);
  const kind = shownKind && have.includes(shownKind) ? shownKind : own && have.includes(own) ? own : have[0];
  const choose = (k: ExamTestFileKind) => (onKind ? onKind(k) : setOwn(k));
  if (!kind) return <p className="small muted sat-file-note">{t.state === 'importing' ? 'The PDFs come once the import is done.' : 'No PDF yet.'}</p>;
  // The address changes with each build, so a new booklet is fetched, not the old one.
  const url = examTestFile(t.id, kind) + (kind === 'original' ? '' : `?r=${t.files.built_at ?? ''}`);
  return (
    <div className={`pdf-pane ${className ?? ''}`}>
      <div className="pdf-pane-bar">
        {have.length > 1 ? (
          <div className="seg" role="tablist" aria-label="Which PDF">
            {have.map((k) => (
              <button key={k} type="button" role="tab" aria-selected={k === kind} className={k === kind ? 'on' : ''} onClick={() => choose(k)}>
                {FILE_LABEL[k]}
              </button>
            ))}
          </div>
        ) : (
          <b className="small">{FILE_LABEL[kind]}</b>
        )}
        <a className="btn secondary small" href={examTestFile(t.id, kind, true)} download>
          <Download size={14} aria-hidden /> Download
        </a>
      </div>
      {kind !== 'original' && t.files.stale && <p className="small muted" style={{ margin: 0 }}>{filesText(t)} This one is from before the last change.</p>}
      <Suspense fallback={<p className="small muted sat-file-note">Opening the PDF…</p>}>
        <PdfView key={url} url={url} label={`${FILE_LABEL[kind]} of ${t.code}`} goTo={kind === 'original' ? goTo : null} className="sat-pdf pdf-pane-pages" />
      </Suspense>
    </div>
  );
}

/** A ready test's booklet as the sitting form shows it: to read here and download. */
export function BookletPane({ paper }: { paper: { id: string; code: string; title: string } }) {
  const url = examTestFile(paper.id, 'booklet');
  return (
    <div className="pdf-pane">
      <div className="pdf-pane-bar">
        <b className="small">
          The booklet of {paper.code}, with its answer sheet
        </b>
        <div className="toolbar">
          <a className="btn secondary small" href={`/exams/tests/${paper.id}`} target="_blank" rel="noreferrer">
            Open the test
          </a>
          <a className="btn secondary small" href={examTestFile(paper.id, 'booklet', true)} download>
            <Download size={14} aria-hidden /> Download
          </a>
        </div>
      </div>
      <Suspense fallback={<p className="small muted sat-file-note">Opening the PDF…</p>}>
        <PdfView key={url} url={url} label={`The booklet of ${paper.code}: ${paper.title}`} className="sat-pdf pdf-pane-pages" />
      </Suspense>
    </div>
  );
}
