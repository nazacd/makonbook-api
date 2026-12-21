import { Download } from 'lucide-react';
import { lazy, Suspense, useState } from 'react';

import { examTestFile, rebuilding, type ExamTestFileKind, type ExamTestJob, type ExamTestQuestion, type ExamTestSummary } from '../api/hooks';
import type { PdfGoTo } from '../components/PdfView';
import { msg, t } from '../i18n';
import { KIND, type ExamKind } from './common';

// The examiners' test library (spec 40.5): the words and pieces the list,
// a test's page and the sitting form share.

const PdfView = lazy(() => import('../components/PdfView'));

export const TEST_STATE: Record<ExamTestSummary['state'], { label: string; tone: string }> = {
  importing: { label: msg('Importing'), tone: 'accent' },
  failed: { label: msg('Import failed'), tone: 'danger' },
  review: { label: msg('To review'), tone: 'warning' },
  ready: { label: msg('Ready'), tone: 'success' },
};

export function TestStateChip({ t: test }: { t: ExamTestSummary }) {
  if (test.used_by) return <span className="chip">{t('In a sitting')}</span>;
  const s = TEST_STATE[test.state];
  return <span className={`chip ${s.tone}`}>{t(s.label)}</span>;
}

/** What Claude is doing at each step of an import. */
export const STEP: Record<ExamTestJob['step'], string> = {
  queued: msg('Waiting for the worker'),
  outline: msg('Finding the modules and their pages'),
  read: msg('Reading the pages'),
  key: msg('Reading the answer key'),
  figures: msg('Cutting out the figures'),
  redraw: msg('Redrawing the figures'),
  solve: msg('Solving every question twice'),
  check: msg('Comparing the answers'),
  build: msg('Laying out the booklet and the key'),
  done: msg('Done'),
};

export const FLAG: Record<ExamTestQuestion['flags'][number], { label: string; help: string }> = {
  solvers_disagree: { label: msg('Solutions differ'), help: msg('The two solutions came to different answers.') },
  key_differs: { label: msg('Key differs'), help: msg('The answer key in the PDF says otherwise.') },
  not_solved: { label: msg('Not solved'), help: msg('Claude couldn’t solve it; the answer is yours to give.') },
  figure_cut: { label: msg('Figure as cut'), help: msg('The redraw didn’t show the same, so the figure is the cut from the page.') },
  unclear: { label: msg('Hard to read'), help: msg('Part of the page was hard to read.') },
};

/** A question's difficulty, as the API keeps it. */
export const DIFFICULTY: Record<'easy' | 'medium' | 'hard', string> = { easy: msg('Easy'), medium: msg('Medium'), hard: msg('Hard') };

export const kindsText = (kinds: string[]) =>
  kinds.length === 0
    ? t('Any exam')
    : kinds
        .map((k) => {
          const label = KIND[k as ExamKind] as string | undefined;
          return label ? t(label) : k;
        })
        .join(', ');

/** The import's progress: the step in words and a bar for the steps that count. */
export function JobLine({ job }: { job: ExamTestJob }) {
  const pct = job.total > 0 ? Math.min(100, Math.round((job.done / job.total) * 100)) : null;
  return (
    <div className="stack" style={{ gap: 6 }}>
      <div className="small">
        <span className="spinner" aria-hidden /> {t(STEP[job.step])}
        {job.total > 0 && (
          <span className="muted tabular">
            {' '}
            {t('{n} of {total}', { n: job.done, total: job.total })}
          </span>
        )}
      </div>
      {pct !== null && (
        <div className="bar" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct} aria-label={t(STEP[job.step])}>
          <span style={{ width: `${pct}%` }} />
        </div>
      )}
    </div>
  );
}

/** Where the test's PDFs stand, in a line. */
export function filesText(test: ExamTestSummary): string {
  if (test.files.build_error) return t('The PDFs couldn’t be made.');
  if (rebuilding(test)) return t('The PDFs are being made again.');
  if (!test.files.booklet) return t('No PDFs yet.');
  return t('The booklet and the key are up to date.');
}

const FILE_LABEL: Record<ExamTestFileKind, string> = { original: msg('Original'), booklet: msg('Booklet'), key: msg('Key') };

/** A test's PDFs to read here and download: tabs for those it has. */
export function PdfPane({
  t: test,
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
  const have = kinds.filter((k) => (k === 'original' ? test.files.original : test.files[k]));
  const [own, setOwn] = useState<ExamTestFileKind | null>(null);
  const kind = shownKind && have.includes(shownKind) ? shownKind : own && have.includes(own) ? own : have[0];
  const choose = (k: ExamTestFileKind) => (onKind ? onKind(k) : setOwn(k));
  if (!kind) return <p className="small muted sat-file-note">{test.state === 'importing' ? t('The PDFs come once the import is done.') : t('No PDF yet.')}</p>;
  // The address changes with each build, so a new booklet is fetched, not the old one.
  const url = examTestFile(test.id, kind) + (kind === 'original' ? '' : `?r=${test.files.built_at ?? ''}`);
  return (
    <div className={`pdf-pane ${className ?? ''}`}>
      <div className="pdf-pane-bar">
        {have.length > 1 ? (
          <div className="seg" role="tablist" aria-label={t('Which PDF')}>
            {have.map((k) => (
              <button key={k} type="button" role="tab" aria-selected={k === kind} className={k === kind ? 'on' : ''} onClick={() => choose(k)}>
                {t(FILE_LABEL[k])}
              </button>
            ))}
          </div>
        ) : (
          <b className="small">{t(FILE_LABEL[kind])}</b>
        )}
        <a className="btn secondary small" href={examTestFile(test.id, kind, true)} download>
          <Download size={14} aria-hidden /> {t('Download')}
        </a>
      </div>
      {kind !== 'original' && test.files.stale && (
        <p className="small muted" style={{ margin: 0 }}>
          {filesText(test)} {t('This one is from before the last change.')}
        </p>
      )}
      <Suspense fallback={<p className="small muted sat-file-note">{t('Opening the PDF…')}</p>}>
        <PdfView key={url} url={url} label={t('{file} of {code}', { file: t(FILE_LABEL[kind]), code: test.code })} goTo={kind === 'original' ? goTo : null} className="sat-pdf pdf-pane-pages" />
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
        <b className="small">{t('The booklet of {code}, with its answer sheet', { code: paper.code })}</b>
        <div className="toolbar">
          <a className="btn secondary small" href={`/exams/tests/${paper.id}`} target="_blank" rel="noreferrer">
            {t('Open the test')}
          </a>
          <a className="btn secondary small" href={examTestFile(paper.id, 'booklet', true)} download>
            <Download size={14} aria-hidden /> {t('Download')}
          </a>
        </div>
      </div>
      <Suspense fallback={<p className="small muted sat-file-note">{t('Opening the PDF…')}</p>}>
        <PdfView key={url} url={url} label={t('The booklet of {code}: {title}', { code: paper.code, title: paper.title })} className="sat-pdf pdf-pane-pages" />
      </Suspense>
    </div>
  );
}
